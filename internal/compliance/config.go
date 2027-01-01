// Package compliance implements module M30, "Compliance & security":
// GDPR report and right to erasure, two-factor authentication of the
// administrator (MFA/TOTP), single session policy, granularity of the
// password policies (Active Directory PSOs) and signature of the exports.
//
// The Python version (`core/compliance/`) is a draft: broken imports
// (`PortalUser`, `Path` not imported, accented parameter) and functions that
// return hard-coded values. Go provides a real implementation here while
// keeping the same output names (`mfa_status`, `details`,
// `recommandations`, `inventaire`, `droit_oubli`) where it is useful.
package compliance

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/estemobs/EduSync-AD/internal/config"
)

const (
	// NomFichier is the configuration file of the module.
	NomFichier = "conformite.json"
	// NomFichierCle is the shared local AES key (secret.key).
	NomFichierCle = "secret.key"
)

// Accepted two-factor authentication methods.
const (
	// MethodeTOTP is a one-time code derived from the time (RFC 6238).
	MethodeTOTP = "totp"
	// MethodeCleLog is a hardware login key (WebAuthn/security key):
	// the application only checks that the method is declared, the
	// ceremony is handled by the administrator's computer.
	MethodeCleLog = "cle_log"
)

// Config gathers the compliance and administrator security settings.
//
// The `conformite.json` file has **no** Python equivalent (the Python
// module reads an `mfa_config` attribute that is never filled): it is specific
// to Go and thus modifies no shared file.
type Config struct {
	// MFAActif tells that two-factor authentication is required for
	// administration.
	MFAActif bool `json:"mfa_actif"`
	// MFAMethode is the two-factor authentication method (`totp` or
	// `cle_log`).
	MFAMethode string `json:"mfa_methode"`
	// MFASecret is the TOTP secret, encrypted with AES-256-GCM (base64).
	MFASecret string `json:"mfa_secret"`
	// MFACodesSecours holds the SHA-256 digests of the recovery codes.
	// The codes in clear text are shown only once, when they are created.
	MFACodesSecours []string `json:"codes_secours"`
	// SessionUnique forbids several simultaneous sessions per operator.
	SessionUnique bool `json:"session_unique"`
	// MFARequisPourAdmin requires MFA for administrator access.
	MFARequisPourAdmin bool `json:"mfa_requis_admin"`
	// SignatureExports enables the signature of the data exports.
	SignatureExports bool `json:"signature_exports"`
	// DureeSessionMinutes bounds the duration of an administrator session.
	DureeSessionMinutes int `json:"duree_session_minutes"`
	// ConservationJours is the retention period of the personal data
	// (used by the GDPR report).
	ConservationJours int `json:"conservation_jours"`
}

// Sauvegarder writes the configuration to the given file.
func (cfg Config) Sauvegarder(chemin string) (string, error) {
	return SauvegarderConfig(cfg, chemin)
}

// ConfigDefaut returns the default configuration: MFA off (so as not to
// lock an existing installation), single session required.
func ConfigDefaut() Config {
	return Config{
		MFAActif:            false,
		MFAMethode:          MethodeTOTP,
		MFASecret:           "",
		MFACodesSecours:     []string{},
		SessionUnique:       true,
		MFARequisPourAdmin:  true,
		SignatureExports:    true,
		DureeSessionMinutes: 480,
		ConservationJours:   365,
	}
}

// Valider checks the consistency of the settings and returns the error messages.
func (c Config) Valider() []string {
	erreurs := []string{}
	if c.MFAMethode != MethodeTOTP && c.MFAMethode != MethodeCleLog {
		erreurs = append(erreurs, fmt.Sprintf("méthode MFA inconnue : %q", c.MFAMethode))
	}
	if c.DureeSessionMinutes < 5 || c.DureeSessionMinutes > 24*60 {
		erreurs = append(erreurs, "la durée de session doit être comprise entre 5 et 1440 minutes")
	}
	if c.ConservationJours < 30 {
		erreurs = append(erreurs, "la durée de conservation doit être d'au moins 30 jours")
	}
	if c.MFAActif && c.MFAMethode == MethodeTOTP && c.MFASecret == "" {
		erreurs = append(erreurs, "MFA TOTP activé sans secret : générez un secret avant d'activer")
	}
	return erreurs
}

// CheminConfigDefaut returns `conformite.json` in the user's configuration
// folder.
func CheminConfigDefaut() (string, error) {
	dir, err := config.ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, NomFichier), nil
}

// CheminCleDefaut returns the path of the local AES key (secret.key).
func CheminCleDefaut() (string, error) {
	dir, err := config.ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, NomFichierCle), nil
}

// ChargerConfig reads `conformite.json`. A missing or unreadable file is
// never blocking: the missing values take their default (same tolerance
// as the other modules).
func ChargerConfig(chemin string) Config {
	cfg := ConfigDefaut()
	if chemin == "" {
		defaut, err := CheminConfigDefaut()
		if err != nil {
			return cfg
		}
		chemin = defaut
	}
	donnees, err := os.ReadFile(chemin)
	if err != nil {
		return cfg
	}
	// The missing fields keep the default value: the file is therefore decoded
	// on top of the default configuration.
	if err := json.Unmarshal(donnees, &cfg); err != nil {
		return ConfigDefaut()
	}
	if cfg.MFACodesSecours == nil {
		cfg.MFACodesSecours = []string{}
	}
	return cfg
}

// SauvegarderConfig writes `conformite.json` with restrictive permissions
// (0600) and returns the path used.
func SauvegarderConfig(cfg Config, chemin string) (string, error) {
	if erreurs := cfg.Valider(); len(erreurs) > 0 {
		return "", fmt.Errorf("compliance: configuration invalide : %s", strings.Join(erreurs, "; "))
	}
	if chemin == "" {
		defaut, err := CheminConfigDefaut()
		if err != nil {
			return "", err
		}
		chemin = defaut
	}
	if err := os.MkdirAll(filepath.Dir(chemin), 0o700); err != nil {
		return "", fmt.Errorf("compliance: création du dossier de configuration: %w", err)
	}
	if cfg.MFACodesSecours == nil {
		cfg.MFACodesSecours = []string{}
	}
	donnees, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", fmt.Errorf("compliance: sérialisation: %w", err)
	}
	if err := os.WriteFile(chemin, donnees, 0o600); err != nil {
		return "", fmt.Errorf("compliance: écriture de %s: %w", chemin, err)
	}
	return chemin, nil
}
