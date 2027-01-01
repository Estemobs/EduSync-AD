package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/estemobs/EduSync-AD/internal/models"
)

// TestDefaultAppConfigMatchPython checks that the default values are
// exactly those of the Python dataclass AppConfig().
func TestDefaultAppConfigMatchPython(t *testing.T) {
	cfg := DefaultAppConfig()

	checks := []struct {
		nom  string
		got  any
		want any
	}{
		{"identifiant_format_eleve", cfg.IdentifiantFormatEleve, "prenom.nom"},
		{"identifiant_format_personnel", cfg.IdentifiantFormatPersonnel, "p.nom"},
		{"regle_doublons", string(cfg.RegleDoublons), "suffixe_numerique"},
		{"domaine_mail", cfg.DomaineMail, ""},
		{"format_mail", cfg.FormatMail, "{P}.{N}"},
		{"regle_prenom_compose", string(cfg.ReglePrenomCompose), "premier_prenom"},
		{"groupes_classe_auto", cfg.GroupesClasseAuto, true},
		{"ou_parente_classes", cfg.OUParenteClasses, ""},
		{"ou_archive", cfg.OUArchive, ""},
		{"delai_suppression_jours", cfg.DelaiSuppressionJours, 30},
		{"theme", cfg.Theme, "clair"},
		{"langue", cfg.Langue, "en"},
		{"startup_guide_completed", cfg.StartupGuideCompleted, false},
		{"ldaps_verifier_certificat", cfg.LDAPSVerifierCertificat, true},
		{"ldaps_chemin_certificat_ca", cfg.LDAPSCheminCertificatCA, ""},
	}
	for _, c := range checks {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s = %#v, expected %#v", c.nom, c.got, c.want)
		}
	}

	if cfg.PolitiqueMDPEleve != (models.PasswordPolicy{
		Longueur: 8, Majuscules: true, Chiffres: true, CaracteresSpeciaux: false,
	}) {
		t.Errorf("politique_mdp_eleve = %+v, expected length 8 / no uppercase", cfg.PolitiqueMDPEleve)
	}
	if cfg.PolitiqueMDPPersonnel != (models.PasswordPolicy{
		Longueur: 12, Majuscules: true, Chiffres: true, CaracteresSpeciaux: true,
	}) {
		t.Errorf("politique_mdp_personnel = %+v, expected length 12 / uppercase / special characters", cfg.PolitiqueMDPPersonnel)
	}
}

// TestLoadFixturePython guarantees that a config.json written by the Python
// version loads as is in Go (lossless migration criteria).
func TestLoadFixturePython(t *testing.T) {
	cfg, err := Load(filepath.Join("testdata", "config_python.json"))
	if err != nil {
		t.Fatalf("loading the Python fixture: %v", err)
	}

	if cfg.IdentifiantFormatEleve != "p.nom.annee" {
		t.Errorf("identifiant_format_eleve = %q", cfg.IdentifiantFormatEleve)
	}
	if cfg.RegleDoublons != models.DoublonLettresPrenom {
		t.Errorf("regle_doublons = %q, expected lettres_prenom", cfg.RegleDoublons)
	}
	if cfg.ReglePrenomCompose != models.PrenomConcatenation {
		t.Errorf("regle_prenom_compose = %q, expected concatenation", cfg.ReglePrenomCompose)
	}
	if cfg.DomaineMail != "lycee-example.fr" {
		t.Errorf("domaine_mail = %q", cfg.DomaineMail)
	}
	if cfg.GroupesClasseAuto {
		t.Error("groupes_classe_auto should be false")
	}
	if cfg.OUParenteClasses != "OU=Eleves,DC=lycee,DC=local" {
		t.Errorf("ou_parente_classes = %q", cfg.OUParenteClasses)
	}
	if cfg.OUArchive != "OU=Archive,DC=lycee,DC=local" {
		t.Errorf("ou_archive = %q", cfg.OUArchive)
	}
	if cfg.DelaiSuppressionJours != 45 {
		t.Errorf("delai_suppression_jours = %d, expected 45", cfg.DelaiSuppressionJours)
	}
	if cfg.Theme != "sombre" || cfg.Langue != "en" {
		t.Errorf("theme/langue = %q/%q, expected sombre/en", cfg.Theme, cfg.Langue)
	}
	if cfg.StartupGuideCompleted != true {
		t.Error("startup_guide_completed should be true")
	}
	if cfg.LDAPSVerifierCertificat {
		t.Error("ldaps_verifier_certificat should be false in the fixture")
	}
	if cfg.LDAPSCheminCertificatCA != "/etc/ssl/certs/adcs-root.pem" {
		t.Errorf("ldaps_chemin_certificat_ca = %q", cfg.LDAPSCheminCertificatCA)
	}
	// "pattern_fixe" is null on the Python side: Go must read it as empty.
	if cfg.PolitiqueMDPEleve.PatternFixe != "" {
		t.Errorf("pattern_fixe = %q, expected empty (Python null)", cfg.PolitiqueMDPEleve.PatternFixe)
	}
}

