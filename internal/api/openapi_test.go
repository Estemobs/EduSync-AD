package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRouteurResoudre checks the compilation of the patterns and the parameters.
func TestRouteurResoudre(t *testing.T) {
	routeur := NouveauRouteur()
	appele := ""
	routeur.Ajouter("get", "/users/{sam}/groupes/{cn}", func(requete *Requete) (int, any) {
		appele = requete.Params["sam"] + "/" + requete.Params["cn"]
		return ReponseOK(nil)
	})
	routeur.AjouterPublique("GET", "/openapi.json", func(*Requete) (int, any) {
		return ReponseOK(nil)
	})

	route, parametres := routeur.Resoudre("GET", "/users/l.martin/groupes/Eleves")
	if route == nil {
		t.Fatal("the route must be found")
	}
	if route.Publique {
		t.Error("the route must not be public")
	}
	if parametres["sam"] != "l.martin" || parametres["cn"] != "Eleves" {
		t.Fatalf("parameters = %v", parametres)
	}
	if _, charge := route.Handler(&Requete{Params: parametres}); charge == nil {
		t.Error("the handler must answer")
	}
	if appele != "l.martin/Eleves" {
		t.Errorf("appel = %q", appele)
	}

	// The case of the method is normalized.
	if route, _ := routeur.Resoudre("get", "/users/x/groupes/y"); route == nil {
		t.Error("the method must be case-insensitive")
	}
	// An empty segment does not match a parameter.
	if route, _ := routeur.Resoudre("GET", "/users//groupes/Eleves"); route != nil {
		t.Error("an empty parameter must not match")
	}
	if route, _ := routeur.Resoudre("GET", "/inconnu"); route != nil {
		t.Error("an unknown route must return nil")
	}
	// Publique.
	if route, _ := routeur.Resoudre("GET", "/openapi.json"); route == nil || !route.Publique {
		t.Error("the OpenAPI route must be public")
	}
	// Existe: the path is known, even with another method.
	if !routeur.Existe("/users/x/groupes/y") {
		t.Error("the path must exist")
	}
	if routeur.Existe("/jamais") {
		t.Error("an unknown path must not exist")
	}
	if len(routeur.Routes()) != 2 {
		t.Errorf("routes = %d", len(routeur.Routes()))
	}
}

