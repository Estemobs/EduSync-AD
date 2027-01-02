package ui

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/estemobs/EduSync-AD/internal/audit"
	"github.com/estemobs/EduSync-AD/internal/classspaces"
	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/estemobs/EduSync-AD/internal/grouptemplates"
	"github.com/estemobs/EduSync-AD/internal/label"
	"github.com/estemobs/EduSync-AD/internal/mailer"
	"github.com/estemobs/EduSync-AD/internal/multisite"
	"github.com/estemobs/EduSync-AD/internal/progress"
	"github.com/estemobs/EduSync-AD/internal/rbac"
	"github.com/estemobs/EduSync-AD/internal/vault"
)

// saveFrenchConfig selects French, the language the page assertions are
// written in (English is the default).
func saveFrenchConfig(t testing.TB, path string) {
	t.Helper()
	cfg := config.DefaultAppConfig()
	cfg.Langue = "fr"
	if err := config.Save(cfg, path); err != nil {
		t.Fatalf("saving the configuration: %v", err)
	}
}

// TestDefaultLanguage checks the language of a new installation, and that
// a saved choice is kept.
func TestDefaultLanguage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	s, err := New(Options{ConfigPath: path, AuditPath: filepath.Join(t.TempDir(), "journal.db"), Version: "test"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	page := demander(t, s, "GET", "/login", nil, nil).Body.String()
	if !strings.Contains(page, Tr("en", "login.titre")) || !strings.Contains(page, `lang="en"`) {
		t.Error("a new installation must open in English")
	}
	saveFrenchConfig(t, path)
	page = demander(t, s, "GET", "/login", nil, nil).Body.String()
	if !strings.Contains(page, Tr("fr", "login.titre")) || !strings.Contains(page, `lang="fr"`) {
		t.Error("a saved French choice must be kept")
	}
}

func nouveauServeur(t *testing.T) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	saveFrenchConfig(t, filepath.Join(dir, "config.json"))
	s, err := New(Options{
		ConfigPath: filepath.Join(dir, "config.json"),
		AuditPath:  filepath.Join(dir, "journal.db"),
		Version:    "0.0.0-test",
	})
	if err != nil {
		t.Fatalf("creating the server: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, dir
}

func demander(t testing.TB, s *Server, methode, chemin string, form url.Values, entetes map[string]string) *httptest.ResponseRecorder {
	t.Helper()

	var corps io.Reader
	if form != nil {
		corps = strings.NewReader(form.Encode())
	}
	r := httptest.NewRequest(methode, chemin, corps)
	if form != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range entetes {
		r.Header.Set(k, v)
	}

	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

// ouvrirSession performs a complete login and returns the session cookie.
func ouvrirSession(t *testing.T, s *Server) *http.Cookie {
	t.Helper()
	w := demander(t, s, "POST", "/login", url.Values{
		"domaine":     {"EDUSYNC.LOCAL"},
		"controleur":  {"dc1.edusync.local"},
		"utilisateur": {"Administrator"},
		"motdepasse":  {"TestPass123"}, "verify_cert": {"0"},
	}, nil)

	if w.Code != http.StatusSeeOther {
		t.Fatalf("code = %d, expected 303 (body: %s)", w.Code, w.Body.String())
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == cookieSession && c.Value != "" {
			return c
		}
	}
	t.Fatal("session cookie missing")
	return nil
}

func TestAccueilAfficheLaConnexion(t *testing.T) {
	s, _ := nouveauServeur(t)

	w := demander(t, s, "GET", "/", nil, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, "Connexion au domaine") {
		t.Error("the sign-in page must be shown")
	}
	if !strings.Contains(body, "0.0.0-test") {
		t.Error("the version must be on the page")
	}
	if !strings.Contains(body, "/static/js/htmx.min.js") {
		t.Error("HTMX must be loaded")
	}
	if !strings.Contains(body, "/static/css/tailwind.css") {
		t.Error("Tailwind must be loaded")
	}
}

func TestConnexionRefuseeSiChampsManquants(t *testing.T) {
	s, _ := nouveauServeur(t)

	w := demander(t, s, "POST", "/login", url.Values{}, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("code = %d, expected 422", w.Code)
	}
	body := w.Body.String()
	for _, attendu := range []string{"domaine est obligatoire", "contrôleur de domaine est obligatoire", "utilisateur est obligatoire"} {
		if !strings.Contains(body, attendu) {
			t.Errorf("message missing: %q (body: %s)", attendu, body)
		}
	}
}

func TestConnexionReussie(t *testing.T) {
	s, _ := nouveauServeur(t)

	w := demander(t, s, "POST", "/login", url.Values{
		"domaine":     {"EDUSYNC.LOCAL"},
		"controleur":  {"dc1"},
		"utilisateur": {"admin"},
		"motdepasse":  {"TestPass123"}, "verify_cert": {"0"},
	}, nil)

	if w.Code != http.StatusSeeOther {
		t.Fatalf("code = %d, expected 303", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != "/app" {
		t.Errorf("Location = %q, expected /app", loc)
	}

	var cookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == cookieSession {
			cookie = c
		}
	}
	if cookie == nil || cookie.Value == "" {
		t.Fatal("session cookie is missing")
	}
	if !cookie.HttpOnly {
		t.Error("the session cookie must be HttpOnly")
	}
}

// TestConnexionViaHTMX checks the variant used by the interface.
func TestConnexionViaHTMX(t *testing.T) {
	s, _ := nouveauServeur(t)

	w := demander(t, s, "POST", "/login", url.Values{
		"domaine":     {"EDUSYNC.LOCAL"},
		"controleur":  {"dc1"},
		"utilisateur": {"admin"},
		"motdepasse":  {"TestPass123"}, "verify_cert": {"0"},
	}, map[string]string{"HX-Request": "true"})

	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, expected 200", w.Code)
	}
	if vers := w.Header().Get("HX-Redirect"); vers != "/app" {
		t.Errorf("HX-Redirect = %q, expected /app", vers)
	}
}

func TestTableauBordProtege(t *testing.T) {
	s, _ := nouveauServeur(t)

	w := demander(t, s, "GET", "/app", nil, nil)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("code = %d, expected 303", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != "/login" {
		t.Errorf("Location = %q, expected /login", loc)
	}
}

func TestTableauBordApresConnexion(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "GET", "/app", nil, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	body := w.Body.String()
	for _, attendu := range []string{"Tableau de bord", "EDUSYNC.LOCAL", "dc1.edusync.local", "0.0.0-test"} {
		if !strings.Contains(body, attendu) {
			t.Errorf("content missing: %q", attendu)
		}
	}
}

func TestDeconnexion(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "POST", "/logout", nil, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/login" {
		t.Fatalf("code=%d location=%q", w.Code, w.Header().Get("Location"))
	}

	// The old token must no longer open the application.
	apres := demander(t, s, "GET", "/app", nil, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if apres.Code != http.StatusSeeOther || apres.Header().Get("Location") != "/login" {
		t.Errorf("the session must be invalid after the sign-out (code=%d)", apres.Code)
	}
}

// TestJournaliseConnexionEtDeconnexion: the log is the heart of the
// traceability, it must be filled in from the login onwards.
func TestJournaliseConnexionEtDeconnexion(t *testing.T) {
	s, dir := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	l, err := audit.Open(filepath.Join(dir, "journal.db"))
	if err != nil {
		t.Fatalf("reopening the log: %v", err)
	}
	defer l.Close() //nolint:errcheck

	entries, err := l.List(audit.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("%d entries, expected 1 (sign-in)", len(entries))
	}
	if entries[0].ActionType != "connexion" {
		t.Errorf("action = %q, expected connexion", entries[0].ActionType)
	}
	if entries[0].Utilisateur != "Administrator" {
		t.Errorf("operator = %q", entries[0].Utilisateur)
	}
	if entries[0].Domaine != "EDUSYNC.LOCAL" {
		t.Errorf("domaine = %q", entries[0].Domaine)
	}

	demander(t, s, "POST", "/logout", nil, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if n, _ := l.Count(); n != 2 {
		t.Errorf("%d entries after the sign-out, expected 2", n)
	}
}

func TestAssetsStatiques(t *testing.T) {
	s, _ := nouveauServeur(t)

	for _, chemin := range []string{
		"/static/js/htmx.min.js",
		"/static/js/alpine.min.js",
		"/static/js/app.js",
		"/static/css/tailwind.css",
		"/static/icon.svg",
	} {
		w := demander(t, s, "GET", chemin, nil, nil)
		if w.Code != http.StatusOK {
			t.Errorf("%s: code = %d", chemin, w.Code)
		}
		if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "text/css") && !strings.Contains(ct, "javascript") && !strings.Contains(ct, "image/svg+xml") {
			t.Errorf("%s: Content-Type = %q", chemin, ct)
		}
	}
}

func TestChangementDeLangue(t *testing.T) {
	s, dir := nouveauServeur(t)

	w := demander(t, s, "POST", "/langue", url.Values{"langue": {"en"}}, nil)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("code = %d", w.Code)
	}
	var cookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == cookieLangue {
			cookie = c
		}
	}
	if cookie == nil || cookie.Value != "en" {
		t.Fatal("language cookie missing or wrong")
	}

	// The preference is persisted in config.json (can be shared with Python).
	cfg, err := config.Load(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Langue != "en" {
		t.Errorf("config.Langue = %q, expected en", cfg.Langue)
	}

	page := demander(t, s, "GET", "/login", nil, map[string]string{"Cookie": cookieLangue + "=en"})
	if !strings.Contains(page.Body.String(), "Domain sign-in") {
		t.Errorf("the page must be in English (body: %s)", page.Body.String())
	}

	// Back to French.
	anglais := demander(t, s, "POST", "/langue", url.Values{"langue": {"fr"}},
		map[string]string{"Cookie": cookieLangue + "=en"})
	if anglais.Code != http.StatusSeeOther {
		t.Errorf("code = %d", anglais.Code)
	}
}

func TestChangementDeTheme(t *testing.T) {
	s, dir := nouveauServeur(t)

	w := demander(t, s, "POST", "/theme", url.Values{"theme": {"sombre"}}, nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("code = %d, expected 204", w.Code)
	}

	cfg, err := config.Load(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Theme != "sombre" {
		t.Errorf("config.Theme = %q, expected sombre", cfg.Theme)
	}

	if code := demander(t, s, "POST", "/theme", url.Values{"theme": {"invalide"}}, nil).Code; code != http.StatusBadRequest {
		t.Errorf("an unknown theme must be refused (code %d)", code)
	}
}

// TestPageDeConnexionRefleteLeTheme: the "sombre" class must be set
// from the first rendering (no bright flash at startup).
func TestPageDeConnexionRefleteLeTheme(t *testing.T) {
	s, _ := nouveauServeur(t)

	w := demander(t, s, "GET", "/login", nil, map[string]string{"Cookie": cookieTheme + "=sombre"})
	if !strings.Contains(w.Body.String(), `class="sombre"`) {
		t.Error("the dark class must be applied to <html>")
	}
}

func TestRoutesInconnues(t *testing.T) {
	s, _ := nouveauServeur(t)
	w := demander(t, s, "GET", "/nimporte/quoi", nil, nil)
	if w.Code != http.StatusNotFound {
		t.Errorf("code = %d, expected 404", w.Code)
	}
}

// TestDictionnaireComplet guarantees that no key exists in only one
// language: otherwise a label would be displayed as a key ("dash.titre").
func TestDictionnaireComplet(t *testing.T) {
	for cle := range messages["fr"] {
		if _, ok := messages["en"][cle]; !ok {
			t.Errorf("key missing from English: %s", cle)
		}
	}
	for cle := range messages["en"] {
		if _, ok := messages["fr"][cle]; !ok {
			t.Errorf("key missing from French: %s", cle)
		}
	}
}

func TestTrRepli(t *testing.T) {
	if got := Tr("fr", "login.titre"); got != "Connexion au domaine" {
		t.Errorf("Tr(fr) = %q", got)
	}
	if got := Tr("zz", "login.titre"); got != "Domain sign-in" {
		t.Errorf("an unknown language must fall back to English (got %q)", got)
	}
	if got := Tr("fr", "cle.absente"); got != "cle.absente" {
		t.Errorf("an unknown key must be returned as is (got %q)", got)
	}
}

// TestFichiersDeConfigEcrites checks the result really written to disk.
func TestFichiersDeConfigEcrites(t *testing.T) {
	s, dir := nouveauServeur(t)
	demander(t, s, "POST", "/theme", url.Values{"theme": {"sombre"}}, nil)
	demander(t, s, "POST", "/langue", url.Values{"langue": {"en"}}, nil)

	raw, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("config.json missing: %v", err)
	}
	if !strings.Contains(string(raw), `"theme": "sombre"`) || !strings.Contains(string(raw), `"langue": "en"`) {
		t.Errorf("preferences not saved: %s", raw)
	}
}

// ─── Progress (A12) ──────────────────────────────────────────────────

func TestProgressListVide(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "GET", "/app/progress/list", nil, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "Aucune opération en cours") {
		t.Errorf("should show no operation, body: %s", w.Body.String())
	}
}

func TestProgressAnnuler(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	// Create an operation directly through the tracker of the server.
	opID, _ := s.nouvelOperation("import")
	s.majProgression(opID, 3, "traitement en cours")

	// Cancel the operation.
	w := demander(t, s, "POST", "/app/progress/cancel", url.Values{"id": {opID}}, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "annule") {
		t.Errorf("should confirm the cancellation, body: %s", w.Body.String())
	}

	// Check that the operation is cancelled.
	op := s.progress.Get(opID)
	if op == nil || op.Statut != progress.StatutAnnule {
		t.Errorf("status = %q, expected annule", op.Statut)
	}
}

func TestProgressAnnulerIDInconnu(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "POST", "/app/progress/cancel", url.Values{"id": {"op-inexistant"}}, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusNotFound {
		t.Errorf("code = %d, expected 404", w.Code)
	}
}

func TestProgressPage(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "GET", "/app/progress", nil, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "Suivi des opérations") {
		t.Errorf("title missing, body: %s", w.Body.String())
	}
}

// TestProgressAnnulerSansSession checks that the cancellation is protected by auth.
func TestProgressAnnulerSansSession(t *testing.T) {
	s, _ := nouveauServeur(t)

	w := demander(t, s, "POST", "/app/progress/cancel", url.Values{"id": {"op-1"}}, nil)
	if w.Code != http.StatusSeeOther {
		t.Errorf("code = %d, expected 303 (redirect to login)", w.Code)
	}
}

// ─── Profiles (M13) ──────────────────────────────────────────────

func TestProfilsPage(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "GET", "/app/profils", nil, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "Profils utilisateurs") {
		t.Errorf("title missing, body: %s", w.Body.String())
	}
}

