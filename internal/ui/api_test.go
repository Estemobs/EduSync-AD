package ui

import (
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/estemobs/EduSync-AD/internal/api"
	"github.com/estemobs/EduSync-AD/internal/webhooks"
)

// preparerAPI opens a UI server and a local session, then creates
// an API key in the test folder. The AD pool is not installed: the
// API server must start all the same (AD routes answer 503).
func preparerAPI(t *testing.T) (*Server, string, map[string]string, string) {
	t.Helper()
	s, dir := nouveauServeur(t)
	cookie := ouvrirSessionLocale(t, s)

	magasin, err := api.OuvrirMagasinCles(filepath.Join(dir, api.NomFichierCles))
	if err != nil {
		t.Fatalf("opening the key store: %v", err)
	}
	cle, _, err := magasin.Creer("Supervision", []string{"*"}, 0, time.Now().UTC())
	if err != nil {
		t.Fatalf("creating the key: %v", err)
	}
	return s, dir, entetesSession(cookie), cle
}

// TestAPIPageEtConfig checks the rendering of the page and the saving of the
// settings, including the rejection of invalid values.
func TestAPIPageEtConfig(t *testing.T) {
	s, dir, entetes, _ := preparerAPI(t)

	w := demander(t, s, "GET", "/app/api", nil, entetes)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	body := w.Body.String()
	for _, attendu := range []string{
		"API REST et webhooks", "Clés d&#39;accès", "Webhooks", "Supervision",
		"api_keys.json", "webhooks.json", "webhook_deliveries.db",
		"users:password", "arrêté", "Comment ça marche",
		"/api/v1/users", "/openapi.json",
	} {
		if !strings.Contains(body, attendu) {
			t.Errorf("page without %q", attendu)
		}
	}
	// The full key never appears in the page: only the prefix.
	if !strings.Contains(body, "edusync_") {
		t.Error("the key prefix should appear")
	}

	// The settings saved by the form are read back from the disk.
	w = demander(t, s, "POST", "/app/api/config", url.Values{
		"hote":           {"127.0.0.1"},
		"port":           {"18788"},
		"cors_origins":   {"https://admin.local, https://portail.local"},
		"rate_limit_rpm": {"120"},
		"titre":          {"API du lycée"},
		"actif":          {"1"},
	}, entetes)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("code = %d, expected 303 (body: %.300s)", w.Code, w.Body.String())
	}
	cfg := api.ChargerConfig(filepath.Join(dir, api.NomFichier))
	if cfg.Port != 18788 || cfg.LimiteRPM != 120 || cfg.Titre != "API du lycée" ||
		!cfg.Actif || len(cfg.CORSOrigines) != 2 {
		t.Fatalf("saved settings = %+v", cfg)
	}

	// An invalid setting is refused and does not overwrite the file.
	w = demander(t, s, "POST", "/app/api/config", url.Values{
		"hote": {"127.0.0.1"}, "port": {"0"}, "cors_origins": {"*"},
		"rate_limit_rpm": {"60"}, "titre": {"API"},
	}, entetes)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("code = %d, expected 422", w.Code)
	}
	if body := w.Body.String(); !strings.Contains(body, "Invalid port") {
		t.Fatalf("error message missing: %.300s", body)
	}
	if relu := api.ChargerConfig(filepath.Join(dir, api.NomFichier)); relu.Port != 18788 {
		t.Fatalf("the file must not be overwritten: port = %d", relu.Port)
	}

	// Without a session, the page is protected.
	if w := demander(t, s, "GET", "/app/api", nil, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("code = %d, expected 303 to /login", w.Code)
	}
}