// TestSaveLoadRoundTrip checks that the configuration written by Go can be
// read back (by Go, then by Python: same key structure).
func TestSaveLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")

	want := DefaultAppConfig()
	want.IdentifiantFormatEleve = "prenom.nom.annee"
	want.DomaineMail = "école-example.fr" // unescaped UTF-8 accents
	want.RegleDoublons = models.DoublonAnneeSuffixe
	want.PolitiqueMDPEleve.PatternFixe = "Edu$ync2026"
	want.Theme = "sombre"

	if err := Save(want, path); err != nil {
		t.Fatalf("save: %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if strings.Contains(string(raw), `\u00e9`) {
		t.Error("the accents are escaped: expected raw UTF-8 (ensure_ascii=False)")
	}
	if !strings.Contains(string(raw), "école-example.fr") {
		t.Error("the accented value is missing from the written file")
	}

	got, err := Load(path)
	if err != nil {
		t.Fatalf("rechargement: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("different round trip:\n  written : %+v\n  read    : %+v", want, got)
	}
}

func TestLoadFichierAbsent(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "absent.json"))
	if err != nil {
		t.Fatalf("a missing file must not return an error: %v", err)
	}
	if cfg != DefaultAppConfig() {
		t.Error("a missing file must return the default configuration")
	}
}

func TestLoadJSONInvalide(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte("{ pas du json"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err == nil {
		t.Fatal("invalid JSON must return an error")
	}
	if cfg != DefaultAppConfig() {
		t.Error("invalid JSON must return the full default configuration")
	}
}

func TestLoadChampsInconnusIgnores(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	content := `{"theme":"sombre","champ_inconnu_futur":42,"autre":{"a":1}}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("the unknown fields must be ignored: %v", err)
	}
	if cfg.Theme != "sombre" {
		t.Errorf("theme = %q", cfg.Theme)
	}
}

func TestSaveEcritureAtomique(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := Save(DefaultAppConfig(), path); err != nil {
		t.Fatal(err)
	}
	// No temporary file must survive a successful save.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Errorf("temporary file left behind: %s", e.Name())
		}
	}
}

// TestDossiersPlatformdirs checks that the system paths reproduce
// those of "platformdirs" used by the Python version.
func TestDossiersPlatformdirs(t *testing.T) {
	// Redirects XDG to a temporary folder: the test must never touch
	// the profile of the user who runs the tests.
	racine := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(racine, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(racine, "data"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(racine, "cache"))

	for _, c := range []struct {
		nom   string
		appel func() (string, error)
	}{
		{"config", ConfigDir},
		{"data", DataDir},
		{"cache", CacheDir},
	} {
		dir, err := c.appel()
		if err != nil {
			t.Fatalf("%s: %v", c.nom, err)
		}
		if filepath.Base(dir) != AppName {
			t.Errorf("%s = %q, expected a folder named %q", c.nom, dir, AppName)
		}
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			t.Errorf("%s: the folder %q must exist (%v)", c.nom, dir, err)
		}
	}
}

// TestLoadIgnoreLeMauvaisTypeDeChamp: a value of an unexpected type must
// not corrupt the whole configuration.
func TestLoadIgnoreLeMauvaisTypeDeChamp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"delai_suppression_jours":"trente"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err == nil {
		t.Fatal("a value with an invalid type must return an error")
	}
	if cfg.DelaiSuppressionJours != 30 {
		t.Errorf("delai_suppression_jours = %d, expected the default value 30", cfg.DelaiSuppressionJours)
	}
}

// TestJSONProduitParGoEstCompatiblePython: checks that all the keys
// expected by the Python dataclass are present.
func TestJSONProduitParGoEstCompatiblePython(t *testing.T) {
	raw, err := marshal(DefaultAppConfig())
	if err != nil {
		t.Fatal(err)
	}

	var data map[string]json.RawMessage
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}

	attendues := []string{
		"identifiant_format_eleve", "identifiant_format_personnel", "regle_doublons",
		"politique_mdp_eleve", "politique_mdp_personnel", "domaine_mail", "format_mail",
		"regle_prenom_compose", "groupes_classe_auto", "ou_parente_classes", "ou_archive",
		"delai_suppression_jours", "theme", "langue", "startup_guide_completed",
		"ldaps_verifier_certificat", "ldaps_chemin_certificat_ca",
	}
	for _, clee := range attendues {
		if _, ok := data[clee]; !ok {
			t.Errorf("key missing from the JSON output: %s", clee)
		}
	}
	if len(data) != len(attendues) {
		t.Errorf("%d keys written, %d expected", len(data), len(attendues))
	}
}

func TestLoadEmptyIdentifierSettingsFallBackToDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"identifiant_format_eleve":"","identifiant_format_personnel":"","regle_doublons":""}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	def := DefaultAppConfig()
	if cfg.IdentifiantFormatEleve != def.IdentifiantFormatEleve ||
		cfg.IdentifiantFormatPersonnel != def.IdentifiantFormatPersonnel ||
		cfg.RegleDoublons != def.RegleDoublons {
		t.Errorf("empty values not replaced by defaults: %+v", cfg)
	}
}

func TestGeneratePasswordAlwaysHasLowercase(t *testing.T) {
	cfg := DefaultAppConfig()
	pol := cfg.PolitiqueMDPEleve
	for i := 0; i < 500; i++ {
		pwd, err := cfg.GeneratePassword(pol)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.ContainsAny(pwd, "abcdefghijklmnopqrstuvwxyz") {
			t.Fatalf("no lowercase in %q", pwd)
		}
	}
}