func TestProfilsSimule(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "POST", "/app/profils/simulate", url.Values{
		"user_dn": {"CN=Jean Dupont,OU=Users,DC=X"},
		"type":    {"itinérant"},
		"chemin":  {"\\\\srv\\profil\\%USERNAME%"},
	}, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "attente_ad") {
		t.Errorf("expected status attente_ad, body: %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "itinérant") {
		t.Errorf("type missing, body: %s", w.Body.String())
	}
}

func TestProfilsExecute(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "POST", "/app/profils/execute", url.Values{
		"user_dn": {"CN=Jean Dupont,OU=Users,DC=X"},
		"type":    {"local"},
	}, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "attente_ad") {
		t.Errorf("expected status attente_ad, body: %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "local") {
		t.Errorf("type missing, body: %s", w.Body.String())
	}
}

func TestProfilsSansSession(t *testing.T) {
	s, _ := nouveauServeur(t)

	w := demander(t, s, "GET", "/app/profils", nil, nil)
	if w.Code != http.StatusSeeOther {
		t.Errorf("code = %d, expected 303 (redirect to login)", w.Code)
	}
}

// ─── Logon hours (M16) ───────────────────────────────────────────────────────

func TestLogonHoursPage(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "GET", "/app/logon-hours", nil, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "Heures de connexion") {
		t.Errorf("title missing, body: %s", w.Body.String())
	}
}

