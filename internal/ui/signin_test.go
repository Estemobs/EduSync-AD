package ui

import (
	"crypto/tls"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-ldap/ldap/v3"

	"github.com/estemobs/EduSync-AD/internal/audit"
)

func signInForm(password string) url.Values {
	return url.Values{
		"domaine": {"EDUSYNC.LOCAL"}, "controleur": {"127.0.0.1"},
		"utilisateur": {"Administrator"}, "motdepasse": {password}, "verify_cert": {"0"},
	}
}

func hasSession(cookies []*http.Cookie) bool {
	for _, c := range cookies {
		if c.Name == cookieSession && c.Value != "" {
			return true
		}
	}
	return false
}

// A directory may accept a bind without password as anonymous: it never opens
// a session, even when no controller answers.
func TestSignInRefusesEmptyPassword(t *testing.T) {
	s, _ := nouveauServeur(t)
	w := demander(t, s, "POST", "/login", signInForm(""), nil)
	if w.Code != http.StatusUnprocessableEntity || hasSession(w.Result().Cookies()) {
		t.Fatalf("code %d, session opened: %v", w.Code, hasSession(w.Result().Cookies()))
	}
	entries, err := s.journal.List(audit.Filter{})
	if err != nil || len(entries) != 1 || entries[0].Resultat != "echec" {
		t.Fatalf("log: %v %+v", err, entries)
	}
}

func TestDashboardTellsTheControllerIsUnreachable(t *testing.T) {
	s, _, headers := preparerAssistant(t, false)
	if body := demander(t, s, "GET", "/app", nil, headers).Body.String(); !strings.Contains(body, "mot de passe non vérifié") {
		t.Errorf("no warning on the dashboard: %.300s", body)
	}
}

// Two sessions with the same user name must not share their AD access.
func TestPoolBelongsToOneSession(t *testing.T) {
	s, _, headers := preparerAssistant(t, true)
	first := s.sessions[strings.TrimPrefix(headers["Cookie"], cookieSession+"=")]
	if _, err := s.getPool(first); err != nil {
		t.Fatalf("first session: %v", err)
	}
	second := s.sessions[ouvrirSessionLocale(t, s).Value]
	if _, err := s.getPool(second); err == nil {
		t.Fatal("the second session got the pool of the first one")
	}
}

func TestSignOutWithUnknownCookie(t *testing.T) {
	s, _ := nouveauServeur(t)
	w := demander(t, s, "POST", "/logout", nil, map[string]string{"Cookie": cookieSession + "=stale"})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("code %d", w.Code)
	}
	// The lock must be free again.
	demander(t, s, "GET", "/app", nil, map[string]string{"Cookie": cookieSession + "=stale"})
}

func TestSignInRefusesWrongPasswordOnRealAD(t *testing.T) {
	b := newADBrowser(t)
	b.post("/app/explorer/tree", url.Values{}) // the administrator's pool is open
	for _, password := range []string{"totally-wrong", ""} {
		w := demander(t, b.s, "POST", "/login", signInForm(password), nil)
		if w.Code != http.StatusUnprocessableEntity || hasSession(w.Result().Cookies()) {
			t.Errorf("password %q: code %d, session opened: %v", password, w.Code, hasSession(w.Result().Cookies()))
		}
	}
	b.post("/app/explorer/tree", url.Values{}) // and still is
}

// An offline session connects by itself once the controller is back.
func TestOfflineSessionReconnectsOnRealAD(t *testing.T) {
	b := newADBrowser(t)
	sess := b.session()
	b.s.mu.Lock()
	_ = b.s.adPools[sess.ID].Close()
	delete(b.s.adPools, sess.ID)
	sess.Offline = true
	b.s.mu.Unlock()
	b.post("/app/explorer/tree", url.Values{})
	if sess.Offline {
		t.Error("still flagged as offline")
	}

	// An expired session leaves no pool behind.
	sess.CreeLe = sess.CreeLe.Add(-2 * dureeSession)
	demander(t, b.s, "GET", "/app", nil, map[string]string{"Cookie": cookieSession + "=" + sess.ID})
	if len(b.s.adPools) != 0 {
		t.Error("pool of the expired session kept")
	}
}

// A refused certificate must stop the sign-in: it must neither open an offline
// session nor try the other port without the verification.
func TestCertificateErrorIsNotAnOfflineController(t *testing.T) {
	srv := httptest.NewTLSServer(nil)
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "https://")
	_, direct := tls.Dial("tcp", addr, &tls.Config{MinVersion: tls.VersionTLS12})
	startTLS := ldap.NewError(ldap.ErrorNetwork, fmt.Errorf("TLS handshake failed (%v)", direct))
	for name, err := range map[string]error{"LDAPS": fmt.Errorf("dial: %w", direct), "StartTLS": startTLS} {
		if !certificateError(err) || unreachable(err) {
			t.Errorf("%s: certificate error %v, unreachable %v: %v", name, certificateError(err), unreachable(err), err)
		}
	}
	if refused := ldap.NewError(ldap.ErrorNetwork, errors.New("connection refused")); certificateError(refused) || !unreachable(refused) {
		t.Error("a closed port is not a certificate error")
	}
}