// TestAPIClesInterface checks the creation, revocation and deletion
// of a key from the interface.
func TestAPIClesInterface(t *testing.T) {
	s, dir, entetes, _ := preparerAPI(t)

	// Without a permission: refused, nothing is created.
	w := demander(t, s, "POST", "/app/api/cles/creer", url.Values{
		"nom": {"Script"}, "jours": {"30"},
	}, entetes)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("code = %d (body: %.200s)", w.Code, w.Body.String())
	}
	if body := w.Body.String(); !strings.Contains(body, "au moins une permission") {
		t.Fatalf("body = %.300s", body)
	}

	// Without a name: refused by the store.
	w = demander(t, s, "POST", "/app/api/cles/creer", url.Values{
		"nom": {"  "}, "permissions": {"audit:read"},
	}, entetes)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("code = %d (body: %.200s)", w.Code, w.Body.String())
	}

	// Successful creation: the full key is displayed once.
	w = demander(t, s, "POST", "/app/api/cles/creer", url.Values{
		"nom": {"Script de sauvegarde"}, "jours": {"30"},
		"permissions": {"audit:read", "users:read"},
	}, entetes)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d (body: %.300s)", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, "Clé créée") || !strings.Contains(body, "edusync_") {
		t.Fatalf("body = %.300s", body)
	}
	// Extract the displayed key to check that it is unique on disk.
	debut := strings.Index(body, "edusync_")
	if debut < 0 {
		t.Fatal("key missing from the fragment")
	}
	cle := body[debut:]
	if fin := strings.IndexAny(cle, "<\n \""); fin >= 0 {
		cle = cle[:fin]
	}

	magasin, err := api.OuvrirMagasinCles(filepath.Join(dir, api.NomFichierCles))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	info := magasin.Valider(cle, time.Now().UTC())
	if info == nil || info.Nom != "Script de sauvegarde" || len(info.Permissions) != 2 {
		t.Fatalf("created key = %+v", info)
	}
	donnees, err := os.ReadFile(filepath.Join(dir, api.NomFichierCles))
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if strings.Contains(string(donnees), cle) {
		t.Fatal("the full key must never be written to disk")
	}

	// Revocation then deletion.
	w = demander(t, s, "POST", "/app/api/cles/revoquer", url.Values{"id": {info.ID}}, entetes)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "révoquée") {
		t.Fatalf("revocation = %d (body: %.200s)", w.Code, w.Body.String())
	}
	w = demander(t, s, "POST", "/app/api/cles/supprimer", url.Values{"id": {info.ID}}, entetes)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "supprimée") {
		t.Fatalf("deletion = %d (body: %.200s)", w.Code, w.Body.String())
	}
	// A second deletion returns a displayable error.
	w = demander(t, s, "POST", "/app/api/cles/supprimer", url.Values{"id": {info.ID}}, entetes)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("code = %d", w.Code)
	}
	if body := w.Body.String(); !strings.Contains(body, "Clé inconnue") {
		t.Fatalf("body = %.200s", body)
	}
	// So does an unknown revocation.
	if w := demander(t, s, "POST", "/app/api/cles/revoquer",
		url.Values{"id": {"inconnue"}}, entetes); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("code = %d", w.Code)
	}
}