func TestLogonHoursSimule(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "POST", "/app/logon-hours/simulate", url.Values{
		"user_dn": {"CN=Jean Dupont,OU=Users,DC=X"},
		"preset":  {"cours"},
	}, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "attente_ad") {
		t.Errorf("expected status attente_ad, body: %s", w.Body.String())
	}
}

func TestLogonHoursExecute(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "POST", "/app/logon-hours/execute", url.Values{
		"user_dn": {"CN=Jean Dupont,OU=Users,DC=X"},
		"preset":  {"admin"},
	}, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "attente_ad") {
		t.Errorf("expected status attente_ad, body: %s", w.Body.String())
	}
}

func TestLogonHoursSansSession(t *testing.T) {
	s, _ := nouveauServeur(t)

	w := demander(t, s, "GET", "/app/logon-hours", nil, nil)
	if w.Code != http.StatusSeeOther {
		t.Errorf("code = %d, expected 303 (redirect to login)", w.Code)
	}
}

// ─── Logon scripts (M15) ──────────────────────────────────────────────────────

func TestLogonScriptsPage(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "GET", "/app/logon-scripts", nil, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "Scripts de connexion") {
		t.Errorf("title missing, body: %s", w.Body.String())
	}
}

func TestLogonScriptsSimule(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "POST", "/app/logon-scripts/simulate", url.Values{
		"user_dn": {"CN=Jean Dupont,OU=Users,DC=X"},
		"script":  {"logon.bat"},
	}, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "attente_ad") {
		t.Errorf("expected status attente_ad, body: %s", w.Body.String())
	}
}

func TestLogonScriptsExecute(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "POST", "/app/logon-scripts/execute", url.Values{
		"user_dn": {"CN=Jean Dupont,OU=Users,DC=X"},
		"script":  {"logon.bat"},
	}, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "attente_ad") {
		t.Errorf("expected status attente_ad, body: %s", w.Body.String())
	}
}

func TestLogonScriptsSansSession(t *testing.T) {
	s, _ := nouveauServeur(t)

	w := demander(t, s, "GET", "/app/logon-scripts", nil, nil)
	if w.Code != http.StatusSeeOther {
		t.Errorf("code = %d, expected 303 (redirect to login)", w.Code)
	}
}

// A script body pasted in the field must never reach scriptPath.
func TestLogonScriptsRejectsContent(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	for _, action := range []string{"simulate", "execute"} {
		w := demander(t, s, "POST", "/app/logon-scripts/"+action, url.Values{
			"user_dn": {"CN=Jean Dupont,OU=Users,DC=X"},
			"script":  {"@echo off\nnet use H: logon.bat"},
		}, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
		if body := w.Body.String(); !strings.Contains(body, "NETLOGON") || strings.Contains(body, "attente_ad") {
			t.Errorf("%s: content accepted: %s", action, body)
		}
	}
}

// ─── Home folders (M17) ──────────────────────────────────────────────────────

func TestHomeDirsPage(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "GET", "/app/homedirs", nil, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "Dossiers personnels") {
		t.Errorf("title missing, body: %s", w.Body.String())
	}
}

func TestHomeDirsSimule(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "POST", "/app/homedirs/simulate", url.Values{
		"user_dn":        {"CN=Jean Dupont,OU=Users,DC=X"},
		"type":           {"standard"},
		"chemin":         {"\\\\srv\\homes\\%USERNAME%"},
		"lettre_lecteur": {"H"},
	}, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "attente_ad") {
		t.Errorf("expected status attente_ad, body: %s", w.Body.String())
	}
}

func TestHomeDirsExecute(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "POST", "/app/homedirs/execute", url.Values{
		"user_dn":        {"CN=Jean Dupont,OU=Users,DC=X"},
		"type":           {"standard"},
		"chemin":         {"\\\\srv\\homes\\%USERNAME%"},
		"lettre_lecteur": {"H"},
	}, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "attente_ad") {
		t.Errorf("expected status attente_ad, body: %s", w.Body.String())
	}
}

