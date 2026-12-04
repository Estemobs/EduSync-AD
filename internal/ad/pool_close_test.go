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

// Close() ne doit jamais bloquer, même sans connexion idle (régression :
// `range p.idle` sur un channel jamais fermé bloquait indéfiniment).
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
		t.Fatal("Get après Close devrait échouer")
	}
}

// Le certificat CA personnalisé doit être lu depuis le disque (régression :
// readFile était un stub qui échouait toujours).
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
		t.Fatal("un CA invalide devrait être refusé")
	}
	if strings.Contains(err.Error(), "non implémentée") {
		t.Fatalf("readFile n'est toujours pas implémenté: %v", err)
	}

	cfg.TLSCAPath = filepath.Join(dir, "absent.pem")
	if _, err := buildTLSConfig(cfg); err == nil || !strings.Contains(err.Error(), "lecture CA") {
		t.Fatalf("erreur attendue sur fichier absent, obtenu %v", err)
	}
}
