package portal

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// demander sends a request to the portal server and returns the response.
func demander(t *testing.T, b *bouchonTest, methode, chemin string, corps url.Values) *http.Response {
	t.Helper()
	serveur := NouveauServeur(b.service, "127.0.0.1", 0)

	var requete *http.Request
	if corps != nil {
		requete = httptest.NewRequest(methode, chemin, strings.NewReader(corps.Encode()))
		requete.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		requete = httptest.NewRequest(methode, chemin, nil)
	}
	recorder := httptest.NewRecorder()
	serveur.routeur().ServeHTTP(recorder, requete)
	return recorder.Result()
}

// lireCorps reads the body of a response and closes it.
func lireCorps(t *testing.T, reponse *http.Response) string {
	t.Helper()
	defer reponse.Body.Close()
	brut, err := io.ReadAll(reponse.Body)
	if err != nil {
		t.Fatalf("lecture du corps: %v", err)
	}
	return string(brut)
}

// TestServeurAccueil checks the home page and the security headers.
func TestServeurAccueil(t *testing.T) {
	b := nouveauBouchonTest(t)
	reponse := demander(t, b, http.MethodGet, "/", nil)
	if reponse.StatusCode != http.StatusOK {
		t.Fatalf("statut = %d", reponse.StatusCode)
	}
	if got := reponse.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q", got)
	}
	if got := reponse.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q", got)
	}
	if got := reponse.Header.Get("Server"); got != "EduSyncPortail" {
		t.Errorf("Server = %q", got)
	}
	corps := lireCorps(t, reponse)
	for _, attendu := range []string{
		"Réinitialiser mon mot de passe", "Consulter mon identifiant",
		"Demander la création d'un compte", "Portail auto-service",
	} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("page d'accueil sans %q", attendu)
		}
	}
}

// TestServeurCodeParcours covers the display and the processing of the form
// that requests a code.
func TestServeurCodeParcours(t *testing.T) {
	b := nouveauBouchonTest(t)

	reponse := demander(t, b, http.MethodGet, "/code?portee="+ScopeConsultation, nil)
	corps := lireCorps(t, reponse)
	if reponse.StatusCode != http.StatusOK ||
		!strings.Contains(corps, "Consulter mon identifiant") {
		t.Fatalf("statut = %d, corps = %s", reponse.StatusCode, corps)
	}
	if !strings.Contains(corps, `name="portee" value="consultation"`) {
		t.Fatalf("portée absente : %s", corps)
	}

	reponse = demander(t, b, http.MethodPost, "/code", url.Values{
		"portee":      {ScopeConsultation},
		"identifiant": {"l.martin"},
	})
	corps = lireCorps(t, reponse)
	if reponse.StatusCode != http.StatusOK ||
		!strings.Contains(corps, "Saisir le code reçu") {
		t.Fatalf("statut = %d, corps = %s", reponse.StatusCode, corps)
	}
	ticket := b.dernierCode(t) // the code was actually sent
	if !strings.Contains(corps, "Saisir le code reçu") || ticket == "" {
		t.Fatalf("corps = %s", corps)
	}

	// An unknown scope falls back to the reset.
	reponse = demander(t, b, http.MethodGet, "/code?portee=n-importe-quoi", nil)
	corps = lireCorps(t, reponse)
	if !strings.Contains(corps, "Réinitialiser mon mot de passe") {
		t.Fatalf("portée par défaut : %s", corps)
	}
}