func TestHomeDirsSansSession(t *testing.T) {
	s, _ := nouveauServeur(t)

	w := demander(t, s, "GET", "/app/homedirs", nil, nil)
	if w.Code != http.StatusSeeOther {
		t.Errorf("code = %d, expected 303 (redirect to login)", w.Code)
	}
}

// ─── ID photos (M12) ───────────────────────────────────────────────────────

func TestPhotosPage(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "GET", "/app/photos", nil, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "Photos d") {
		t.Errorf("title missing, body: %s", w.Body.String())
	}
}

func TestPhotosSimule(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "POST", "/app/photos/simulate", url.Values{
		"user_dn": {"CN=Jean Dupont,OU=Users,DC=X"},
		"type":    {"vignette"},
		"chemin":  {"/photos/jean.jpg"},
	}, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "attente_ad") {
		t.Errorf("expected status attente_ad, body: %s", w.Body.String())
	}
}

func TestPhotosExecute(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "POST", "/app/photos/execute", url.Values{
		"user_dn": {"CN=Jean Dupont,OU=Users,DC=X"},
		"type":    {"passeport"},
		"chemin":  {"/photos/jean.jpg"},
	}, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "attente_ad") {
		t.Errorf("expected status attente_ad, body: %s", w.Body.String())
	}
}

func TestPhotosSansSession(t *testing.T) {
	s, _ := nouveauServeur(t)

	w := demander(t, s, "GET", "/app/photos", nil, nil)
	if w.Code != http.StatusSeeOther {
		t.Errorf("code = %d, expected 303 (redirect to login)", w.Code)
	}
}

// ─── Shared class spaces (M18) ────────────────────────────────────────────

func TestClassSpacesPage(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "GET", "/app/class-spaces", nil, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	corps := w.Body.String()
	if !strings.Contains(corps, "Espaces partag") {
		t.Errorf("title missing, body: %s", corps)
	}
	if !strings.Contains(corps, "share_root") {
		t.Errorf("configuration form missing")
	}
}

func TestClassSpacesConfig(t *testing.T) {
	s, dir := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "POST", "/app/class-spaces/config", url.Values{
		"share_root":     {`\\fs01\classes`},
		"modele_dossier": {"%GROUP%"},
		"teachers_group": {"CN=Profs,DC=lycee,DC=local"},
		"teachers_ou":    {"OU=Profs,DC=lycee,DC=local"},
		"auto_creation":  {"1"},
	}, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body: %s", w.Code, w.Body.String())
	}

	cfg := classspaces.ChargerConfig(dir)
	if cfg.PartageRacine != `\\fs01\classes` {
		t.Errorf("PartageRacine = %q", cfg.PartageRacine)
	}
	if cfg.GroupeProfs != "CN=Profs,DC=lycee,DC=local" {
		t.Errorf("GroupeProfs = %q", cfg.GroupeProfs)
	}
	if !cfg.AutoSurCreation {
		t.Error("AutoSurCreation should be true")
	}
}

func TestClassSpacesConfigInvalide(t *testing.T) {
	s, dir := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "POST", "/app/class-spaces/config", url.Values{
		"share_root":     {"D:/classes"}, // non UNC
		"modele_dossier": {"%GROUP%"},
	}, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	// Invalid configuration: nothing must be saved.
	if cfg := classspaces.ChargerConfig(dir); cfg.PartageRacine == "D:/classes" {
		t.Error("an invalid configuration must not be saved")
	}
}

func TestClassSpacesPlan(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "POST", "/app/class-spaces/plan", url.Values{
		"group_dn":   {"CN=6emeA,OU=Classes,DC=lycee,DC=local"},
		"group_name": {"6emeA"},
	}, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body: %s", w.Code, w.Body.String())
	}
	corps := w.Body.String()
	if !strings.Contains(corps, "attente_ad") {
		t.Errorf("expected status attente_ad, body: %s", corps)
	}
	if !strings.Contains(corps, `classes\6emeA`) {
		t.Errorf("space path missing, body: %s", corps)
	}
}

func TestClassSpacesCreationScript(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "POST", "/app/class-spaces/creation-script", url.Values{
		"group_name": {"6emeA"},
	}, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "New-SmbShare") {
		t.Errorf("creation script missing, body: %s", w.Body.String())
	}
}

func TestClassSpacesSyncScript(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "POST", "/app/class-spaces/sync-script", url.Values{
		"group_dn":   {"CN=6emeA,OU=Classes,DC=lycee,DC=local"},
		"group_name": {"6emeA"},
	}, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "Get-ADGroupMember") {
		t.Errorf("sync script missing, body: %s", w.Body.String())
	}
}

func TestClassSpacesSansSession(t *testing.T) {
	s, _ := nouveauServeur(t)

	w := demander(t, s, "GET", "/app/class-spaces", nil, nil)
	if w.Code != http.StatusSeeOther {
		t.Errorf("code = %d, expected 303 (redirect to login)", w.Code)
	}
}

func TestClassSpacesMarkSyncedSansAd(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "POST", "/app/class-spaces/mark-synced", url.Values{
		"group_dn":   {"CN=6emeA,OU=Classes,DC=lycee,DC=local"},
		"group_name": {"6emeA"},
	}, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "AD connection required") {
		t.Errorf("expected a message, body: %s", w.Body.String())
	}
}

// ─── SQLite AD cache (T2) ─────────────────────────────────────────────────

func TestADCachePage(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "GET", "/app/ad-cache", nil, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	corps := w.Body.String()
	if !strings.Contains(corps, "Cache AD local") {
		t.Errorf("title missing, body: %s", corps)
	}
	if !strings.Contains(corps, "ad-cache/search") {
		t.Errorf("search form missing")
	}
}

func TestADCacheSearchVide(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "POST", "/app/ad-cache/search", url.Values{"query": {"ali"}},
		map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "Aucun résultat") {
		t.Errorf("expected an empty cache, body: %s", w.Body.String())
	}
}

func TestADCacheSearchSansQuery(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "POST", "/app/ad-cache/search", url.Values{"query": {""}},
		map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "obligatoire") {
		t.Errorf("expected an error message, body: %s", w.Body.String())
	}
}

func TestADCacheSyncSansAd(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "POST", "/app/ad-cache/sync", url.Values{"complet": {"1"}},
		map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "Connexion AD requise") {
		t.Errorf("expected the attente_ad message, body: %s", w.Body.String())
	}
}

func TestADCacheSansSession(t *testing.T) {
	s, _ := nouveauServeur(t)

	w := demander(t, s, "GET", "/app/ad-cache", nil, nil)
	if w.Code != http.StatusSeeOther {
		t.Errorf("code = %d, expected 303 (redirect to login)", w.Code)
	}
}