// A controller without a certificate answers StartTLS with "unavailable": the
// advice about verifying the certificate would mislead.
func TestControllerWithoutCertificateHasItsOwnMessage(t *testing.T) {
	noCert := fmt.Errorf("ad: StartTLS on dc:389: %w", ldap.NewError(ldap.LDAPResultUnavailable, errors.New("unavailable")))
	if got, want := formaterErreurConnexion(noCert, "en"), Tr("en", "erreur.connexion_ad_tls", noCert.Error()); got != want {
		t.Errorf("no certificate: %s", got)
	}
	// The text holds "tls" too: a network failure during StartTLS stays one.
	cut := fmt.Errorf("ad: StartTLS on dc:389: %w", ldap.NewError(ldap.ErrorNetwork, errors.New("read: connection reset by peer")))
	if got, want := formaterErreurConnexion(cut, "en"), Tr("en", "erreur.connexion_ad_reseau"); got != want {
		t.Errorf("connection cut: %s", got)
	}
	refused := errors.New("tls: failed to verify certificate: x509: unknown authority")
	if got, want := formaterErreurConnexion(refused, "en"), Tr("en", "erreur.connexion_ad_certificat", refused.Error()); got != want {
		t.Errorf("unverified certificate: %s", got)
	}
}

func TestSignInVerifiesTheCertificateByDefault(t *testing.T) {
	for query, skip := range map[string]bool{"": false, "verify_cert=0&verify_cert=1": false, "verify_cert=0": true} {
		r := httptest.NewRequest("POST", "/login", strings.NewReader(query))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		_ = r.ParseForm()
		if got := certCheckUnticked(r); got != skip {
			t.Errorf("%q: unticked = %v", query, got)
		}
	}
	s, _ := nouveauServeur(t)
	if body := demander(t, s, "GET", "/login", nil, nil).Body.String(); !strings.Contains(body, `value="1" checked`) {
		t.Error("the box is not ticked on a new installation")
	}
}

func TestSignInRefusesUnreadableCA(t *testing.T) {
	s, _ := nouveauServeur(t)
	form := signInForm("secret")
	form.Set("ca_cert_path", filepath.Join(t.TempDir(), "missing.pem"))
	w := demander(t, s, "POST", "/login", form, nil)
	if w.Code != http.StatusUnprocessableEntity || hasSession(w.Result().Cookies()) {
		t.Fatalf("code %d, session opened: %v", w.Code, hasSession(w.Result().Cookies()))
	}
}

func TestSignInRefusesUnknownCertificateOnRealAD(t *testing.T) {
	b := newADBrowser(t)
	body := demander(t, b.s, "GET", "/login", nil, nil).Body.String()
	if strings.Contains(body, `value="1" checked`) {
		t.Error("the unticked box is not remembered")
	}
	form := signInForm("TestPass123")
	form.Set("verify_cert", "1")
	w := demander(t, b.s, "POST", "/login", form, nil)
	if w.Code != http.StatusUnprocessableEntity || hasSession(w.Result().Cookies()) {
		t.Fatalf("code %d, session opened: %v", w.Code, hasSession(w.Result().Cookies()))
	}
}

// The certificate authority given on the sign-in page serves for the sign-in
// and for the connections opened afterwards, and is proposed the next time.
func TestSignInWithCertificateAuthorityOnRealAD(t *testing.T) {
	b := newADBrowser(t)
	conn, err := tls.Dial("tcp", "127.0.0.1:636", &tls.Config{InsecureSkipVerify: true}) //nolint:gosec // reads the self-signed certificate of the test AD
	if err != nil {
		t.Fatal(err)
	}
	chain := conn.ConnectionState().PeerCertificates
	_ = conn.Close()
	ca := filepath.Join(t.TempDir(), "ca.pem")
	block := &pem.Block{Type: "CERTIFICATE", Bytes: chain[len(chain)-1].Raw}
	if err := os.WriteFile(ca, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}

	form := signInForm("TestPass123")
	form.Set("verify_cert", "1")
	form.Set("ca_cert_path", ca)
	w := demander(t, b.s, "POST", "/login", form, nil)
	b.cookie = nil
	for _, c := range w.Result().Cookies() {
		if c.Name == cookieSession {
			b.cookie = c
		}
	}
	if b.cookie == nil {
		t.Fatalf("code %d, no session: %.300s", w.Code, w.Body.String())
	}
	sess := b.session()
	if sess.SkipCertCheck || sess.CACertPath != ca {
		t.Errorf("session: skip %v, CA %q", sess.SkipCertCheck, sess.CACertPath)
	}
	pool, err := b.s.openPool(t.Context(), sess)
	if err != nil {
		t.Fatalf("pool with a verified certificate: %v", err)
	}
	pool.Close()
	body := demander(t, b.s, "GET", "/login", nil, nil).Body.String()
	if !strings.Contains(body, `value="1" checked`) || !strings.Contains(body, ca) {
		t.Error("the certificate settings are not proposed again")
	}
}