// TestServeurVerificationReinitialisation covers the verification of a code and
// the password reset from the web portal.
func TestServeurVerificationReinitialisation(t *testing.T) {
	b := nouveauBouchonTest(t)
	_, ticket := b.service.DemanderCode("l.martin", ScopeReinitialisation)
	code := b.dernierCode(t)

	// Display of the form.
	reponse := demander(t, b, http.MethodGet,
		"/verifier?ticket="+ticket+"&portee="+ScopeReinitialisation, nil)
	corps := lireCorps(t, reponse)
	if reponse.StatusCode != http.StatusOK ||
		!strings.Contains(corps, `name="mot_de_passe"`) ||
		!strings.Contains(corps, `name="ticket" value="`+ticket+`"`) {
		t.Fatalf("statut = %d, corps = %s", reponse.StatusCode, corps)
	}
	if !strings.Contains(corps, "Politique appliquée") {
		t.Fatalf("indice de politique absent : %s", corps)
	}

	// Without a ticket: explicit error.
	reponse = demander(t, b, http.MethodGet, "/verifier", nil)
	if reponse.StatusCode != http.StatusBadRequest {
		t.Fatalf("statut sans ticket = %d", reponse.StatusCode)
	}
	lireCorps(t, reponse)

	// Different confirmations.
	reponse = demander(t, b, http.MethodPost, "/verifier", url.Values{
		"ticket": {ticket}, "portee": {ScopeReinitialisation}, "code": {code},
		"mot_de_passe": {"Voyage2026!"}, "confirmation": {"Autre2026!"},
	})
	if reponse.StatusCode != http.StatusBadRequest {
		t.Fatalf("statut = %d", reponse.StatusCode)
	}
	if corps := lireCorps(t, reponse); !strings.Contains(corps, "diffèrent") {
		t.Fatalf("corps = %s", corps)
	}

	// Password too weak.
	reponse = demander(t, b, http.MethodPost, "/verifier", url.Values{
		"ticket": {ticket}, "portee": {ScopeReinitialisation}, "code": {code},
		"mot_de_passe": {"court"}, "confirmation": {"court"},
	})
	if corps := lireCorps(t, reponse); !strings.Contains(corps, "at least 8 characters") {
		t.Fatalf("corps = %s", corps)
	}

	// Success.
	reponse = demander(t, b, http.MethodPost, "/verifier", url.Values{
		"ticket": {ticket}, "portee": {ScopeReinitialisation}, "code": {code},
		"mot_de_passe": {"Voyage2026!"}, "confirmation": {"Voyage2026!"},
	})
	if reponse.StatusCode != http.StatusOK {
		t.Fatalf("statut = %d", reponse.StatusCode)
	}
	if corps := lireCorps(t, reponse); !strings.Contains(corps, "Mot de passe modifié") {
		t.Fatalf("corps = %s", corps)
	}
	if b.annuaire.mdpDefinis[utilisateurTest().DN] != "Voyage2026!" {
		t.Fatal("le mot de passe n'a pas été écrit dans l'annuaire")
	}
}

// TestServeurVerificationConsultation checks the display of the identifiers.
func TestServeurVerificationConsultation(t *testing.T) {
	b := nouveauBouchonTest(t)
	_, ticket := b.service.DemanderCode("l.martin", ScopeConsultation)
	code := b.dernierCode(t)

	reponse := demander(t, b, http.MethodPost, "/verifier", url.Values{
		"ticket": {ticket}, "portee": {ScopeConsultation}, "code": {code},
	})
	corps := lireCorps(t, reponse)
	if reponse.StatusCode != http.StatusOK {
		t.Fatalf("statut = %d", reponse.StatusCode)
	}
	for _, attendu := range []string{"Vos identifiants", "l.martin",
		"lea.martin@college.fr", "Léa Martin"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("corps sans %q : %s", attendu, corps)
		}
	}

	// Wrong code: 400 and an error message.
	reponse = demander(t, b, http.MethodPost, "/verifier", url.Values{
		"ticket": {ticket}, "portee": {ScopeConsultation}, "code": {"000000"},
	})
	if reponse.StatusCode != http.StatusBadRequest {
		t.Fatalf("statut = %d", reponse.StatusCode)
	}
	lireCorps(t, reponse)
}

// TestServeurDemande covers the pre-registration form.
func TestServeurDemande(t *testing.T) {
	b := nouveauBouchonTest(t)

	reponse := demander(t, b, http.MethodGet, "/demande", nil)
	corps := lireCorps(t, reponse)
	if reponse.StatusCode != http.StatusOK ||
		!strings.Contains(corps, "Demande de création de compte") {
		t.Fatalf("statut = %d, corps = %s", reponse.StatusCode, corps)
	}

	// Invalid input: form sent back with the error.
	reponse = demander(t, b, http.MethodPost, "/demande", url.Values{
		"profil": {ProfilEleve}, "prenom": {""}, "nom": {"Martin"},
	})
	if reponse.StatusCode != http.StatusBadRequest {
		t.Fatalf("statut = %d", reponse.StatusCode)
	}
	if corps := lireCorps(t, reponse); !strings.Contains(corps, "prénom et le nom") {
		t.Fatalf("corps = %s", corps)
	}

	// Saisie valide.
	reponse = demander(t, b, http.MethodPost, "/demande", url.Values{
		"profil": {ProfilEleve}, "prenom": {"Léa"}, "nom": {"Martin"},
		"mail": {"lea.martin@college.fr"}, "classe": {"6e A"}, "motif": {"arrivée"},
	})
	if reponse.StatusCode != http.StatusOK {
		t.Fatalf("statut = %d", reponse.StatusCode)
	}
	if corps := lireCorps(t, reponse); !strings.Contains(corps, "transmise à l") ||
		!strings.Contains(corps, "administrateur") {
		t.Fatalf("corps = %s", corps)
	}
	demandes, _ := b.store.ListerDemandes(StatutEnAttente)
	if len(demandes) != 1 {
		t.Fatalf("demandes = %+v", demandes)
	}
}

