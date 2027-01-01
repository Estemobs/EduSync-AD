package ui

import (
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/estemobs/EduSync-AD/internal/ad"
	"github.com/estemobs/EduSync-AD/internal/assistant"
	"github.com/estemobs/EduSync-AD/internal/audit"
	"github.com/estemobs/EduSync-AD/internal/models"
)

// preparerAssistant opens a UI server and a local session.
// `avecPool` installs an AD pool without validation (unreachable controller) to
// exercise the routes that need the directory.
func preparerAssistant(t *testing.T, avecPool bool) (*Server, string, map[string]string) {
	t.Helper()
	s, dir := nouveauServeur(t)
	cookie := ouvrirSessionLocale(t, s)

	if avecPool {
		pool, err := ad.NewPoolNoValidate(ad.Config{
			Domain: "EDUSYNC.LOCAL", Controller: "127.0.0.1", Port: 1,
			AuthMethod: ad.AuthSimple, BindDN: "Administrator",
			BindPassword: "TestPass123", TLSSkipVerify: true,
			Timeout: 500 * time.Millisecond, MaxConns: 2,
		})
		if err != nil {
			t.Fatalf("pool without validation: %v", err)
		}
		s.mu.Lock()
		s.adPools[cookie.Value] = pool
		s.mu.Unlock()
	}
	return s, dir, entetesSession(cookie)
}

// TestAssistantPage checks the rendering of the page: formats offered and
// AD warning when no pool is available.
func TestAssistantPage(t *testing.T) {
	s, _, entetes := preparerAssistant(t, false)

	w := demander(t, s, "GET", "/app/assistant", nil, entetes)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d (body: %.200s)", w.Code, w.Body.String())
	}
	corps := w.Body.String()
	for _, attendu := range []string{"Assistant IA", "prenom.nom", "prenomNom", "Aucune connexion AD"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("page without %q", attendu)
		}
	}
}

// TestAssistantPageAvecAD checks that the warning disappears as soon as a pool
// is available for the session.
func TestAssistantPageAvecAD(t *testing.T) {
	s, _, entetes := preparerAssistant(t, true)

	w := demander(t, s, "GET", "/app/assistant", nil, entetes)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if strings.Contains(w.Body.String(), "Aucune connexion AD") {
		t.Error("the AD warning should not be shown with a pool")
	}
}

// TestAssistantIdentifiant checks the identifier generation and the duplicate
// resolution from the form.
func TestAssistantIdentifiant(t *testing.T) {
	s, _, entetes := preparerAssistant(t, false)

	w := demander(t, s, "POST", "/app/assistant/identifiant", url.Values{
		"prenom": {"Thomas"}, "nom": {"Martin"},
	}, entetes)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "thomas.martin") {
		t.Errorf("body = %.300s", w.Body.String())
	}
	if strings.Contains(w.Body.String(), "Doublon résolu") {
		t.Error("no duplicate should have been resolved")
	}

	w = demander(t, s, "POST", "/app/assistant/identifiant", url.Values{
		"prenom": {"Thomas"}, "nom": {"Martin"},
		"format": {"prenomNom"}, "existants": {"thomas.martin"},
	}, entetes)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "thomasMartin") {
		t.Errorf("requested format ignored: %.300s", w.Body.String())
	}
}

// TestAssistantIdentifiantDoublon checks the display of the duplicate message.
func TestAssistantIdentifiantDoublon(t *testing.T) {
	s, _, entetes := preparerAssistant(t, false)

	w := demander(t, s, "POST", "/app/assistant/identifiant", url.Values{
		"prenom": {"Thomas"}, "nom": {"Martin"},
		"existants": {"thomas.martin, AUTRE"},
	}, entetes)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "thomas.martin2") {
		t.Errorf("duplicate not resolved: %.300s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "Doublon résolu") {
		t.Errorf("duplicate message missing: %.300s", w.Body.String())
	}
}

// TestAssistantIdentifiantRequis refuses an incomplete input.
func TestAssistantIdentifiantRequis(t *testing.T) {
	s, _, entetes := preparerAssistant(t, false)

	w := demander(t, s, "POST", "/app/assistant/identifiant", url.Values{
		"nom": {"Martin"},
	}, entetes)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "Le prénom et le nom sont obligatoires") {
		t.Errorf("body = %.300s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "text-rose-700") {
		t.Error("the error must be shown visually")
	}
}

// TestAssistantSecurite checks the security analysis from the page.
func TestAssistantSecurite(t *testing.T) {
	s, _, entetes := preparerAssistant(t, false)

	w := demander(t, s, "POST", "/app/assistant/securite", url.Values{
		"role": {"super_admin"},
	}, entetes)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	corps := w.Body.String()
	if !strings.Contains(corps, "Score de sécurité") {
		t.Errorf("score missing: %.300s", corps)
	}
	if !strings.Contains(corps, "super administrator") {
		t.Errorf("RBAC recommendation missing: %.300s", corps)
	}
}

