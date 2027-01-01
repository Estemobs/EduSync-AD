// Package testutil provides helpers for the integration tests against a
// real Samba Active Directory (Docker container).
package testutil

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/estemobs/EduSync-AD/internal/ad"
)

// ADConfig holds the configuration to connect to the test AD.
type ADConfig struct {
	Domain        string
	Controller    string
	PortLDAP      int
	PortLDAPS     int
	UseLDAPS      bool
	BindDN        string
	BindPassword  string
	BaseDN        string
	TLSCAPath     string // temporary PEM file (CA of the container)
	TLSSkipVerify bool
	Timeout       time.Duration
	MaxConns      int
}

// NewSambaADContainer starts a Samba AD DC container provisioned for the tests.
// Returns the container (cleaned up through t.Cleanup) and a ready-to-use AD config.
func NewSambaADContainer(ctx context.Context, t TB) (testcontainers.Container, *ADConfig) {
	t.Helper()

	// Make sure the image is built
	// The build context is the project root (where Dockerfile.samba-ad lives)
	// The current working directory is used to find the project root
	workDir, _ := os.Getwd()
	projectRoot := workDir
	// In tests/integration, go up 2 levels
	if strings.HasSuffix(workDir, "tests/integration") {
		projectRoot = filepath.Join(workDir, "..", "..")
	} else if strings.HasSuffix(workDir, "internal/testutil") {
		projectRoot = filepath.Join(workDir, "..", "..")
	}

	req := testcontainers.ContainerRequest{
		FromDockerfile: testcontainers.FromDockerfile{
			Context:    projectRoot,
			Dockerfile: "Dockerfile.samba-ad",
			Repo:       "edusync-ad-samba",
			Tag:        "test",
		},
		Hostname:     "edusync-dc",
		CapAdd:       []string{"SYS_ADMIN"},
		ExposedPorts: []string{"389/tcp", "636/tcp", "88/udp", "53/udp", "445/tcp"},
		WaitingFor: wait.ForLog("Samba AD DC ready").
			WithStartupTimeout(3 * time.Minute),
	}

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
	})
	if err != nil {
		t.Fatalf("testutil: starting the Samba AD container: %v", err)
	}

	// Get the published ports
	ldapPort, err := container.MappedPort(ctx, "389/tcp")
	if err != nil {
		t.Fatalf("testutil: LDAP port not published: %v", err)
	}
	ldapsPort, err := container.MappedPort(ctx, "636/tcp")
	if err != nil {
		t.Fatalf("testutil: LDAPS port not published: %v", err)
	}

	// Get the self-signed CA of the container
	caData, err := copyCAFromContainer(ctx, container)
	if err != nil {
		t.Fatalf("testutil: copying the CA: %v", err)
	}

	// Write the CA to a temporary file
	caFile := filepath.Join(t.TempDir(), "edusync-ad-ca.pem")
	if err := os.WriteFile(caFile, caData, 0o600); err != nil {
		t.Fatalf("testutil: writing the CA: %v", err)
	}

	cfg := &ADConfig{
		Domain:        "EDUSYNC.LOCAL",
		Controller:    "localhost",
		PortLDAP:      int(ldapPort.Num()),
		PortLDAPS:     int(ldapsPort.Num()),
		UseLDAPS:      false, // Try StartTLS on port 389
		BindDN:        "Administrator@EDUSYNC.LOCAL",
		BindPassword:  "TestPass123",
		BaseDN:        "DC=EDUSYNC,DC=LOCAL",
		TLSCAPath:     caFile,
		TLSSkipVerify: false,
		Timeout:       10 * time.Second,
		MaxConns:      5,
	}

	// Automatic cleanup at the end of the test
	t.Cleanup(func() {
		if err := container.Terminate(ctx); err != nil {
			t.Logf("testutil: stopping the container: %v", err)
		}
	})

	return container, cfg
}