// ─── Advanced import/export (M22) ────────────────────────────────────────

func TestAdvancedIOPage(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "GET", "/app/advanced-io", nil, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "Import / Export avancés") {
		t.Errorf("title missing, body: %s", w.Body.String())
	}
}

func TestAdvancedIOValidateFilter(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "POST", "/app/advanced-io/validate-filter", url.Values{"filtre": {"(&(objectClass=user))"}},
		map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "Filtre valide") {
		t.Errorf("expected a valid filter, body: %s", w.Body.String())
	}

	w = demander(t, s, "POST", "/app/advanced-io/validate-filter", url.Values{"filtre": {"objectClass=user"}},
		map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if !strings.Contains(w.Body.String(), "parentheses") {
		t.Errorf("expected an error message, body: %s", w.Body.String())
	}
}

func TestAdvancedIOSource(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "POST", "/app/advanced-io/source", url.Values{
		"mode":  {"ou"},
		"ou_dn": {"OU=Eleves,DC=lycee,DC=local"},
	}, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	corps := w.Body.String()
	if !strings.Contains(corps, "OU=Eleves,DC=lycee,DC=local") || !strings.Contains(corps, "Source valide") {
		t.Errorf("expected a source, body: %s", corps)
	}
}

func TestAdvancedIOImportSansAd(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "POST", "/app/advanced-io/import", url.Values{
		"mode":  {"ou"},
		"ou_dn": {"OU=Eleves,DC=lycee,DC=local"},
	}, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "Connexion AD requise") {
		t.Errorf("expected the attente_ad message, body: %s", w.Body.String())
	}
}

func TestAdvancedIOGEPMapping(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "POST", "/app/advanced-io/gep-mapping", url.Values{"headers": {"NOM,PRENOM,CLASSE"}},
		map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	corps := w.Body.String()
	if !strings.Contains(corps, "NOM") || !strings.Contains(corps, "PRENOM") {
		t.Errorf("expected a mapping, body: %s", corps)
	}
}

func TestAdvancedIOSansSession(t *testing.T) {
	s, _ := nouveauServeur(t)

	w := demander(t, s, "GET", "/app/advanced-io", nil, nil)
	if w.Code != http.StatusSeeOther {
		t.Errorf("code = %d, expected 303 (redirect to login)", w.Code)
	}
}

// ─── RDS / Remote Desktop (M21) ──────────────────────────────────────────

func TestRDSPage(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "GET", "/app/rds", nil, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "RDS / Bureau à distance") {
		t.Errorf("title missing, body: %s", w.Body.String())
	}
}

func TestRDSConfigEnregistrer(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)
	entetes := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}

	w := demander(t, s, "POST", "/app/rds/config", url.Values{
		"broker":       {"rdcb.lycee.local"},
		"domain":       {"LYCEE"},
		"profile_mode": {"none"},
	}, entetes)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "Configuration enregistrée") {
		t.Errorf("confirmation missing, body: %s", w.Body.String())
	}
}

func TestRDSCollectionScript(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)
	entetes := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}

	if w := demander(t, s, "POST", "/app/rds/config", url.Values{
		"broker":       {"rdcb.lycee.local"},
		"domain":       {"LYCEE"},
		"profile_mode": {"none"},
	}, entetes); w.Code != http.StatusOK {
		t.Fatalf("config: code = %d", w.Code)
	}

	w := demander(t, s, "POST", "/app/rds/collection-script", url.Values{
		"name":   {"Edu-Sciences"},
		"hosts":  {"rdsh01.lycee.local,rdsh02.lycee.local"},
		"groups": {"Profs;Eleves"},
	}, entetes)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	corps := w.Body.String()
	for _, attendu := range []string{"New-RDSessionCollection", "rdsh01.lycee.local", "LYCEE\\Profs"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("script without %q", attendu)
		}
	}
}

func TestRDSCollectionScriptNomObligatoire(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "POST", "/app/rds/collection-script", url.Values{
		"hosts": {"rdsh01"},
	}, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if !strings.Contains(w.Body.String(), "obligatoire") {
		t.Errorf("expected an error, body: %s", w.Body.String())
	}
}

func TestRDSFSLogixErreurSansConfig(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "POST", "/app/rds/fslogix-script", url.Values{},
		map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if !strings.Contains(w.Body.String(), "FSLogix") {
		t.Errorf("expected an FSLogix error, body: %s", w.Body.String())
	}
}

func TestRDSSansSession(t *testing.T) {
	s, _ := nouveauServeur(t)

	w := demander(t, s, "GET", "/app/rds", nil, nil)
	if w.Code != http.StatusSeeOther {
		t.Errorf("code = %d, expected 303 (redirect to login)", w.Code)
	}
}

// ─── Microsoft Exchange (M20) ─────────────────────────────────────────────

func TestExchangePage(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "GET", "/app/exchange", nil, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "Microsoft Exchange") {
		t.Errorf("title missing, body: %s", w.Body.String())
	}
}

func TestExchangeConfigEnregistrer(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)
	entetes := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}

	w := demander(t, s, "POST", "/app/exchange/config", url.Values{
		"mode":            {"onprem"},
		"smtp_domain":     {"lycee.fr"},
		"alias_pattern":   {"{prenom}.{nom}"},
		"mailbox_quota":   {"10GB"},
		"exchange_server": {"exch01.lycee.local"},
	}, entetes)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "Configuration enregistrée") {
		t.Errorf("confirmation missing, body: %s", w.Body.String())
	}
}

func TestExchangePlans(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)
	entetes := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}

	if w := demander(t, s, "POST", "/app/exchange/config", url.Values{
		"mode": {"onprem"}, "smtp_domain": {"lycee.fr"}, "exchange_server": {"exch01.lycee.local"},
	}, entetes); w.Code != http.StatusOK {
		t.Fatalf("config: code = %d", w.Code)
	}

	w := demander(t, s, "POST", "/app/exchange/plans", url.Values{
		"domain":  {"lycee.local"},
		"comptes": {"jdurand;Jean Durand;CN=Jean Durand,OU=Profs,DC=lycee,DC=local"},
	}, entetes)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	corps := w.Body.String()
	for _, attendu := range []string{"jdurand@lycee.fr", "jean.durand@lycee.fr", "jdurand@lycee.local"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("plans without %q: %s", attendu, corps)
		}
	}
}