// TestAPIWebhooksInterface checks adding, testing and deleting a
// webhook from the interface.
func TestAPIWebhooksInterface(t *testing.T) {
	s, dir, entetes, _ := preparerAPI(t)

	receveur := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer receveur.Close()

	// Missing name or URL.
	w := demander(t, s, "POST", "/app/api/webhooks/ajouter",
		url.Values{"events": {"*"}}, entetes)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("code = %d", w.Code)
	}
	if body := w.Body.String(); !strings.Contains(body, "obligatoires") {
		t.Fatalf("body = %.200s", body)
	}
	// Without an event: the validation of the store refuses.
	w = demander(t, s, "POST", "/app/api/webhooks/ajouter",
		url.Values{"nom": {"Vide"}, "url": {receveur.URL}}, entetes)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("code = %d (body: %.200s)", w.Code, w.Body.String())
	}

	// Complete addition, with an encrypted secret.
	w = demander(t, s, "POST", "/app/api/webhooks/ajouter", url.Values{
		"nom":          {"Supervision"},
		"url":          {receveur.URL},
		"events":       {"user.created, user.deleted"},
		"secret":       {"s3cr3t"},
		"retry_policy": {"fixed"},
	}, entetes)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d (body: %.300s)", w.Code, w.Body.String())
	}
	if body := w.Body.String(); !strings.Contains(body, "Webhook") {
		t.Fatalf("body = %.300s", body)
	}

	store, err := webhooks.OuvrirStore(filepath.Join(dir, webhooks.NomFichier),
		filepath.Join(dir, webhooks.NomFichierLivraisons))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = store.Fermer() }()
	liste := store.Lister(false)
	if len(liste) != 1 || len(liste[0].Evenements) != 2 || liste[0].PolitiqueRetrai != "fixed" {
		t.Fatalf("webhooks = %+v", liste)
	}
	if liste[0].Secret == "s3cr3t" || liste[0].Secret == "" {
		t.Fatalf("secret not encrypted = %q", liste[0].Secret)
	}
	identifiant := liste[0].ID

	// The page displays the subscription.
	w = demander(t, s, "GET", "/app/api", nil, entetes)
	if body := w.Body.String(); !strings.Contains(body, identifiant) ||
		!strings.Contains(body, "user.created") {
		t.Fatalf("page = %.300s", body)
	}

	// Test sending: a delivery is logged.
	w = demander(t, s, "POST", "/app/api/webhooks/tester", url.Values{
		"id": {identifiant}, "event": {"system.startup"},
	}, entetes)
	if w.Code != http.StatusOK {
		t.Fatalf("test = %d (body: %.300s)", w.Code, w.Body.String())
	}
	if body := w.Body.String(); !strings.Contains(body, "success") {
		t.Fatalf("body = %.300s", body)
	}
	livraisons, err := store.Livraisons(identifiant, 10)
	if err != nil || len(livraisons) != 1 {
		t.Fatalf("livraisons = %+v (%v)", livraisons, err)
	}

	// Webhook inconnu.
	if w := demander(t, s, "POST", "/app/api/webhooks/tester",
		url.Values{"id": {"inconnu"}}, entetes); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("code = %d", w.Code)
	}

	// Suppression.
	w = demander(t, s, "POST", "/app/api/webhooks/supprimer",
		url.Values{"id": {identifiant}}, entetes)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "supprimé") {
		t.Fatalf("deletion = %d (body: %.200s)", w.Code, w.Body.String())
	}
	if w := demander(t, s, "POST", "/app/api/webhooks/supprimer",
		url.Values{"id": {identifiant}}, entetes); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("second deletion = %d", w.Code)
	}
}

// TestAPIDemarrageSansCle checks that no server can start without a key.
func TestAPIDemarrageSansCle(t *testing.T) {
	s, dir, entetes, _ := preparerAPI(t)
	if err := os.Remove(filepath.Join(dir, api.NomFichierCles)); err != nil {
		t.Fatalf("deleting the keys: %v", err)
	}

	w := demander(t, s, "POST", "/app/api/demarrer", url.Values{}, entetes)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("code = %d (body: %.300s)", w.Code, w.Body.String())
	}
	if body := w.Body.String(); !strings.Contains(body, "au moins une clé") {
		t.Fatalf("body = %.300s", body)
	}
	if enEcoute, _ := s.etatAPI(); enEcoute {
		t.Fatal("no server must listen after a failure")
	}
}