// NewSambaADContainerWithLDAP starts a container and returns a config for LDAP+StartTLS (port 389).
func NewSambaADContainerWithLDAP(ctx context.Context, t TB) (testcontainers.Container, *ADConfig) {
	t.Helper()

	container, cfg := NewSambaADContainer(ctx, t)
	cfg.UseLDAPS = false
	cfg.PortLDAPS = 0
	cfg.TLSSkipVerify = true // StartTLS without a CA for simple tests
	return container, cfg
}

// NewPoolFromConfig creates an AD pool from a test config.
func NewPoolFromConfig(cfg *ADConfig) (*ad.Pool, error) {
	adCfg := ad.Config{
		Domain:        cfg.Domain,
		Controller:    cfg.Controller,
		Port:          cfg.PortLDAPS,
		UseLDAPS:      cfg.UseLDAPS,
		BindDN:        cfg.BindDN,
		BindPassword:  cfg.BindPassword,
		BaseDN:        cfg.BaseDN,
		TLSCAPath:     cfg.TLSCAPath,
		TLSSkipVerify: cfg.TLSSkipVerify,
		Timeout:       cfg.Timeout,
		MaxConns:      cfg.MaxConns,
	}
	if !cfg.UseLDAPS {
		adCfg.Port = cfg.PortLDAP
	}
	return ad.NewPool(adCfg)
}

// NewPoolFromConfigLDAP creates a pool for LDAP+StartTLS.
func NewPoolFromConfigLDAP(cfg *ADConfig) (*ad.Pool, error) {
	adCfg := ad.Config{
		Domain:        cfg.Domain,
		Controller:    cfg.Controller,
		Port:          cfg.PortLDAP,
		UseLDAPS:      false,
		BindDN:        cfg.BindDN,
		BindPassword:  cfg.BindPassword,
		BaseDN:        cfg.BaseDN,
		TLSCAPath:     cfg.TLSCAPath,
		TLSSkipVerify: cfg.TLSSkipVerify,
		Timeout:       cfg.Timeout,
		MaxConns:      cfg.MaxConns,
	}
	return ad.NewPool(adCfg)
}

// copyCAFromContainer gets the CA certificate of the Samba container.
func copyCAFromContainer(ctx context.Context, container testcontainers.Container) ([]byte, error) {
	// The CA is in /var/lib/samba/private/tls/ca.pem
	reader, err := container.CopyFileFromContainer(ctx, "/var/lib/samba/private/tls/ca.pem")
	if err != nil {
		return nil, fmt.Errorf("copying the CA: %w", err)
	}
	defer reader.Close()

	// Read the content
	caData := make([]byte, 0, 4096)
	buf := make([]byte, 1024)
	for {
		n, err := reader.Read(buf)
		if n > 0 {
			caData = append(caData, buf[:n]...)
		}
		if err != nil {
			break
		}
	}

	// Check that it really is a PEM
	block, _ := pem.Decode(caData)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, fmt.Errorf("invalid CA retrieved (no PEM certificate)")
	}
	if _, err := x509.ParseCertificate(block.Bytes); err != nil {
		return nil, fmt.Errorf("invalid CA certificate: %w", err)
	}

	return caData, nil
}

// WithSambaAD is a helper for the integration tests that avoids the boilerplate.
// Usage:
//
//	func TestSomething(t *testing.T) {
//	    testutil.WithSambaAD(t, func(ctx context.Context, pool *ad.Pool) {
//	        // test with a connected pool
//	    })
//	}
func WithSambaAD(t TB, f func(ctx context.Context, pool *ad.Pool)) {
	ctx := context.Background()
	// Set up file reading for the tests (CA, keytab, etc.)
	ad.SetReadFile(os.ReadFile)

	t.Log("Starting Samba AD container...")
	_, cfg := NewSambaADContainer(ctx, t)
	t.Log("Container started, creating pool...")
	pool, err := NewPoolFromConfig(cfg)
	if err != nil {
		t.Fatalf("testutil: creating the pool: %v", err)
	}
	t.Log("Pool created, running test...")
	t.Cleanup(func() { pool.Close() })
	f(ctx, pool)
	t.Log("Test function completed")
}