// TestServeurEtat checks the JSON publication of the state of the service.
func TestServeurEtat(t *testing.T) {
	b := nouveauBouchonTest(t)
	if _, err := b.store.CreerDemande(ProfilEleve, "Léa", "Martin", "", "", "",
		b.moment); err != nil {
		t.Fatal(err)
	}

	reponse := demander(t, b, http.MethodGet, "/etat", nil)
	if reponse.StatusCode != http.StatusOK {
		t.Fatalf("statut = %d", reponse.StatusCode)
	}
	if got := reponse.Header.Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q", got)
	}
	var charge map[string]any
	if err := json.Unmarshal([]byte(lireCorps(t, reponse)), &charge); err != nil {
		t.Fatalf("JSON invalide : %v", err)
	}
	if charge["service"] != "portail" || charge["titre"] != "Portail auto-service" ||
		charge["code_minutes"].(float64) != 10 ||
		charge["tentatives_max"].(float64) != 5 ||
		charge["demandes_en_attente"].(float64) != 1 ||
		charge["base_url"] != "http://127.0.0.1:8787" {
		t.Fatalf("charge = %+v", charge)
	}
}

// TestServeurLimites checks the rejection of oversized bodies and of unsupported
// formats, as well as the 404 page.
func TestServeurLimites(t *testing.T) {
	b := nouveauBouchonTest(t)

	reponse := demander(t, b, http.MethodGet, "/inexistant", nil)
	if reponse.StatusCode != http.StatusNotFound {
		t.Fatalf("statut = %d", reponse.StatusCode)
	}
	lireCorps(t, reponse)

	gros := url.Values{"identifiant": {strings.Repeat("x", CorpsMax+10)}}
	reponse = demander(t, b, http.MethodPost, "/code", gros)
	if reponse.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("statut = %d", reponse.StatusCode)
	}
	lireCorps(t, reponse)

	serveur := NouveauServeur(b.service, "127.0.0.1", 0)
	requete := httptest.NewRequest(http.MethodPost, "/code",
		strings.NewReader("identifiant=x"))
	requete.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	serveur.routeur().ServeHTTP(recorder, requete)
	if recorder.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("statut = %d", recorder.Code)
	}
}

// TestServeurEchappementHTML checks that no value (portal title,
// directory identifier) is written raw in the page.
func TestServeurEchappementHTML(t *testing.T) {
	b := nouveauBouchonTest(t)
	b.service.Config.Titre = `Edu<script>alert(1)</script>`
	b.annuaire.utilisateurs["x.y"] = &Utilisateur{
		DN:   "CN=X,DC=X",
		SAM:  `x"><script>alert(2)</script>`,
		CN:   `<b>X</b>`,
		Mail: "x@college.fr",
	}

	reponse := demander(t, b, http.MethodGet, "/", nil)
	corps := lireCorps(t, reponse)
	if strings.Contains(corps, "<script>") || strings.Contains(corps, "<b>X</b>") {
		t.Fatalf("valeur non échappée : %s", corps)
	}
	if !strings.Contains(corps, "&lt;script&gt;") {
		t.Fatalf("échappement attendu absent : %s", corps)
	}

	_, ticket := b.service.DemanderCode("x.y", ScopeConsultation)
	code := b.dernierCode(t)
	reponse = demander(t, b, http.MethodPost, "/verifier", url.Values{
		"ticket": {ticket}, "portee": {ScopeConsultation}, "code": {code},
	})
	corps = lireCorps(t, reponse)
	if strings.Contains(corps, "<script>") {
		t.Fatalf("identifiant non échappé : %s", corps)
	}
}

// TestServeurCycleDeVie checks the start (ephemeral port) and the stop.
func TestServeurCycleDeVie(t *testing.T) {
	b := nouveauBouchonTest(t)
	serveur := NouveauServeur(b.service, "127.0.0.1", 0)

	if serveur.EnEcoute() {
		t.Fatal("le serveur ne doit pas être en écoute au départ")
	}
	adresse, err := serveur.Demarrer()
	if err != nil {
		t.Fatalf("Demarrer: %v", err)
	}
	if !serveur.EnEcoute() {
		t.Fatal("le serveur devrait être en écoute")
	}
	if !strings.HasPrefix(adresse, "http://127.0.0.1:") ||
		strings.HasSuffix(adresse, ":0") {
		t.Fatalf("adresse = %q", adresse)
	}

	// The server really answers.
	reponse, err := http.Get(adresse + "/etat")
	if err != nil {
		t.Fatalf("appel HTTP: %v", err)
	}
	if reponse.StatusCode != http.StatusOK {
		t.Fatalf("statut = %d", reponse.StatusCode)
	}
	_ = reponse.Body.Close()

	// A second call is idempotent.
	if seconde, err := serveur.Demarrer(); err != nil || seconde != adresse {
		t.Fatalf("second démarrage = %q (%v)", seconde, err)
	}

	serveur.Arreter()
	serveur.Arreter() // idempotent
	if serveur.EnEcoute() {
		t.Fatal("le serveur devrait être arrêté")
	}
}
