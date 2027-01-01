package ui

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/estemobs/EduSync-AD/internal/audit"
)

func sessionBackup(t *testing.T) (*Server, string, map[string]string) {
	t.Helper()
	s, dir := nouveauServeur(t)
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"domaine": "lycee.local", "langue": "fr"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cookie := ouvrirSession(t, s)
	return s, dir, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}
}

// creerSauvegardeUI creates an archive through the UI and returns its file name.
func creerSauvegardeUI(t *testing.T, s *Server, dir string, entetes map[string]string) string {
	t.Helper()
	w := demander(t, s, "POST", "/app/backup/create", url.Values{"mot_de_passe": {"Sauvegarde#2026"}}, entetes)
	if w.Code != http.StatusOK {
		t.Fatalf("create: code %d, body %s", w.Code, w.Body.String())
	}
	archives, _ := filepath.Glob(filepath.Join(dir, "sauvegardes", "*"))
	if len(archives) != 1 {
		t.Fatalf("archives créées : %v", archives)
	}
	nom := filepath.Base(archives[0])
	if !strings.Contains(w.Body.String(), nom) {
		t.Errorf("le nom de l'archive n'est pas affiché : %s", w.Body.String())
	}
	return nom
}

func TestBackupPage(t *testing.T) {
	s, _, entetes := sessionBackup(t)
	w := demander(t, s, "GET", "/app/backup", nil, entetes)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), Tr("fr", "backup.titre")) {
		t.Error("titre absent")
	}
}

func TestBackupCreateListAndVerify(t *testing.T) {
	s, dir, entetes := sessionBackup(t)
	nom := creerSauvegardeUI(t, s, dir, entetes)

	page := demander(t, s, "GET", "/app/backup", nil, entetes)
	if !strings.Contains(page.Body.String(), nom) {
		t.Error("l'archive n'est pas listée sur la page")
	}

	ok := demander(t, s, "POST", "/app/backup/verify", url.Values{"archive": {nom}, "mot_de_passe": {"Sauvegarde#2026"}}, entetes)
	if !strings.Contains(ok.Body.String(), Tr("fr", "backup.archive_valide")) {
		t.Errorf("vérification : %s", ok.Body.String())
	}
	ko := demander(t, s, "POST", "/app/backup/verify", url.Values{"archive": {nom}, "mot_de_passe": {"faux"}}, entetes)
	if strings.Contains(ko.Body.String(), Tr("fr", "backup.archive_valide")) {
		t.Error("un mauvais mot de passe ne doit pas valider l'archive")
	}

	entrees, err := s.journal.List(audit.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	trouve := false
	for _, e := range entrees {
		if e.ActionType == "sauvegarde" && e.Resultat == "succes" {
			trouve = true
		}
	}
	if !trouve {
		t.Error("la sauvegarde n'est pas journalisée")
	}
}

func TestBackupRejectsPathTraversal(t *testing.T) {
	s, dir, entetes := sessionBackup(t)
	creerSauvegardeUI(t, s, dir, entetes)
	for _, nom := range []string{"../config.json", "/etc/passwd", "sous/dossier.esb", ""} {
		w := demander(t, s, "POST", "/app/backup/verify", url.Values{"archive": {nom}}, entetes)
		if !strings.Contains(w.Body.String(), Tr("fr", "backup.archive_inconnue")) {
			t.Errorf("%q accepté : %s", nom, w.Body.String())
		}
	}
}

func TestBackupRestoreIsAppliedAtNextStart(t *testing.T) {
	s, dir, entetes := sessionBackup(t)
	nom := creerSauvegardeUI(t, s, dir, entetes)
	configPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(configPath, []byte(`{"domaine": "modifie.local", "langue": "fr"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	sans := demander(t, s, "POST", "/app/backup/restore", url.Values{"archive": {nom}, "mot_de_passe": {"Sauvegarde#2026"}}, entetes)
	if !strings.Contains(sans.Body.String(), Tr("fr", "backup.confirmation_requise")) {
		t.Errorf("restauration sans confirmation acceptée : %s", sans.Body.String())
	}

	w := demander(t, s, "POST", "/app/backup/restore", url.Values{
		"archive": {nom}, "mot_de_passe": {"Sauvegarde#2026"}, "confirmer": {"on"},
	}, entetes)
	if !strings.Contains(w.Body.String(), "Restauration prête") {
		t.Fatalf("restauration : %s", w.Body.String())
	}

	// Live files are untouched while the server runs.
	if got, _ := os.ReadFile(configPath); !strings.Contains(string(got), "modifie.local") {
		t.Errorf("config en service modifiée pendant l'exécution : %s", got)
	}
	// A safety backup of the current state was made, with the current key.
	if archives, _ := filepath.Glob(filepath.Join(dir, "sauvegardes", "*.aes")); len(archives) != 2 {
		t.Errorf("sauvegarde de sécurité absente : %v", archives)
	}
	if cles, _ := filepath.Glob(filepath.Join(dir, "*.aes.key")); len(cles) != 1 {
		t.Errorf("clé de la sauvegarde de sécurité absente : %v", cles)
	}
	page := demander(t, s, "GET", "/app/backup", nil, entetes)
	if !strings.Contains(page.Body.String(), "Une restauration est prête") {
		t.Error("bandeau de restauration en attente absent")
	}

	// Next start applies the staged restore before opening the journal.
	_ = s.Close()
	s2, err := New(Options{ConfigPath: configPath, AuditPath: filepath.Join(dir, "journal.db"), Version: "0.0.0-test"})
	if err != nil {
		t.Fatalf("redémarrage : %v", err)
	}
	defer s2.Close()
	if got, _ := os.ReadFile(configPath); !strings.Contains(string(got), "lycee.local") {
		t.Errorf("config non restaurée au démarrage : %s", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "restauration_en_attente")); !os.IsNotExist(err) {
		t.Error("dossier d'attente non supprimé")
	}
	entrees, err := s2.journal.List(audit.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	applique := false
	for _, e := range entrees {
		if e.ActionType == "restauration_appliquee" && e.Resultat == "succes" {
			applique = true
		}
	}
	if !applique {
		t.Error("application de la restauration non journalisée")
	}
}

func TestBackupRefusesPlainVault(t *testing.T) {
	s, dir, entetes := sessionBackup(t)
	w := demander(t, s, "POST", "/app/backup/create", url.Values{}, entetes)
	if !strings.Contains(w.Body.String(), "ne peut pas contenir le coffre") {
		t.Errorf("archive en clair avec coffre acceptée : %s", w.Body.String())
	}
	if archives, _ := filepath.Glob(filepath.Join(dir, "sauvegardes", "*")); len(archives) != 0 {
		t.Errorf("archive créée : %v", archives)
	}
}

func TestBackupSansSession(t *testing.T) {
	s, _ := nouveauServeur(t)
	w := demander(t, s, "GET", "/app/backup", nil, nil)
	if w.Code != http.StatusSeeOther {
		t.Errorf("code = %d, attendu 303", w.Code)
	}
}

// TestVerificationLabel checks that no French level shows in English mode.
func TestVerificationLabel(t *testing.T) {
	for niveau, attendu := range map[string]string{"complète": "full", "enveloppe": "envelope only", "aucune": "none"} {
		if got := verificationLabel("en", niveau); got != attendu {
			t.Errorf("en, %q = %v, expected %q", niveau, got, attendu)
		}
		if got := verificationLabel("fr", niveau); got != niveau {
			t.Errorf("fr, %q = %v", niveau, got)
		}
	}
}