// WithSambaADSimple is a version that creates the pool without pre-validation (for debugging).
func WithSambaADSimple(t TB, f func(ctx context.Context, pool *ad.Pool)) {
	ctx := context.Background()
	ad.SetReadFile(os.ReadFile)

	t.Log("Starting Samba AD container...")
	_, cfg := NewSambaADContainer(ctx, t)
	t.Log("Container started, creating pool without pre-validation...")

	// Create the pool without pre-validation, on the port matching the mode
	// (StartTLS on the LDAP port, direct TLS on the LDAPS port).
	port := cfg.PortLDAP
	if cfg.UseLDAPS {
		port = cfg.PortLDAPS
	}
	adCfg := ad.Config{
		Domain:        cfg.Domain,
		Controller:    cfg.Controller,
		Port:          port,
		UseLDAPS:      cfg.UseLDAPS,
		BindDN:        cfg.BindDN,
		BindPassword:  cfg.BindPassword,
		BaseDN:        cfg.BaseDN,
		TLSCAPath:     cfg.TLSCAPath,
		TLSSkipVerify: cfg.TLSSkipVerify,
		Timeout:       cfg.Timeout,
		MaxConns:      cfg.MaxConns,
	}
	pool, err := ad.NewPoolNoValidate(adCfg)
	if err != nil {
		t.Fatalf("testutil: creating the pool: %v", err)
	}
	t.Log("Pool created (no pre-validate), running test...")
	t.Cleanup(func() { pool.Close() })
	f(ctx, pool)
	t.Log("Test function completed")
}

// WithSambaADLDAP version LDAP+StartTLS.
func WithSambaADLDAP(t TB, f func(ctx context.Context, pool *ad.Pool)) {
	ctx := context.Background()
	// Set up file reading for the tests (CA, keytab, etc.)
	ad.SetReadFile(os.ReadFile)

	_, cfg := NewSambaADContainerWithLDAP(ctx, t)
	pool, err := NewPoolFromConfigLDAP(cfg)
	if err != nil {
		t.Fatalf("testutil: creating the LDAP pool: %v", err)
	}
	t.Cleanup(func() { pool.Close() })
	f(ctx, pool)
}

// TB is the testing.TB interface (testing.T, testing.B) for the helpers.
type TB interface {
	Helper()
	Fatalf(format string, args ...any)
	Logf(format string, args ...any)
	Log(args ...any)
	Cleanup(func())
	TempDir() string
}

// GetTestUsers returns a list of predictable test sAMAccountNames.
func GetTestUsers() map[string]string {
	return map[string]string{
		"eleve01": "CN=eleve01,OU=Eleves,DC=EDUSYNC,DC=LOCAL",
		"eleve25": "CN=eleve25,OU=Eleves,DC=EDUSYNC,DC=LOCAL",
		"perso01": "CN=perso01,OU=Personnels,DC=EDUSYNC,DC=LOCAL",
		"perso25": "CN=perso25,OU=Personnels,DC=EDUSYNC,DC=LOCAL",
	}
}

// GetTestGroups returns the names of predictable test groups.
func GetTestGroups() []string {
	return []string{
		"Classe_6e_A", "Classe_6e_B", "Classe_5e_A", "Classe_4e_A", "Classe_3e_A",
		"Enseignants", "Administration", "IT",
		"RBAC_Direction_Tous", "RBAC_Scolarite_Eleves", "RBAC_RH_Personnels", "RBAC_IT_Services", "RBAC_Lecture_Archive",
	}
}

// GetTestOUs returns the test OUs.
func GetTestOUs() []string {
	return []string{
		"OU=Eleves,DC=EDUSYNC,DC=LOCAL",
		"OU=Personnels,DC=EDUSYNC,DC=LOCAL",
		"OU=Groupes,DC=EDUSYNC,DC=LOCAL",
		"OU=Services,DC=EDUSYNC,DC=LOCAL",
		"OU=Archive,DC=EDUSYNC,DC=LOCAL",
	}
}
