package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/estemobs/EduSync-AD/internal/api"
	"github.com/estemobs/EduSync-AD/internal/webhooks"
)

// nouveauAPITest isolates the configuration and data folders.
func nouveauAPITest(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
}

// TestAPIConfigAfficheEtEnregistre covers reading and writing api.json.
func TestAPIConfigAfficheEtEnregistre(t *testing.T) {
	nouveauAPITest(t)

	out, err := execution(t, "api", "config", "--json")
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	var charge struct {
		Config map[string]any `json:"config"`
		File   string         `json:"file"`
		URL    string         `json:"url"`
		Errors []string       `json:"errors"`
	}
	if err := json.Unmarshal([]byte(out), &charge); err != nil {
		t.Fatalf("JSON: %v\n%s", err, out)
	}
	if charge.Config["port"].(float64) != 8788 || charge.Config["actif"].(bool) {
		t.Fatalf("default config = %+v", charge.Config)
	}
	if charge.URL != "http://127.0.0.1:8788" || len(charge.Errors) != 0 {
		t.Errorf("url = %q, errors = %v", charge.URL, charge.Errors)
	}
	if !strings.HasSuffix(charge.File, "api.json") {
		t.Errorf("file = %q", charge.File)
	}
	// Without --save, the file is not written.
	if _, err := execution(t, "api", "config", "--port", "9100"); err != nil {
		t.Fatalf("config --port: %v", err)
	}
	if _, err := os.Stat(charge.File); !os.IsNotExist(err) {
		t.Fatalf("the file must not exist without --save: %v", err)
	}

	if _, err := execution(t, "api", "config", "--port", "9100", "--host", "0.0.0.0",
		"--cors", "https://admin.local, https://portail.local", "--rate-limit", "120",
		"--titre", "API du lycée", "--actif", "--save"); err != nil {
		t.Fatalf("config --save: %v", err)
	}

	out, err = execution(t, "api", "config", "--json")
	if err != nil {
		t.Fatalf("config after writing: %v", err)
	}
	if err := json.Unmarshal([]byte(out), &charge); err != nil {
		t.Fatalf("JSON: %v", err)
	}
	if charge.Config["port"].(float64) != 9100 || !charge.Config["actif"].(bool) ||
		charge.Config["titre"] != "API du lycée" ||
		charge.Config["rate_limit_rpm"].(float64) != 120 {
		t.Fatalf("config read again = %+v", charge.Config)
	}
	origines := charge.Config["cors_origins"].([]any)
	if len(origines) != 2 || origines[1] != "https://portail.local" {
		t.Errorf("origins = %v", origines)
	}
	// The URL stays the loopback one for a 0.0.0.0 host.
	if charge.URL != "http://127.0.0.1:9100" {
		t.Errorf("url = %q", charge.URL)
	}

	// Sortie texte.
	texte, err := execution(t, "api", "config")
	if err != nil {
		t.Fatalf("text config: %v", err)
	}
	for _, attendu := range []string{"api.json", "9100", "120 requests/minute"} {
		if !strings.Contains(texte, attendu) {
			t.Errorf("incomplete output: %q missing\n%s", attendu, texte)
		}
	}

	// --reset starts again from the default values, without writing.
	out, err = execution(t, "api", "config", "--reset", "--json")
	if err != nil {
		t.Fatalf("config --reset: %v", err)
	}
	var apresReset struct {
		Config map[string]any `json:"config"`
	}
	if err := json.Unmarshal([]byte(out), &apresReset); err != nil {
		t.Fatalf("JSON: %v", err)
	}
	if apresReset.Config["port"].(float64) != 8788 {
		t.Errorf("port after reset = %v", apresReset.Config["port"])
	}

	// An invalid configuration is refused when writing.
	if _, err := execution(t, "api", "config", "--port", "99999", "--save"); err == nil {
		t.Error("an invalid configuration must be refused")
	}
}