// TestAssistantJournal checks the analysis of the log injected into the server.
func TestAssistantJournal(t *testing.T) {
	s, dir, entetes := preparerAssistant(t, false)

	// An entry that is out of hours and failed, to trigger recommendations.
	journal, err := audit.Open(filepath.Join(dir, "journal.db"))
	if err != nil {
		t.Fatalf("opening the log: %v", err)
	}
	if err := journal.Record(models.ActionLogEntry{
		Timestamp: "2026-10-17T23:00:00+00:00", ActionType: "delete_user",
		Resultat: "echec", Utilisateur: "aide",
	}); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := journal.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	w := demander(t, s, "POST", "/app/assistant/journal", nil, entetes)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	corps := w.Body.String()
	if !strings.Contains(corps, "Entrées") {
		t.Errorf("summary missing: %.300s", corps)
	}
	if !strings.Contains(corps, "Hors horaires") {
		t.Errorf("counter of actions outside working hours missing: %.300s", corps)
	}
}

// TestAssistantAnomaliesSansAD checks the error message when the directory
// is not reachable.
func TestAssistantAnomaliesSansAD(t *testing.T) {
	s, _, entetes := preparerAssistant(t, true)

	w := demander(t, s, "POST", "/app/assistant/anomalies", nil, entetes)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "Annuaire indisponible") {
		t.Errorf("body = %.300s", w.Body.String())
	}
}

// TestAssistantRendus checks the HTML fragments produced from forged
// data: this is where the display branches are covered, without
// depending on a real directory.
func TestAssistantRendus(t *testing.T) {
	anomalies := []assistant.Anomalie{{
		Type: assistant.AnomalieIdentifiantsDoubles, Gravite: assistant.GraviteCritique,
		Message: "L'identifiant « lea.martin » est utilisé par 2 comptes.",
		Objets:  []string{"CN=Léa Martin,OU=6e_A,DC=x", "CN=Léo Martin,OU=6e_A,DC=x"},
	}}
	html := assistantListeAnomalies("fr", anomalies)
	if !strings.Contains(html, "critique") || !strings.Contains(html, "&#39;") {
		t.Errorf("anomalies = %s", html)
	}
	if got := assistantListeAnomalies("fr", nil); !strings.Contains(got, "Aucune anomalie") {
		t.Errorf("empty list = %s", got)
	}

	suggestions := []assistant.Suggestion{{
		Type: assistant.SuggestionGroupesVides, Action: "supprimer",
		Gravite: assistant.GraviteAvertissement, Message: "1 groupe(s) sans membre.",
		Objets: []string{"CN=Vide,DC=x"},
	}}
	if got := assistantListeSuggestions("fr", suggestions); !strings.Contains(got, "supprimer") {
		t.Errorf("suggestions = %s", got)
	}
	if got := assistantListeSuggestions("fr", nil); !strings.Contains(got, "Aucun nettoyage") {
		t.Errorf("empty suggestions = %s", got)
	}

	rapportSecurite := assistant.RapportSecurite{
		Score: 89,
		Recommandations: []assistant.Recommandation{{
			Type: "rbac", Niveau: assistant.GraviteAvertissement,
			Message: "Une délégation ne définit aucune portée.",
		}},
	}
	if got := assistantRapportSecurite("fr", rapportSecurite); !strings.Contains(got, "89/100") {
		t.Errorf("security = %s", got)
	}
	if got := assistantRapportSecurite("fr", assistant.RapportSecurite{Score: 100}); !strings.Contains(got, "Aucune recommandation") {
		t.Errorf("security without an alert = %s", got)
	}

	rapportJournal := assistant.RapportJournal{
		Total: 3, Simulations: 1, Echecs: 1, HorsHoraires: 1,
		ParType: []assistant.Compteur{{Cle: "create_user", Nombre: 2}},
		Recommandations: []assistant.Recommandation{{
			Type: "journal", Niveau: assistant.GraviteInfo, Message: "1 action hors horaires.",
		}},
	}
	if got := assistantRapportJournal("fr", rapportJournal); !strings.Contains(got, "create_user") {
		t.Errorf("log = %s", got)
	}

	// The severity labels are translated in both languages.
	if got := libelleGravite("en", assistant.GraviteCritique); got != "critical" {
		t.Errorf("en label = %q", got)
	}
	if got := libelleGravite("fr", "inconnu"); got != "info" {
		t.Errorf("default label = %q", got)
	}

	// The formats offered cover the presets and the camelCase variants.
	if formats := formatsAssistant(); len(formats) < 20 {
		t.Errorf("formatsAssistant = %d entries", len(formats))
	}
}
