package ui

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/estemobs/EduSync-AD/internal/audit"
)

func signInForm(password string) url.Values {
	return url.Values{
		"domaine": {"EDUSYNC.LOCAL"}, "controleur": {"127.0.0.1"},
		"utilisateur": {"Administrator"}, "motdepasse": {password},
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
