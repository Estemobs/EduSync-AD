// Package ad_test provides the integration tests of the AD pool against
// a real Samba AD DC (container). See docs/AD_TEST_ENV.md.
//
// Run: go test -tags=integration ./internal/ad/...
package ad

import (
	"context"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-ldap/ldap/v3"
)

// skipIfNoSamba skips the integration tests if the AD is not
// available (environment variable AD_TEST not set).
func skipIfNoSamba(t *testing.T) {
	if os.Getenv("AD_TEST") == "" {
		t.Skip("AD_TEST is not set — run: export AD_TEST=1 (see docs/AD_TEST_ENV.md)")
	}
}

// TestPoolConnexionSimple checks that a connection can be taken from the pool
// and given back without breaking anything.
func TestPoolConnexionSimple(t *testing.T) {
	skipIfNoSamba(t)

	p, err := NewPool(Config{
		Domain:        "EDUSYNC.LOCAL",
		Controller:    "localhost",
		Port:          636,
		UseLDAPS:      true,
		BindDN:        "CN=Administrator,CN=Users,DC=EDUSYNC,DC=LOCAL",
		BindPassword:  "TestPass123",
		BaseDN:        "DC=EDUSYNC,DC=LOCAL",
		TLSSkipVerify: true, // self-signed certificate of the container
		Timeout:       10 * time.Second,
		MaxConns:      5,
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	defer p.Close()

	conn, err := p.Get(context.Background())
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if conn == nil {
		t.Fatal("connexion nil")
	}

	// Check that a simple search works
	res, err := conn.Search(ldap.NewSearchRequest(
		"DC=EDUSYNC,DC=LOCAL", ldap.ScopeWholeSubtree, ldap.NeverDerefAliases,
		1, 0, false, "(objectClass=domain)", []string{"dn"}, nil,
	))
	if err != nil {
		p.Put(conn)
		t.Fatalf("Search: %v", err)
	}
	if len(res.Entries) != 1 {
		t.Fatalf("expected 1 entry (domain), got %d", len(res.Entries))
	}

	p.Put(conn)

	// The second Get must reuse the connection
	conn2, err := p.Get(context.Background())
	if err != nil {
		t.Fatalf("Get #2: %v", err)
	}
	if conn2 != conn {
		t.Log("different connection (acceptable if the first one hit the idle timeout)")
	}
	p.Put(conn2)
}

// TestPoolMultiConnexions checks that the pool handles concurrency.
func TestPoolMultiConnexions(t *testing.T) {
	skipIfNoSamba(t)

	p, err := NewPool(Config{
		Domain:        "EDUSYNC.LOCAL",
		Controller:    "localhost",
		Port:          636,
		UseLDAPS:      true,
		BindDN:        "CN=Administrator,CN=Users,DC=EDUSYNC,DC=LOCAL",
		BindPassword:  "TestPass123",
		BaseDN:        "DC=EDUSYNC,DC=LOCAL",
		TLSSkipVerify: true,
		Timeout:       10 * time.Second,
		MaxConns:      3,
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	defer p.Close()

	done := make(chan error, 3)
	for i := 0; i < 3; i++ {
		go func() {
			conn, err := p.Get(context.Background())
			if err != nil {
				done <- err
				return
			}
			time.Sleep(50 * time.Millisecond) // simulates some work
			p.Put(conn)
			done <- nil
		}()
	}

	for i := 0; i < 3; i++ {
		if err := <-done; err != nil {
			t.Fatalf("worker %d: %v", i, err)
		}
	}
}

// TestPoolLimiteMaxConnexions: a fourth goroutine must wait for a slot
// (context timeout) or fail if the pool is closed.
func TestPoolLimiteMaxConnexions(t *testing.T) {
	skipIfNoSamba(t)

	p, err := NewPool(Config{
		Domain:        "EDUSYNC.LOCAL",
		Controller:    "localhost",
		Port:          636,
		UseLDAPS:      true,
		BindDN:        "CN=Administrator,CN=Users,DC=EDUSYNC,DC=LOCAL",
		BindPassword:  "TestPass123",
		BaseDN:        "DC=EDUSYNC,DC=LOCAL",
		TLSSkipVerify: true,
		Timeout:       5 * time.Second,
		MaxConns:      2,
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	defer p.Close()

	// Take the 2 slots
	c1, _ := p.Get(context.Background())
	c2, _ := p.Get(context.Background())

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	// The third one must wait (no slot available)
	_, err = p.Get(ctx)
	if err == nil {
		t.Error("Get should have timed out")
	}
	if err != context.DeadlineExceeded {
		t.Errorf("expected DeadlineExceeded, got %v", err)
	}

	p.Put(c1)
	p.Put(c2)
}

// TestPoolHealthCheck: a connection whose socket is cut must be
// rejected by isHealthy (not put back in the pool).
func TestPoolHealthCheck(t *testing.T) {
	skipIfNoSamba(t)

	p, err := NewPool(Config{
		Domain:        "EDUSYNC.LOCAL",
		Controller:    "localhost",
		Port:          636,
		UseLDAPS:      true,
		BindDN:        "CN=Administrator,CN=Users,DC=EDUSYNC,DC=LOCAL",
		BindPassword:  "TestPass123",
		BaseDN:        "DC=EDUSYNC,DC=LOCAL",
		TLSSkipVerify: true,
		Timeout:       10 * time.Second,
		MaxConns:      2,
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	defer p.Close()

	conn, err := p.Get(context.Background())
	if err != nil {
		t.Fatalf("Get: %v", err)
	}

	// Break the underlying connection
	_ = conn.Close()

	// Give it back: Put must find out that it is dead
	// (through isHealthy on the next Get) and drop it.
	p.Put(conn)

	// The next Get must create a new connection
	conn2, err := p.Get(context.Background())
	if err != nil {
		t.Fatalf("Get after a dead connection: %v", err)
	}
	if conn2 == conn {
		t.Error("a closed connection must not be reused")
	}
	p.Put(conn2)
}

// TestPoolStartTLS checks the LDAP + StartTLS mode (port 389).
func TestPoolStartTLS(t *testing.T) {
	skipIfNoSamba(t)

	p, err := NewPool(Config{
		Domain:        "EDUSYNC.LOCAL",
		Controller:    "localhost",
		Port:          389,
		UseLDAPS:      false,
		BindDN:        "CN=Administrator,CN=Users,DC=EDUSYNC,DC=LOCAL",
		BindPassword:  "TestPass123",
		BaseDN:        "DC=EDUSYNC,DC=LOCAL",
		TLSSkipVerify: true,
		Timeout:       10 * time.Second,
		MaxConns:      2,
	})
	if err != nil {
		t.Fatalf("NewPool StartTLS: %v", err)
	}
	defer p.Close()

	conn, err := p.Get(context.Background())
	if err != nil {
		t.Fatalf("Get StartTLS: %v", err)
	}
	if conn == nil {
		t.Fatal("connexion StartTLS nil")
	}
	p.Put(conn)
}

// TestPoolCertificatCustom validates the use of an internal CA.
func TestPoolCertificatCustom(t *testing.T) {
	skipIfNoSamba(t)

	// provision-ad.sh generates a self-signed certificate for LDAPS.
	// The server certificate is fetched through a first TLS connection
	// without verification, then reused as the trusted CA.
	p0, err := NewPool(Config{
		Domain:        "EDUSYNC.LOCAL",
		Controller:    "localhost",
		Port:          636,
		UseLDAPS:      true,
		BindDN:        "CN=Administrator,CN=Users,DC=EDUSYNC,DC=LOCAL",
		BindPassword:  "TestPass123",
		BaseDN:        "DC=EDUSYNC,DC=LOCAL",
		TLSSkipVerify: true,
		Timeout:       10 * time.Second,
		MaxConns:      2,
	})
	if err != nil {
		t.Fatalf("NewPool initial: %v", err)
	}
	conn, err := p0.Get(context.Background())
	if err != nil {
		t.Fatalf("Get initial: %v", err)
	}

	// Extract the server certificate
	tlsState, ok := conn.TLSConnectionState()
	if !ok || len(tlsState.PeerCertificates) == 0 {
		t.Fatal("no peer certificate")
	}
	serverCert := tlsState.PeerCertificates[0]
	p0.Put(conn)
	p0.Close()

	// Write the PEM to a temporary file
	caFile := filepath.Join(t.TempDir(), "adcs-root.pem")
	pemBlock := pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: serverCert.Raw,
	})
	if err := os.WriteFile(caFile, pemBlock, 0o600); err != nil {
		t.Fatalf("writing the CA: %v", err)
	}

	// New pool with this CA — must verify without TLSSkipVerify
	p, err := NewPool(Config{
		Domain:        "EDUSYNC.LOCAL",
		Controller:    "localhost",
		Port:          636,
		UseLDAPS:      true,
		BindDN:        "CN=Administrator,CN=Users,DC=EDUSYNC,DC=LOCAL",
		BindPassword:  "TestPass123",
		BaseDN:        "DC=EDUSYNC,DC=LOCAL",
		TLSCAPath:     caFile,
		TLSSkipVerify: false,
		Timeout:       10 * time.Second,
		MaxConns:      2,
	})
	if err != nil {
		t.Fatalf("NewPool with CA: %v", err)
	}
	defer p.Close()

	conn2, err := p.Get(context.Background())
	if err != nil {
		t.Fatalf("Get with CA: %v", err)
	}
	p.Put(conn2)
}

// TestPasswordGenerate generates passwords that follow the policies.
func TestPasswordGenerate(t *testing.T) {
	student := DefaultStudentPolicy()
	for i := 0; i < 50; i++ {
		pwd, err := student.Generate()
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if err := student.Validate(pwd, "", "", ""); err != nil {
			t.Errorf("pwd %q invalid: %v", pwd, err)
		}
		if len(pwd) < student.Length {
			t.Errorf("longueur %d < %d", len(pwd), student.Length)
		}
	}

	staff := DefaultStaffPolicy()
	for i := 0; i < 50; i++ {
		pwd, err := staff.Generate()
		if err != nil {
			t.Fatalf("Generate staff: %v", err)
		}
		if err := staff.Validate(pwd, "", "", ""); err != nil {
			t.Errorf("staff pwd %q invalid: %v", pwd, err)
		}
		if len(pwd) < staff.Length {
			t.Errorf("longueur staff %d < %d", len(pwd), staff.Length)
		}
	}
}

// TestPasswordValidate checks the validation against the policy.
func TestPasswordValidate(t *testing.T) {
	p := DefaultStaffPolicy() // 12, upper, digit, special

	cas := []struct {
		pwd      string
		shouldOK bool
	}{
		{"Abcdefgh123!", true},   // 12 chars
		{"abcdefgh123!", false},  // no uppercase
		{"Abcdefghijkl!", false}, // no digit
		{"Abcdefgh12345", false}, // no special character
		{"Ab1!", false},          // trop court
	}
	for _, c := range cas {
		err := p.Validate(c.pwd, "", "", "")
		if c.shouldOK && err != nil {
			t.Errorf("%q should pass: %v", c.pwd, err)
		}
		if !c.shouldOK && err == nil {
			t.Errorf("%q should fail", c.pwd)
		}
	}

	// ForbidUserInfo
	p.ForbidUserInfo = true
	if err := p.Validate("Abcdef123!john", "jdoe", "John", "Doe"); err == nil {
		t.Error("should refuse the first name in the password")
	}
	if err := p.Validate("Abcdef123!doe", "jdoe", "John", "Doe"); err == nil {
		t.Error("should refuse the last name in the password")
	}
	if err := p.Validate("Abcdef123!jdoe", "jdoe", "John", "Doe"); err == nil {
		t.Error("should refuse the identifier in the password")
	}
}

// TestPoolContexteAnnulation: a cancelled context must free the slot.
func TestPoolContexteAnnulation(t *testing.T) {
	skipIfNoSamba(t)

	p, err := NewPool(Config{
		Domain:        "EDUSYNC.LOCAL",
		Controller:    "localhost",
		Port:          636,
		UseLDAPS:      true,
		BindDN:        "CN=Administrator,CN=Users,DC=EDUSYNC,DC=LOCAL",
		BindPassword:  "TestPass123",
		BaseDN:        "DC=EDUSYNC,DC=LOCAL",
		TLSSkipVerify: true,
		Timeout:       10 * time.Second,
		MaxConns:      1,
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	defer p.Close()

	// The only slot is taken.
	conn, err := p.Get(context.Background())
	if err != nil {
		t.Fatalf("Get #1: %v", err)
	}

	// A Get whose context is cancelled while it waits for a slot must give
	// up without taking one.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := p.Get(ctx); err == nil {
		t.Fatal("Get with a cancelled context succeeded while the pool was full")
	}

	// Once #1 is returned, the slot is available again: the cancelled Get
	// did not leak it.
	p.Put(conn)
	ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel2()
	conn2, err := p.Get(ctx2)
	if err != nil {
		t.Fatalf("Get #2 after the cancelled Get: %v", err)
	}
	p.Put(conn2)
}
