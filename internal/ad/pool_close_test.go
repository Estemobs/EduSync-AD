package ad

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testConfigSimple() Config {
	return Config{
		Domain:       "EDUSYNC.LOCAL",
		Controller:   "127.0.0.1",
		Port:         1,
		AuthMethod:   AuthSimple,
		BindDN:       "CN=svc,DC=EDUSYNC,DC=LOCAL",
		BindPassword: "x",
		MaxConns:     2,
		Timeout:      200 * time.Millisecond,
	}
}

// Close() must never block, even without an idle connection (regression:
// `range p.idle` on a channel that was never closed blocked forever).
func TestPoolCloseNeBloquePas(t *testing.T) {
	p, err := NewPoolNoValidate(testConfigSimple())
	if err != nil {
		t.Fatalf("NewPoolNoValidate: %v", err)
	}
	done := make(chan struct{})
	go func() {
		_ = p.Close()
		_ = p.Close() // idempotent
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Pool.Close() bloque")
	}
	if _, err := p.Get(context.Background()); err == nil {
		t.Fatal("Get after Close should fail")
	}
}

// The custom CA certificate must be read from disk (regression:
// readFile was a stub that always failed).
func TestBuildTLSConfigLitLeCA(t *testing.T) {
	dir := t.TempDir()

	invalide := filepath.Join(dir, "invalide.pem")
	if err := os.WriteFile(invalide, []byte("pas un PEM"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := testConfigSimple()
	cfg.TLSCAPath = invalide
	_, err := buildTLSConfig(cfg)
	if err == nil {
		t.Fatal("an invalid CA should be refused")
	}
	if strings.Contains(err.Error(), "not implemented") {
		t.Fatalf("readFile is still not implemented: %v", err)
	}

	cfg.TLSCAPath = filepath.Join(dir, "absent.pem")
	if _, err := buildTLSConfig(cfg); err == nil || !strings.Contains(err.Error(), "reading CA") {
		t.Fatalf("expected an error for a missing file, got %v", err)
	}
}
