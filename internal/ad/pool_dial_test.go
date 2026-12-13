package ad

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"strconv"
	"testing"
	"time"

	ber "github.com/go-asn1-ber/asn1-ber"
)

// fakeLDAPS starts a TLS listener that answers every LDAP request with a
// successful BindResponse, enough for the pool to open and bind a connection.
func fakeLDAPS(t *testing.T) (host string, port int) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				for {
					req, err := ber.ReadPacket(c)
					if err != nil || len(req.Children) == 0 {
						return
					}
					resp := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSequence, nil, "LDAP Response")
					resp.AppendChild(req.Children[0]) // same message ID
					bind := ber.Encode(ber.ClassApplication, ber.TypeConstructed, 1, nil, "Bind Response")
					bind.AppendChild(ber.NewInteger(ber.ClassUniversal, ber.TypePrimitive, ber.TagEnumerated, 0, "resultCode"))
					bind.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, "", "matchedDN"))
					bind.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, "", "diagnosticMessage"))
					resp.AppendChild(bind)
					if _, err := c.Write(resp.Bytes()); err != nil {
						return
					}
				}
			}(conn)
		}
	}()

	h, p, _ := net.SplitHostPort(ln.Addr().String())
	port, _ = strconv.Atoi(p)
	return h, port
}

// Regression: dial built the connection with ldap.NewConn but never called
// Start(), so the first request (the Bind) waited forever for a message ID
// and every AD operation of the app hung.
func TestNewPoolBindsOverLDAPS(t *testing.T) {
	host, port := fakeLDAPS(t)
	cfg := testConfigSimple()
	cfg.Controller, cfg.Port, cfg.UseLDAPS, cfg.TLSSkipVerify = host, port, true, true
	cfg.Timeout = 2 * time.Second

	done := make(chan error, 1)
	var p *Pool
	go func() {
		var err error
		p, err = NewPool(cfg)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("NewPool: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("NewPool hung on the first bind")
	}
	defer p.Close()

	// The connection opened by NewPool must be back in the pool, so that
	// MaxConns connections can still be taken at once.
	for i := 0; i < cfg.MaxConns; i++ {
		got := make(chan error, 1)
		go func() { _, err := p.Get(t.Context()); got <- err }()
		select {
		case err := <-got:
			if err != nil {
				t.Fatalf("Get #%d: %v", i+1, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("Get #%d blocked: a pool slot leaked", i+1)
		}
	}
}

// Same rule as format_bind_user in src/edusync_ad/core/ad/connection.py: a
// bare account name is not accepted by an AD simple bind.
func TestFormatBindUser(t *testing.T) {
	cas := map[string]string{
		"Administrator":                         "Administrator@EDUSYNC.LOCAL",
		"admin@edusync.local":                   "admin@edusync.local",
		`EDUSYNC\admin`:                         `EDUSYNC\admin`,
		"CN=svc,OU=Comptes,DC=EDUSYNC,DC=LOCAL": "CN=svc,OU=Comptes,DC=EDUSYNC,DC=LOCAL",
	}
	for saisi, attendu := range cas {
		if got := FormatBindUser("EDUSYNC.LOCAL", saisi); got != attendu {
			t.Errorf("FormatBindUser(%q) = %q, want %q", saisi, got, attendu)
		}
	}
}

func TestValidateFormatsSimpleBindUser(t *testing.T) {
	cfg := testConfigSimple()
	cfg.BindDN = "Administrator"
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.BindDN != "Administrator@EDUSYNC.LOCAL" {
		t.Errorf("BindDN = %q, want Administrator@EDUSYNC.LOCAL", cfg.BindDN)
	}
}

func TestValidateFormatsNTLMBindUser(t *testing.T) {
	cfg := testConfigSimple()
	cfg.AuthMethod, cfg.BindDN = AuthNTLM, "Administrator"
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.BindDN != "Administrator@EDUSYNC.LOCAL" {
		t.Errorf("BindDN = %q, want Administrator@EDUSYNC.LOCAL", cfg.BindDN)
	}
}
