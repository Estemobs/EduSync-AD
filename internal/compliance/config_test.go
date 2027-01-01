package compliance

import (
	"os"
	"path/filepath"
	"testing"
)

// TestConfigDefaut checks the default values and their validity.
func TestConfigDefaut(t *testing.T) {
	cfg := ConfigDefaut()
	if cfg.MFAActif {
		t.Error("MFA must not be enabled by default (it would lock an existing installation)")
	}
	if cfg.MFAMethode != MethodeTOTP {
		t.Errorf("method = %q", cfg.MFAMethode)
	}
	if !cfg.SessionUnique {
		t.Error("a single session must be required by default")
	}
	if cfg.ConservationJours != ConservationDefautJours {
		t.Errorf("conservation = %d", cfg.ConservationJours)
	}
	if cfg.MFACodesSecours == nil {
		t.Error("the list of backup codes must be non-nil (serialised as [])")
	}
	if erreurs := cfg.Valider(); len(erreurs) != 0 {
		t.Fatalf("invalid default configuration: %v", erreurs)
	}
}

func TestConfigValider(t *testing.T) {
	cfg := ConfigDefaut()
	cfg.MFAMethode = "sms"
	if erreurs := cfg.Valider(); len(erreurs) == 0 {
		t.Error("an unknown method must be refused")
	}

	cfg = ConfigDefaut()
	cfg.DureeSessionMinutes = 1
	if erreurs := cfg.Valider(); len(erreurs) == 0 {
		t.Error("a session duration that is too short must be refused")
	}
	cfg = ConfigDefaut()
	cfg.DureeSessionMinutes = 24*60 + 1
	if erreurs := cfg.Valider(); len(erreurs) == 0 {
		t.Error("a session duration that is too long must be refused")
	}

	cfg = ConfigDefaut()
	cfg.ConservationJours = 10
	if erreurs := cfg.Valider(); len(erreurs) == 0 {
		t.Error("a retention that is too short must be refused")
	}

	// TOTP MFA on without a secret: inconsistent.
	cfg = ConfigDefaut()
	cfg.MFAActif = true
	if erreurs := cfg.Valider(); len(erreurs) == 0 {
		t.Error("TOTP MFA without a secret must be reported")
	}
	// MFA with a hardware key: no secret to require.
	cfg.MFAMethode = MethodeCleLog
	if erreurs := cfg.Valider(); len(erreurs) != 0 {
		t.Errorf("valid cle_log configuration: %v", erreurs)
	}
}

func TestCheminsDefaut(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)

	cheminConfig, err := CheminConfigDefaut()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(cheminConfig) != NomFichier {
		t.Errorf("configuration path = %q", cheminConfig)
	}
	cheminCle, err := CheminCleDefaut()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(cheminCle) != NomFichierCle {
		t.Errorf("key path = %q", cheminCle)
	}
}

func TestChargerConfigTolerant(t *testing.T) {
	dir := t.TempDir()

	// Missing file: default values.
	absent := filepath.Join(dir, "absent.json")
	if cfg := ChargerConfig(absent); !memeConfig(cfg, ConfigDefaut()) {
		t.Errorf("missing configuration = %+v", cfg)
	}

	// Partial file: the missing fields keep their default.
	partiel := filepath.Join(dir, "partiel.json")
	if err := os.WriteFile(partiel, []byte(`{"mfa_actif": true, "mfa_methode": "totp"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := ChargerConfig(partiel)
	if !cfg.MFAActif || cfg.MFAMethode != MethodeTOTP {
		t.Errorf("values read = %+v", cfg)
	}
	if !cfg.SessionUnique || cfg.DureeSessionMinutes != 480 || cfg.ConservationJours != ConservationDefautJours {
		t.Errorf("defaults lost = %+v", cfg)
	}
	if cfg.MFACodesSecours == nil {
		t.Error("backup codes not initialised")
	}

	// Unreadable file: back to the defaults.
	corrompu := filepath.Join(dir, "corrompu.json")
	if err := os.WriteFile(corrompu, []byte("{pas du json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if cfg := ChargerConfig(corrompu); !memeConfig(cfg, ConfigDefaut()) {
		t.Errorf("configuration corrompue = %+v", cfg)
	}

	// Empty path: default configuration file (missing here).
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if cfg := ChargerConfig(""); !memeConfig(cfg, ConfigDefaut()) {
		t.Errorf("default configuration = %+v", cfg)
	}
}

func TestSauvegarderConfig(t *testing.T) {
	chemin := filepath.Join(t.TempDir(), "sous", NomFichier)
	cfg := ConfigDefaut()
	cfg.MFAActif = true
	cfg.MFAMethode = MethodeCleLog
	cfg.ConservationJours = 730
	cfg.MFACodesSecours = []string{"empreinte"}

	obtenu, err := SauvegarderConfig(cfg, chemin)
	if err != nil {
		t.Fatal(err)
	}
	if obtenu != chemin {
		t.Errorf("path = %q", obtenu)
	}
	info, err := os.Stat(chemin)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("permissions = %v, expected 0600", info.Mode().Perm())
	}

	if relu := ChargerConfig(chemin); !memeConfig(relu, cfg) {
		t.Errorf("round trip: %+v ≠ %+v", relu, cfg)
	}

	// Invalid configuration: refused before writing.
	invalide := ConfigDefaut()
	invalide.MFAMethode = "inconnue"
	if _, err := SauvegarderConfig(invalide, filepath.Join(t.TempDir(), NomFichier)); err == nil {
		t.Error("an invalid configuration must be refused")
	}

	// Empty path: written in the configuration folder.
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cheminDefaut, err := SauvegarderConfig(ConfigDefaut(), "")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(cheminDefaut) != NomFichier {
		t.Errorf("default path = %q", cheminDefaut)
	}
}

// memeConfig compares two configurations field by field (the structure holds
// a slice and thus cannot be compared with `==`).
func memeConfig(a, b Config) bool {
	if a.MFAActif != b.MFAActif || a.MFAMethode != b.MFAMethode || a.MFASecret != b.MFASecret ||
		a.SessionUnique != b.SessionUnique || a.DureeSessionMinutes != b.DureeSessionMinutes ||
		a.ConservationJours != b.ConservationJours {
		return false
	}
	if len(a.MFACodesSecours) != len(b.MFACodesSecours) {
		return false
	}
	for index := range a.MFACodesSecours {
		if a.MFACodesSecours[index] != b.MFACodesSecours[index] {
			return false
		}
	}
	return true
}