// TestAPIClesCycleDeVie covers the creation, listing, revocation and
// deletion of the API keys.
func TestAPIClesCycleDeVie(t *testing.T) {
	nouveauAPITest(t)

	// Empty list.
	out, err := execution(t, "api", "keys", "list", "--json")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if !strings.Contains(out, `"total": 0`) {
		t.Errorf("list = %s", out)
	}

	// Creation without a name: refused.
	if _, err := execution(t, "api", "keys", "create", "--json"); err == nil {
		t.Error("an empty name must be refused")
	}

	out, err = execution(t, "api", "keys", "create", "--name", "Supervision",
		"--permissions", "users:read,users:write", "--days", "30", "--json")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	var creation struct {
		Cle  string         `json:"key"`
		Info api.CleAPIInfo `json:"info"`
		File string         `json:"file"`
	}
	if err := json.Unmarshal([]byte(out), &creation); err != nil {
		t.Fatalf("JSON: %v\n%s", err, out)
	}
	if !strings.HasPrefix(creation.Cle, "edusync_") || creation.Info.ID == "" {
		t.Fatalf("creation = %+v", creation)
	}
	if len(creation.Info.Permissions) != 2 || creation.Info.ExpireLe == nil {
		t.Errorf("info = %+v", creation.Info)
	}
	if !strings.HasSuffix(creation.File, "api_keys.json") {
		t.Errorf("file = %q", creation.File)
	}
	// The full key is never written to disk.
	donnees, err := os.ReadFile(creation.File)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if strings.Contains(string(donnees), creation.Cle) {
		t.Fatal("the full key must not be written")
	}

	// The list is read back.
	out, err = execution(t, "api", "keys", "list", "--all", "--json")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if !strings.Contains(out, creation.Info.ID) {
		t.Errorf("the key must appear: %s", out)
	}
	// Sortie texte.
	texte, err := execution(t, "api", "keys", "list")
	if err != nil {
		t.Fatalf("text list: %v", err)
	}
	if !strings.Contains(texte, "Supervision") || !strings.Contains(texte, "active") {
		t.Errorf("output = %s", texte)
	}

	// Permissions disponibles.
	out, err = execution(t, "api", "keys", "permissions", "--json")
	if err != nil {
		t.Fatalf("permissions: %v", err)
	}
	if !strings.Contains(out, "users:password") || !strings.Contains(out, "webhooks:write") {
		t.Errorf("permissions = %s", out)
	}

	// Revocation then deletion.
	out, err = execution(t, "api", "keys", "revoke", "--id", creation.Info.ID, "--json")
	if err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if !strings.Contains(out, `"revoked": true`) {
		t.Errorf("revoke = %s", out)
	}
	if _, err := execution(t, "api", "keys", "revoke", "--id", "inconnu"); err == nil {
		t.Error("revoking an unknown key must fail")
	}
	out, err = execution(t, "api", "keys", "remove", "--id", creation.Info.ID, "--json")
	if err != nil {
		t.Fatalf("remove: %v", err)
	}
	if !strings.Contains(out, `"deleted": true`) {
		t.Errorf("remove = %s", out)
	}
	if _, err := execution(t, "api", "keys", "remove", "--id", creation.Info.ID, "--json"); err == nil {
		t.Error("deleting a missing key must fail")
	}
	if _, err := execution(t, "api", "keys", "revoke"); err == nil {
		t.Error("--id must be required")
	}
}