func TestExchangeOnpremScript(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)
	entetes := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}

	if w := demander(t, s, "POST", "/app/exchange/config", url.Values{
		"mode": {"onprem"}, "smtp_domain": {"lycee.fr"}, "exchange_server": {"exch01.lycee.local"},
	}, entetes); w.Code != http.StatusOK {
		t.Fatalf("config: code = %d", w.Code)
	}

	w := demander(t, s, "POST", "/app/exchange/onprem-script", url.Values{
		"comptes": {"jdurand;Jean Durand"},
	}, entetes)
	if !strings.Contains(w.Body.String(), "New-PSSession -ConfigurationName Microsoft.Exchange") {
		t.Errorf("on-premises script missing, body: %s", w.Body.String())
	}
}

func TestExchangePolicyScript(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)
	entetes := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}

	if w := demander(t, s, "POST", "/app/exchange/config", url.Values{
		"mode": {"onprem"}, "smtp_domain": {"lycee.fr"}, "exchange_server": {"exch01.lycee.local"},
	}, entetes); w.Code != http.StatusOK {
		t.Fatalf("config: code = %d", w.Code)
	}

	w := demander(t, s, "POST", "/app/exchange/policy-script", url.Values{}, entetes)
	if !strings.Contains(w.Body.String(), "New-EmailAddressPolicy") {
		t.Errorf("policy missing, body: %s", w.Body.String())
	}
}

func TestExchangeSansSession(t *testing.T) {
	s, _ := nouveauServeur(t)

	w := demander(t, s, "GET", "/app/exchange", nil, nil)
	if w.Code != http.StatusSeeOther {
		t.Errorf("code = %d, expected 303 (redirect to login)", w.Code)
	}
}

// ─── Microsoft 365 / Entra ID (M19) ──────────────────────────────────────

func TestM365Page(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "GET", "/app/m365", nil, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "Microsoft 365") {
		t.Errorf("title missing, body: %s", w.Body.String())
	}
}

func TestM365ConfigEnregistrer(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)
	entetes := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}

	w := demander(t, s, "POST", "/app/m365/config", url.Values{
		"tenant_id":      {"11111111-2222-3333-4444-555555555555"},
		"client_id":      {"aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"},
		"auth_mode":      {"secret"},
		"client_secret":  {"super-secret"},
		"usage_location": {"FR"},
	}, entetes)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "Configuration enregistrée") {
		t.Errorf("confirmation missing, body: %s", w.Body.String())
	}

	// The secret must never be displayed in clear text again, even in a comment.
	w2 := demander(t, s, "GET", "/app/m365", nil, entetes)
	if strings.Contains(w2.Body.String(), "super-secret") {
		t.Error("the secret is shown again on the page")
	}
}

func TestM365UserPlans(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)
	entetes := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}

	w := demander(t, s, "POST", "/app/m365/user-plans", url.Values{
		"domain":  {"lycee.onmicrosoft.com"},
		"comptes": {"jdurand ; Jean Durand\namartin ; Alice Martin"},
	}, entetes)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	corps := w.Body.String()
	for _, attendu := range []string{"jdurand@lycee.onmicrosoft.com", "amartin@lycee.onmicrosoft.com", "2 plan(s)"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("plans without %q: %s", attendu, corps)
		}
	}
}

func TestM365GroupPlans(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)
	entetes := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}

	w := demander(t, s, "POST", "/app/m365/group-plans", url.Values{
		"kind":    {"m365"},
		"groupes": {"6ème A ; a@lycee.local ; b@lycee.local"},
	}, entetes)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	corps := w.Body.String()
	if !strings.Contains(corps, "to create") || !strings.Contains(corps, "2 membre(s)") {
		t.Errorf("unexpected group plan: %s", corps)
	}
}

func TestM365PlansSansDonnees(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)
	entetes := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}

	w := demander(t, s, "POST", "/app/m365/user-plans", url.Values{"comptes": {""}}, entetes)
	if !strings.Contains(w.Body.String(), "au moins un compte") {
		t.Errorf("error message missing: %s", w.Body.String())
	}
}

func TestM365SansSession(t *testing.T) {
	s, _ := nouveauServeur(t)

	w := demander(t, s, "GET", "/app/m365", nil, nil)
	if w.Code != http.StatusSeeOther {
		t.Errorf("code = %d, expected 303 (redirect to login)", w.Code)
	}
}

// ─── Local password vault ────────────────────────────────────────────────

func TestVaultPage(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "GET", "/app/vault", nil, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "Coffre-fort") {
		t.Errorf("title missing, body: %s", w.Body.String())
	}
}

func TestVaultRechercherEtSupprimer(t *testing.T) {
	s, dir := nouveauServeur(t)
	cookie := ouvrirSession(t, s)
	entetes := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}

	// Fill the vault of the same folder as the one used by the UI.
	v, err := vault.New(filepath.Join(dir, vault.NomFichier), filepath.Join(dir, vault.NomFichierCle))
	if err != nil {
		t.Fatalf("opening the vault: %v", err)
	}
	if err := v.Store("eleve1", "Secret123!"); err != nil {
		t.Fatal(err)
	}
	if err := v.Close(); err != nil {
		t.Fatal(err)
	}

	w := demander(t, s, "POST", "/app/vault/rechercher", url.Values{"sam": {"eleve1"}}, entetes)
	if w.Code != http.StatusOK {
		t.Fatalf("search: code = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "Secret123!") {
		t.Errorf("password missing, body: %s", w.Body.String())
	}

	wAbsent := demander(t, s, "POST", "/app/vault/rechercher", url.Values{"sam": {"inconnu"}}, entetes)
	if !strings.Contains(wAbsent.Body.String(), "Aucun mot de passe") {
		t.Errorf("not-found message missing: %s", wAbsent.Body.String())
	}

	wSuppr := demander(t, s, "POST", "/app/vault/supprimer", url.Values{"sam": {"eleve1"}}, entetes)
	if !strings.Contains(wSuppr.Body.String(), "Entrée supprimée") {
		t.Errorf("deletion confirmation is missing: %s", wSuppr.Body.String())
	}
}

func TestVaultPurger(t *testing.T) {
	s, dir := nouveauServeur(t)
	cookie := ouvrirSession(t, s)
	entetes := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}

	v, err := vault.New(filepath.Join(dir, vault.NomFichier), filepath.Join(dir, vault.NomFichierCle))
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Store("a", "x"); err != nil {
		t.Fatal(err)
	}
	if err := v.Close(); err != nil {
		t.Fatal(err)
	}

	w := demander(t, s, "POST", "/app/vault/purger", url.Values{}, entetes)
	if !strings.Contains(w.Body.String(), "Coffre purgé") {
		t.Errorf("purge confirmation missing: %s", w.Body.String())
	}
}

func TestVaultSansSession(t *testing.T) {
	s, _ := nouveauServeur(t)

	w := demander(t, s, "GET", "/app/vault", nil, nil)
	if w.Code != http.StatusSeeOther {
		t.Errorf("code = %d, expected 303 (redirect to login)", w.Code)
	}
}