// TestAPICycleDeVieServeur checks the real start and stop of the server.
func TestAPICycleDeVieServeur(t *testing.T) {
	s, _, entetes, cle := preparerAPI(t)
	port := portLibre(t)

	w := demander(t, s, "POST", "/app/api/config", url.Values{
		"hote": {"127.0.0.1"}, "port": {strconv.Itoa(port)},
		"cors_origins": {"*"}, "rate_limit_rpm": {"60"}, "titre": {"API de test"},
	}, entetes)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("settings: code = %d (body: %.300s)", w.Code, w.Body.String())
	}

	w = demander(t, s, "POST", "/app/api/demarrer", url.Values{}, entetes)
	if w.Code != http.StatusOK {
		t.Fatalf("start: code = %d (body: %.300s)", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, "API démarrée") {
		t.Fatalf("body = %.300s", body)
	}
	// Without an AD connection, the warning goes with the start.
	if !strings.Contains(body, "Aucune connexion AD") {
		t.Errorf("AD warning missing: %.300s", body)
	}
	enEcoute, adresse := s.etatAPI()
	if !enEcoute || !strings.HasSuffix(adresse, ":"+strconv.Itoa(port)) {
		t.Fatalf("state = %v %q", enEcoute, adresse)
	}

	// The server really answers: health with the key, refusal without a key.
	requete, err := http.NewRequest(http.MethodGet, adresse+"/api/v1/health", nil)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	requete.Header.Set("X-API-Key", cle)
	reponse, err := (&http.Client{Timeout: 5 * time.Second}).Do(requete)
	if err != nil {
		t.Fatalf("calling the API: %v", err)
	}
	corps := make([]byte, 1024)
	n, _ := reponse.Body.Read(corps)
	_ = reponse.Body.Close()
	if reponse.StatusCode != http.StatusOK || !strings.Contains(string(corps[:n]), `"status"`) {
		t.Fatalf("response = %d %.200s", reponse.StatusCode, corps[:n])
	}
	anonyme, err := http.Get(adresse + "/api/v1/health")
	if err != nil {
		t.Fatalf("appel anonyme: %v", err)
	}
	_ = anonyme.Body.Close()
	if anonyme.StatusCode != http.StatusUnauthorized {
		t.Errorf("status without a key = %d", anonyme.StatusCode)
	}
	// Publishing (AD routes) answers 503 as long as no AD connection is
	// available: the server stays stable.
	requete, _ = http.NewRequest(http.MethodGet, adresse+"/api/v1/users", nil)
	requete.Header.Set("X-API-Key", cle)
	reponse, err = (&http.Client{Timeout: 5 * time.Second}).Do(requete)
	if err != nil {
		t.Fatalf("appel /users: %v", err)
	}
	_ = reponse.Body.Close()
	if reponse.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("/users status without AD = %d", reponse.StatusCode)
	}

	// The page reflects that the server is listening.
	w = demander(t, s, "GET", "/app/api", nil, entetes)
	if body := w.Body.String(); !strings.Contains(body, "en écoute") ||
		!strings.Contains(body, adresse) {
		t.Fatalf("the page must show that the server listens: %.300s", body)
	}

	// A second start does not create a second server.
	w = demander(t, s, "POST", "/app/api/demarrer", url.Values{}, entetes)
	if body := w.Body.String(); !strings.Contains(body, "déjà en écoute") {
		t.Fatalf("second start: %.300s", body)
	}

	w = demander(t, s, "POST", "/app/api/arreter", url.Values{}, entetes)
	if body := w.Body.String(); !strings.Contains(body, "API arrêtée") {
		t.Fatalf("stop: %.300s", body)
	}
	if enEcoute, _ := s.etatAPI(); enEcoute {
		t.Fatal("the API must be stopped")
	}
	// The port is released: the resources were properly closed.
	if ecoute, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port)); err != nil {
		t.Fatalf("the port should be released: %v", err)
	} else {
		_ = ecoute.Close()
	}
}

// TestAPIEtatFragment checks the state fragment.
func TestAPIEtatFragment(t *testing.T) {
	s, _, entetes, _ := preparerAPI(t)

	w := demander(t, s, "GET", "/app/api/etat", nil, entetes)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if body := w.Body.String(); !strings.Contains(body, `id="api-etat"`) ||
		!strings.Contains(body, "arrêté") {
		t.Fatalf("fragment = %.200s", body)
	}
}

// TestAPIArretSansServeur checks that stopping a server that does not exist has
// no effect.
func TestAPIArretSansServeur(t *testing.T) {
	s, _, entetes, _ := preparerAPI(t)
	w := demander(t, s, "POST", "/app/api/arreter", url.Values{}, entetes)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "API arrêtée") {
		t.Fatalf("code = %d (body: %.200s)", w.Code, w.Body.String())
	}
}