// TestAPIRoutesEtSpec checks the list of routes and the OpenAPI document.
func TestAPIRoutesEtSpec(t *testing.T) {
	nouveauAPITest(t)

	out, err := execution(t, "api", "routes", "--json")
	if err != nil {
		t.Fatalf("routes: %v", err)
	}
	var routes struct {
		Version string `json:"version"`
		Prefix  string `json:"prefix"`
		Total   int    `json:"total"`
		Routes  []struct {
			Methode  string `json:"method"`
			Motif    string `json:"path"`
			Publique bool   `json:"public"`
		} `json:"routes"`
	}
	if err := json.Unmarshal([]byte(out), &routes); err != nil {
		t.Fatalf("JSON: %v\n%s", err, out)
	}
	if routes.Version != api.VersionAPI || routes.Prefix != api.PrefixeAPI || routes.Total != len(routes.Routes) {
		t.Fatalf("routes = %+v", routes)
	}
	var publiques, avecPrefixe int
	for _, route := range routes.Routes {
		if route.Publique {
			publiques++
		}
		if strings.HasPrefix(route.Motif, api.PrefixeAPI+"/") {
			avecPrefixe++
		}
	}
	if publiques != 2 || avecPrefixe == 0 {
		t.Errorf("public = %d, prefixed = %d", publiques, avecPrefixe)
	}

	// Sortie texte.
	texte, err := execution(t, "api", "routes")
	if err != nil {
		t.Fatalf("text routes: %v", err)
	}
	if !strings.Contains(texte, "POST   /api/v1/users") ||
		!strings.Contains(texte, "/openapi.json [public]") {
		t.Errorf("output = %s", texte)
	}

	// OpenAPI document written to an explicit file.
	chemin := filepath.Join(t.TempDir(), "spec.json")
	out, err = execution(t, "api", "spec", "--out", chemin, "--json")
	if err != nil {
		t.Fatalf("spec: %v", err)
	}
	if !strings.Contains(out, "spec.json") {
		t.Errorf("output = %s", out)
	}
	var document map[string]any
	donnees, err := os.ReadFile(chemin)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if err := json.Unmarshal(donnees, &document); err != nil {
		t.Fatalf("JSON: %v", err)
	}
	if document["openapi"] != "3.0.3" {
		t.Errorf("document = %v", document["openapi"])
	}
	if len(document["paths"].(map[string]any)) == 0 {
		t.Error("the document must describe paths")
	}
	title := document["info"].(map[string]any)["title"]
	if title != api.TitreDocument {
		t.Errorf("title = %v", title)
	}

	// Document on the standard output.
	texte, err = execution(t, "api", "spec", "--stdout")
	if err != nil {
		t.Fatalf("spec --stdout: %v", err)
	}
	if !strings.Contains(texte, `"openapi": "3.0.3"`) {
		t.Errorf("output = %s", texte[:min(len(texte), 200)])
	}

	// Default write (api-spec.json in the current folder).
	dossier := t.TempDir()
	precedent := os.Getenv("PWD")
	t.Cleanup(func() { _ = os.Chdir(precedent) })
	if err := os.Chdir(dossier); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	if _, err := execution(t, "api", "spec", "--json"); err != nil {
		t.Fatalf("default spec: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dossier, api.NomFichierOpenAPI)); err != nil {
		t.Errorf("api-spec.json missing: %v", err)
	}
}

// TestAPIWebhooksCLI covers the subscriptions, the log and the test sending.
func TestAPIWebhooksCLI(t *testing.T) {
	nouveauAPITest(t)

	// Available events.
	out, err := execution(t, "api", "webhooks", "events", "--json")
	if err != nil {
		t.Fatalf("events: %v", err)
	}
	if !strings.Contains(out, "user.created") || !strings.Contains(out, "portal.request_approved") {
		t.Errorf("events = %s", out)
	}

	// Empty list.
	out, err = execution(t, "api", "webhooks", "list", "--json")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if !strings.Contains(out, `"total": 0`) {
		t.Errorf("list = %s", out)
	}

	// Addition: the secret is encrypted in the file.
	serveur := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer serveur.Close()
	if _, err := execution(t, "api", "webhooks", "add", "--name", "Supervision",
		"--url", serveur.URL, "--events", "user.created, user.deleted",
		"--secret", "s3cr3t", "--json"); err != nil {
		t.Fatalf("add: %v", err)
	}
	// Without a name or a URL: refused.
	if _, err := execution(t, "api", "webhooks", "add", "--events", "*"); err == nil {
		t.Error("a webhook without a name or URL must be refused")
	}
	// Without an event: refused (validation of the store).
	if _, err := execution(t, "api", "webhooks", "add", "--name", "Vide", "--url", serveur.URL); err == nil {
		t.Error("a webhook without an event must be refused")
	}

	out, err = execution(t, "api", "webhooks", "list", "--json")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	var liste struct {
		Webhooks []map[string]any `json:"webhooks"`
		Total    int              `json:"total"`
		File     string           `json:"file"`
	}
	if err := json.Unmarshal([]byte(out), &liste); err != nil {
		t.Fatalf("JSON: %v\n%s", err, out)
	}
	if liste.Total != 1 || len(liste.Webhooks) != 1 {
		t.Fatalf("list = %+v", liste)
	}
	identifiant := liste.Webhooks[0]["id"].(string)
	if liste.Webhooks[0]["secret"] == "s3cr3t" {
		t.Error("the secret must be encrypted in storage")
	}
	if !strings.HasSuffix(liste.File, webhooks.NomFichier) {
		t.Errorf("file = %q", liste.File)
	}

	// Envoi de test.
	out, err = execution(t, "api", "webhooks", "test", "--id", identifiant,
		"--event", "user.created", "--json")
	if err != nil {
		t.Fatalf("test: %v", err)
	}
	if !strings.Contains(out, `"status_code": 200`) {
		t.Errorf("test = %s", out)
	}
	if _, err := execution(t, "api", "webhooks", "test", "--id", "inconnu"); err == nil {
		t.Error("an unknown webhook must be reported")
	}

	// Delivery log.
	out, err = execution(t, "api", "webhooks", "deliveries", "--json")
	if err != nil {
		t.Fatalf("deliveries: %v", err)
	}
	if !strings.Contains(out, `"total": 1`) || !strings.Contains(out, identifiant) {
		t.Errorf("deliveries = %s", out)
	}
	texte, err := execution(t, "api", "webhooks", "deliveries")
	if err != nil {
		t.Fatalf("text deliveries: %v", err)
	}
	if !strings.Contains(texte, "user.created") {
		t.Errorf("output = %s", texte)
	}

	// Suppression.
	out, err = execution(t, "api", "webhooks", "remove", "--id", identifiant, "--json")
	if err != nil {
		t.Fatalf("remove: %v", err)
	}
	if !strings.Contains(out, `"deleted": true`) {
		t.Errorf("remove = %s", out)
	}
	if _, err := execution(t, "api", "webhooks", "remove", "--id", identifiant); err == nil {
		t.Error("deleting a missing webhook must fail")
	}
}

// TestAPIServeSansCle checks that the server refuses to start without a key.
func TestAPIServeSansCle(t *testing.T) {
	nouveauAPITest(t)
	_, err := execution(t, "api", "serve", "--json")
	if err == nil {
		t.Fatal("the server must refuse to start without an API key")
	}
	if !strings.Contains(err.Error(), "no API key") {
		t.Errorf("error = %v", err)
	}
}

// TestAPIUsage checks the usage messages.
func TestAPIUsage(t *testing.T) {
	if _, err := execution(t, "api"); err == nil {
		t.Error("a subcommand must be required")
	}
	if _, err := execution(t, "api", "inconnu"); err == nil {
		t.Error("an unknown subcommand must be refused")
	}
	if _, err := execution(t, "api", "keys"); err == nil {
		t.Error("a key action must be required")
	}
	if _, err := execution(t, "api", "keys", "inconnu"); err == nil {
		t.Error("an unknown action must be refused")
	}
	if _, err := execution(t, "api", "webhooks"); err == nil {
		t.Error("a webhook action must be required")
	}
	if _, err := execution(t, "api", "webhooks", "inconnu"); err == nil {
		t.Error("an unknown action must be refused")
	}
	if _, err := execution(t, "api", "keys", "create", "--name", "X", "--permissions", "bidon"); err == nil {
		t.Error("an unknown permission must be refused")
	}
}