// ─── Multi-site / multi-domain (M25) ─────────────────────────────────────

func TestMultisitePage(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "GET", "/app/multisite", nil, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "Multisite") {
		t.Errorf("title missing, body: %s", w.Body.String())
	}
}

func TestMultisiteAjouterEtSupprimer(t *testing.T) {
	s, dir := nouveauServeur(t)
	cookie := ouvrirSession(t, s)
	entetes := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}

	w := demander(t, s, "POST", "/app/multisite/ajouter", url.Values{
		"label":             {"Lycée Victor Hugo"},
		"domain":            {"lycee-victor-hugo.local"},
		"controller":        {"10.0.0.5"},
		"username":          {"admin"},
		"remember_password": {"1"},
		"password":          {"S3cret!"},
	}, entetes)
	if w.Code != http.StatusOK {
		t.Fatalf("add: code = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "Site ajouté") {
		t.Errorf("confirmation missing: %s", w.Body.String())
	}

	profils, err := multisite.ChargerSites(
		filepath.Join(dir, multisite.NomFichier), filepath.Join(dir, multisite.NomFichierCle))
	if err != nil {
		t.Fatalf("ChargerSites: %v", err)
	}
	if len(profils) != 1 || profils[0].Password != "S3cret!" {
		t.Fatalf("profils = %+v", profils)
	}

	wSuppr := demander(t, s, "POST", "/app/multisite/supprimer", url.Values{"id": {profils[0].ID}}, entetes)
	if !strings.Contains(wSuppr.Body.String(), "Site supprimé") {
		t.Errorf("deletion confirmation missing: %s", wSuppr.Body.String())
	}
}

func TestMultisiteProfilInvalide(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)
	entetes := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}

	w := demander(t, s, "POST", "/app/multisite/ajouter", url.Values{"domain": {"a.local"}}, entetes)
	if !strings.Contains(w.Body.String(), "label") {
		t.Errorf("error message missing: %s", w.Body.String())
	}
}

func TestMultisiteSansSession(t *testing.T) {
	s, _ := nouveauServeur(t)

	w := demander(t, s, "GET", "/app/multisite", nil, nil)
	if w.Code != http.StatusSeeOther {
		t.Errorf("code = %d, expected 303 (redirect to login)", w.Code)
	}
}

// ─── RBAC: delegation of administration (M26) ────────────────────────────

func TestRBACPage(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "GET", "/app/rbac", nil, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	corps := w.Body.String()
	for _, attendu := range []string{"RBAC", "Super-admin", "Helpdesk"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("page without %q", attendu)
		}
	}
}

func TestRBACAjouterEtSupprimer(t *testing.T) {
	s, dir := nouveauServeur(t)
	cookie := ouvrirSession(t, s)
	entetes := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}

	// The operator adds themselves first: adding someone else first would
	// make them read-only (refused, see TestRBACRefusePerteAdmin).
	soi := demander(t, s, "POST", "/app/rbac/ajouter", url.Values{
		"operateur": {"Administrator"}, "role": {"super_admin"}, "actif": {"1"},
	}, entetes)
	if !strings.Contains(soi.Body.String(), "Délégué ajouté") {
		t.Fatalf("adding oneself: %s", soi.Body.String())
	}

	w := demander(t, s, "POST", "/app/rbac/ajouter", url.Values{
		"operateur": {"alice"},
		"role":      {"admin_classe"},
		"site":      {"lycee.local"},
		"ous":       {"OU=3emeA,OU=eleves,DC=lycee,DC=local"},
		"actif":     {"1"},
	}, entetes)
	if w.Code != http.StatusOK {
		t.Fatalf("add: code = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "Délégué ajouté") {
		t.Errorf("confirmation missing: %s", w.Body.String())
	}

	grants, err := rbac.ChargerGrants(filepath.Join(dir, rbac.NomFichier))
	if err != nil {
		t.Fatalf("ChargerGrants: %v", err)
	}
	if len(grants) != 2 || grants[1].Role != rbac.AdminClasse || !grants[1].Actif {
		t.Fatalf("grants = %+v", grants)
	}

	// Removing one's own grant while alice remains would lock the operator out.
	wSoi := demander(t, s, "POST", "/app/rbac/supprimer", url.Values{"id": {grants[0].ID}}, entetes)
	if !strings.Contains(wSoi.Body.String(), "vous perdriez") {
		t.Errorf("deletion of one's own access accepted: %s", wSoi.Body.String())
	}

	wSuppr := demander(t, s, "POST", "/app/rbac/supprimer", url.Values{"id": {grants[1].ID}}, entetes)
	if !strings.Contains(wSuppr.Body.String(), "Délégué supprimé") {
		t.Errorf("deletion confirmation missing: %s", wSuppr.Body.String())
	}
	restants, err := rbac.ChargerGrants(filepath.Join(dir, rbac.NomFichier))
	if err != nil {
		t.Fatal(err)
	}
	if len(restants) != 1 {
		t.Errorf("remaining = %+v", restants)
	}
}

func TestRBACRoleScopeSansPorteeRefuse(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)
	entetes := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}

	w := demander(t, s, "POST", "/app/rbac/ajouter", url.Values{
		"operateur": {"alice"},
		"role":      {"helpdesk"},
		"actif":     {"1"},
	}, entetes)
	if !strings.Contains(w.Body.String(), "at least one scope") {
		t.Errorf("error message missing: %s", w.Body.String())
	}
}

func TestRBACSansSession(t *testing.T) {
	s, _ := nouveauServeur(t)

	w := demander(t, s, "GET", "/app/rbac", nil, nil)
	if w.Code != http.StatusSeeOther {
		t.Errorf("code = %d, expected 303 (redirect to login)", w.Code)
	}
}

// ─── Advanced labels (M24) ───────────────────────────────────────────────

func TestLabelPage(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "GET", "/app/label", nil, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	corps := w.Body.String()
	for _, attendu := range []string{"badge_porteur", "etiquette_classe", "SMTP"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("page without %q", attendu)
		}
	}
}

func TestLabelApercuProduitPDF(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "POST", "/app/label/apercu", url.Values{
		"modele": {"etiquette_classe"},
		"nb":     {"6"},
	}, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/pdf" {
		t.Errorf("content-type = %q", ct)
	}
	if !strings.HasPrefix(w.Body.String(), "%PDF-") {
		t.Error("preview is not a PDF")
	}
}

func TestLabelTrombinoscopeProduitPDF(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "POST", "/app/label/trombinoscope", url.Values{
		"page":     {"A4"},
		"colonnes": {"4"},
		"titre":    {"3emeA"},
		"nb":       {"9"},
	}, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Body.String(), "%PDF-") {
		t.Fatalf("code = %d", w.Code)
	}
}