// TestDocumentOpenAPI checks the structure of the document and its coverage.
func TestDocumentOpenAPI(t *testing.T) {
	b := nouveauBanc(t)
	document := DocumentOpenAPI("4.0.0", b.serveur.Routeur)

	if document["openapi"] != "3.0.3" {
		t.Errorf("openapi = %v", document["openapi"])
	}
	info := document["info"].(map[string]any)
	if info["title"] != TitreDocument || info["version"] != "4.0.0" {
		t.Errorf("info = %v", info)
	}
	serveurs := document["servers"].([]map[string]any)
	if len(serveurs) != 1 || serveurs[0]["url"] != PrefixeAPI {
		t.Errorf("servers = %v", serveurs)
	}

	chemins := document["paths"].(map[string]any)
	// The paths are described without the `/api/v1` prefix and without duplicates.
	for chemin := range chemins {
		if strings.HasPrefix(chemin, PrefixeAPI) {
			t.Errorf("prefixed path: %q", chemin)
		}
		if !strings.HasPrefix(chemin, "/") {
			t.Errorf("invalid path: %q", chemin)
		}
	}
	// The documentation does not document itself.
	if _, present := chemins["/openapi.json"]; present {
		t.Error("the OpenAPI route must not be in the document")
	}

	// Quelques routes attendues.
	for _, attendu := range []string{"/users", "/users/{sam}", "/users/{sam}/password",
		"/groups", "/groups/{cn}", "/ous", "/ous/{dn}", "/portal/requests",
		"/portal/requests/{demande_id}/approve", "/portal/requests/{demande_id}/refuse",
		"/webhooks", "/webhooks/{webhook_id}", "/webhooks/{webhook_id}/test",
		"/webhooks/events", "/audit", "/health", "/info"} {
		if _, present := chemins[attendu]; !present {
			t.Errorf("path %q missing from the document", attendu)
		}
	}

	// `/webhooks/events` must not be mistaken for a parameter.
	operations := chemins["/users/{sam}"].(map[string]any)
	detail, ok := operations["get"].(map[string]any)
	if !ok {
		t.Fatalf("GET operation missing: %v", operations)
	}
	if detail["operationId"] != "get_users_sam" {
		t.Errorf("operationId = %v", detail["operationId"])
	}
	if detail["summary"] != "User details" {
		t.Errorf("summary = %v", detail["summary"])
	}
	parametres, ok := detail["parameters"].([]map[string]any)
	if !ok || len(parametres) != 1 || parametres[0]["name"] != "sam" ||
		parametres[0]["in"] != "path" || parametres[0]["required"] != true {
		t.Errorf("parameters = %v", detail["parameters"])
	}
	if operations["post"] != nil {
		t.Errorf("POST must not exist on /users/{sam}: %v", operations["post"])
	}

	// A write operation declares a body and a 422 response.
	creation := chemins["/users"].(map[string]any)["post"].(map[string]any)
	if creation["requestBody"] == nil {
		t.Error("the request body must be described")
	}
	if creation["responses"].(map[string]any)["422"] == nil {
		t.Error("the 422 response must be described")
	}
	if creation["tags"].([]string)[0] != "users" {
		t.Errorf("tags = %v", creation["tags"])
	}

	// The schemas and the security schemes are present.
	composants := document["components"].(map[string]any)
	if composants["securitySchemes"].(map[string]any)["ApiKeyHeader"] == nil {
		t.Error("the ApiKeyHeader security scheme is missing")
	}
	if composants["schemas"].(map[string]any)["Utilisateur"] == nil {
		t.Error("the Utilisateur schema is missing")
	}
}

// TestOpenAPIRoute checks that the route serves a valid document.
func TestOpenAPIRoute(t *testing.T) {
	b := nouveauBanc(t)
	enregistreur := b.appeler(t, "GET", "/api/v1/openapi.json", "")
	if enregistreur.Code != 200 {
		t.Fatalf("status = %d (%s)", enregistreur.Code, enregistreur.Body.String())
	}
	document := donnees(t, enregistreur)
	if document["openapi"] != "3.0.3" {
		t.Errorf("document = %v", document["openapi"])
	}
	// Without a key too (public documentation).
	anonyme := httptestGet(t, b, "/openapi.json")
	if anonyme.Code != 200 {
		t.Errorf("status without a key = %d", anonyme.Code)
	}
}

// TestEcrireDocumentOpenAPI checks that the document is written to disk.
func TestEcrireDocumentOpenAPI(t *testing.T) {
	b := nouveauBanc(t)
	chemin := filepath.Join(t.TempDir(), NomFichierOpenAPI)
	obtenu, err := EcrireDocumentOpenAPI(chemin, "4.0.0", b.serveur.Routeur)
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	if obtenu != chemin {
		t.Errorf("path = %q", obtenu)
	}
	donnees, err := os.ReadFile(chemin)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var document map[string]any
	if err := json.Unmarshal(donnees, &document); err != nil {
		t.Fatalf("JSON: %v", err)
	}
	if document["openapi"] != "3.0.3" {
		t.Errorf("document = %v", document["openapi"])
	}
	infos, err := os.Stat(chemin)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if infos.Mode().Perm() != 0o600 {
		t.Errorf("permissions = %v", infos.Mode().Perm())
	}
}

// TestDocumentOpenAPISansRouteur checks the tolerance to a missing router.
func TestDocumentOpenAPISansRouteur(t *testing.T) {
	document := DocumentOpenAPI("", nil)
	if document["openapi"] != "3.0.3" {
		t.Fatalf("document = %v", document)
	}
	if len(document["paths"].(map[string]any)) != 0 {
		t.Errorf("paths = %v", document["paths"])
	}
	if document["info"].(map[string]any)["version"] != VersionAPI {
		t.Errorf("info = %v", document["info"])
	}
}