func TestLabelMailEnregistre(t *testing.T) {
	s, dir := nouveauServeur(t)
	cookie := ouvrirSession(t, s)
	entetes := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}

	w := demander(t, s, "POST", "/app/label/mail", url.Values{
		"host":      {"smtp.lycee.fr"},
		"port":      {"587"},
		"from":      {"edusync@lycee.fr"},
		"from_name": {"EduSync AD"},
		"username":  {"edusync"},
		"password":  {"Secret-SMTP-123"},
	}, entetes)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("code = %d, expected 303", w.Code)
	}
	brut, err := os.ReadFile(filepath.Join(dir, mailer.NomFichier))
	if err != nil {
		t.Fatalf("SMTP file: %v", err)
	}
	if strings.Contains(string(brut), "Secret-SMTP-123") || !strings.Contains(string(brut), "password_token") {
		t.Error("password not encrypted on disk")
	}
}

func TestLabelSupprimerModelePersonnalise(t *testing.T) {
	s, dir := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	store := filepath.Join(dir, label.NomFichier)
	modeles := label.ModelesIntegres()
	perso := modeles[0].Clone()
	perso.ID = "mon_modele"
	perso.Nom = "Mon modèle"
	modeles = append(modeles, perso)
	if _, err := label.SauvegarderModeles(modeles, store); err != nil {
		t.Fatal(err)
	}

	w := demander(t, s, "POST", "/app/label/supprimer", url.Values{"id": {"mon_modele"}},
		map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("code = %d, expected 303", w.Code)
	}
	restants := label.ChargerModeles(store)
	for _, m := range restants {
		if m.ID == "mon_modele" {
			t.Error("custom template not deleted")
		}
	}
}

func TestLabelSansSession(t *testing.T) {
	s, _ := nouveauServeur(t)

	w := demander(t, s, "GET", "/app/label", nil, nil)
	if w.Code != http.StatusSeeOther {
		t.Errorf("code = %d, expected 303 (redirect to login)", w.Code)
	}
}

// ─── Group templates (M23) ───────────────────────────────────────────────

func TestGroupTemplatesPage(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "GET", "/app/group-templates", nil,
		map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	corps := w.Body.String()
	for _, attendu := range []string{"classe_eleve", "Eleves-{classe}", "personnel_admin"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("page without %q", attendu)
		}
	}
}

func TestGroupTemplatesApercuPlan(t *testing.T) {
	s, dir := nouveauServeur(t)
	cookie := ouvrirSession(t, s)
	artefacts := filepath.Join(dir, "gt-artefacts")

	w := demander(t, s, "POST", "/app/group-templates/apercu", url.Values{
		"modele":    {"classe_eleve"},
		"parent_dn": {"ou=Eleves,dc=lycee,dc=local"},
		"valeurs":   {"classe=3emeA"},
		"artifacts": {artefacts},
		"scope":     {"1"},
	}, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d (body: %s)", w.Code, w.Body.String())
	}
	corps := w.Body.String()
	if !strings.Contains(corps, "ou=Eleves-3emeA,ou=Eleves,dc=lycee,dc=local") {
		t.Errorf("target OU missing: %s", corps)
	}
	if !strings.Contains(corps, "mapping-lecteur-h.bat") {
		t.Errorf("artefact missing: %s", corps)
	}
	if n := strings.Count(corps, artefacts); n != 3 {
		t.Errorf("want 3 files listed in the requested directory, got %d: %s", n, corps)
	}
	if _, err := os.Stat(artefacts); !os.IsNotExist(err) {
		t.Error("the preview wrote files")
	}
	if !strings.Contains(corps, "home folder") {
		t.Errorf("the settings to be saved are not listed: %s", corps)
	}
	// The preview writes no scoped config.
	if _, err := os.Stat(filepath.Join(dir, grouptemplates.FichierConfigsProfils)); !os.IsNotExist(err) {
		t.Error("the preview must not write the scoped configs")
	}
}

func TestGroupTemplatesApercuValeursManquantes(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "POST", "/app/group-templates/apercu", url.Values{
		"modele":    {"classe_eleve"},
		"parent_dn": {"ou=Eleves,dc=lycee,dc=local"},
	}, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("code = %d, expected 422", w.Code)
	}
	if !strings.Contains(w.Body.String(), "classe") {
		t.Errorf("error that does not mention the field: %s", w.Body.String())
	}
}

func TestGroupTemplatesDupliquerEtSupprimer(t *testing.T) {
	s, dir := nouveauServeur(t)
	cookie := ouvrirSession(t, s)
	entetes := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}
	chemin := filepath.Join(dir, grouptemplates.NomFichier)

	w := demander(t, s, "POST", "/app/group-templates/dupliquer", url.Values{
		"modele": {"classe_eleve"},
		"nom":    {"Classe 6e"},
	}, entetes)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("code = %d, expected 303", w.Code)
	}
	modeles := grouptemplates.ChargerModeles(chemin)
	if len(modeles) != 5 {
		t.Fatalf("expected 5 templates after the duplication, got %d", len(modeles))
	}

	wSuppr := demander(t, s, "POST", "/app/group-templates/supprimer", url.Values{
		"id": {"classe_eleve-2"},
	}, entetes)
	if wSuppr.Code != http.StatusSeeOther {
		t.Fatalf("code = %d, expected 303", wSuppr.Code)
	}
	if len(grouptemplates.ChargerModeles(chemin)) != 4 {
		t.Error("duplicated template not deleted")
	}
}

func TestGroupTemplatesExportXML(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "GET", "/app/group-templates/export?id=classe_eleve&format=xml", nil,
		map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "xml") {
		t.Errorf("content-type = %q", ct)
	}
	if !strings.Contains(w.Header().Get("Content-Disposition"), "classe_eleve.xml") {
		t.Errorf("content-disposition = %q", w.Header().Get("Content-Disposition"))
	}
	if !strings.HasPrefix(w.Body.String(), "<?xml") {
		t.Error("body is not XML")
	}
}

func TestGroupTemplatesExportJSON(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)

	w := demander(t, s, "GET", "/app/group-templates/export?id=personnel_admin&format=json", nil,
		map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), `"ou_rdn_pattern"`) {
		t.Errorf("JSON without an OU pattern: %s", w.Body.String())
	}
}

func TestGroupTemplatesSansSession(t *testing.T) {
	s, _ := nouveauServeur(t)

	w := demander(t, s, "GET", "/app/group-templates", nil, nil)
	if w.Code != http.StatusSeeOther {
		t.Errorf("code = %d, expected 303 (redirect to login)", w.Code)
	}
}
