// Package config handles the local multi-profile configuration of EduSync-AD.
//
// The paths are those of "platformdirs", used by the Python version
// (APP_NAME = "EduSyncAD"):
//
//	Linux   : ~/.config/EduSyncAD, ~/.local/share/EduSyncAD, ~/.cache/EduSyncAD
//	macOS   : ~/Library/Application Support/EduSyncAD, ~/Library/Caches/EduSyncAD
//	Windows : %APPDATA%\EduSyncAD, %LOCALAPPDATA%\EduSyncAD
//
// A config.json file written by Python loads as is in Go and the other way
// round, see ROADMAP_GO_MIGRATION.md §8 (lossless migration).
package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/estemobs/EduSync-AD/internal/models"
)

// AppName is the name of the application in the system folders.
const AppName = "EduSyncAD"

// AppConfig holds the global settings. The JSON tags match exactly the
// keys produced by AppConfig.to_dict() in Python.
type AppConfig struct {
	// Naming of the identifiers
	IdentifiantFormatEleve     string `json:"identifiant_format_eleve"`
	IdentifiantFormatPersonnel string `json:"identifiant_format_personnel"`

	// Duplicate resolution rule
	RegleDoublons models.DoublonRule `json:"regle_doublons"`

	// Password policies (separate for students / staff)
	PolitiqueMDPEleve     models.PasswordPolicy `json:"politique_mdp_eleve"`
	PolitiqueMDPPersonnel models.PasswordPolicy `json:"politique_mdp_personnel"`

	// Mail addresses: empty domaine_mail = connected AD domain
	DomaineMail string `json:"domaine_mail"`
	FormatMail  string `json:"format_mail"`

	// Compound first names
	ReglePrenomCompose models.PrenomComposeRule `json:"regle_prenom_compose"`

	// Groupes de classe automatiques
	GroupesClasseAuto bool `json:"groupes_classe_auto"`
	// Parent OU of the class OUs; empty = domain root.
	OUParenteClasses string `json:"ou_parente_classes"`

	// Handling of departures
	OUArchive             string `json:"ou_archive"`
	DelaiSuppressionJours int    `json:"delai_suppression_jours"`

	// Apparence
	Theme  string `json:"theme"`  // "clair" | "sombre"
	Langue string `json:"langue"` // "fr" | "en"

	// Getting started guide
	StartupGuideCompleted bool `json:"startup_guide_completed"`

	// Security of the LDAPS connection: an internal AD almost always uses a
	// certificate issued by its own authority (AD CS), missing from the trust
	// store of the computer. Giving the root certificate here avoids turning
	// the verification off.
	LDAPSVerifierCertificat bool   `json:"ldaps_verifier_certificat"`
	LDAPSCheminCertificatCA string `json:"ldaps_chemin_certificat_ca"`
}

// DefaultAppConfig returns the default values (identical to the Python
// version: AppConfig() without arguments).
func DefaultAppConfig() AppConfig {
	return AppConfig{
		IdentifiantFormatEleve:     "prenom.nom",
		IdentifiantFormatPersonnel: "p.nom",
		RegleDoublons:              models.DoublonSuffixeNumerique,
		// Student passwords must pass the default AD complexity rule (three
		// character classes), otherwise every account creation is refused.
		PolitiqueMDPEleve: models.PasswordPolicy{
			Longueur: 8, Majuscules: true, Chiffres: true, CaracteresSpeciaux: false,
		},
		PolitiqueMDPPersonnel: models.PasswordPolicy{
			Longueur: 12, Majuscules: true, Chiffres: true, CaracteresSpeciaux: true,
		},
		DomaineMail:             "",
		FormatMail:              "{P}.{N}",
		ReglePrenomCompose:      models.PrenomPremierPrenom,
		GroupesClasseAuto:       true,
		OUParenteClasses:        "",
		OUArchive:               "",
		DelaiSuppressionJours:   30,
		Theme:                   "clair",
		Langue:                  "fr",
		StartupGuideCompleted:   false,
		LDAPSVerifierCertificat: true,
		LDAPSCheminCertificatCA: "",
	}
}

// ConfigDir returns (and creates) the configuration folder.
func ConfigDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("config: dossier de configuration utilisateur: %w", err)
	}
	return ensureDir(filepath.Join(base, AppName))
}

// DataDir returns (and creates) the data folder (SQLite log…).
func DataDir() (string, error) {
	var base string

	switch runtime.GOOS {
	case "linux":
		// platformdirs: XDG_DATA_HOME then ~/.local/share
		if v := os.Getenv("XDG_DATA_HOME"); v != "" {
			base = v
		} else {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", fmt.Errorf("config: dossier utilisateur: %w", err)
			}
			base = filepath.Join(home, ".local", "share")
		}
	default:
		// macOS / Windows: the data lives in the config folder.
		var err error
		base, err = os.UserConfigDir()
		if err != nil {
			return "", fmt.Errorf("config: dossier de configuration utilisateur: %w", err)
		}
	}
	return ensureDir(filepath.Join(base, AppName))
}

// CacheDir returns (and creates) the cache folder.
func CacheDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("config: dossier de cache utilisateur: %w", err)
	}
	return ensureDir(filepath.Join(base, AppName))
}

// DefaultPath returns the path of config.json in the current folder.
func DefaultPath() (string, error) {
	dir, err := ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

// Load loads the configuration.
//
// Behaviour aligned with Python:
//   - missing file    → (default values, nil)
//   - invalid JSON    → (default values, error): the caller decides
//     whether to report the problem to the user;
//   - unknown fields  → ignored (upward compatibility both ways).
func Load(path string) (AppConfig, error) {
	cfg := DefaultAppConfig()

	if path == "" {
		var err error
		if path, err = DefaultPath(); err != nil {
			return cfg, err
		}
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, fmt.Errorf("config: lecture de %s: %w", path, err)
	}

	if err := json.Unmarshal(data, &cfg); err != nil {
		// Any partly applied value is neutralized: the defaults must be
		// complete.
		return DefaultAppConfig(), fmt.Errorf("config: %s illisible (JSON invalide): %w", path, err)
	}
	// An empty value in the file (e.g. saved by an older form) must not
	// disable identifier generation: fall back to the default.
	def := DefaultAppConfig()
	if cfg.IdentifiantFormatEleve == "" {
		cfg.IdentifiantFormatEleve = def.IdentifiantFormatEleve
	}
	if cfg.IdentifiantFormatPersonnel == "" {
		cfg.IdentifiantFormatPersonnel = def.IdentifiantFormatPersonnel
	}
	if cfg.RegleDoublons == "" {
		cfg.RegleDoublons = def.RegleDoublons
	}
	return cfg, nil
}

// Save writes the configuration (JSON indented by 2, unescaped UTF-8, same
// settings as json.dumps(..., indent=2, ensure_ascii=False)).
func Save(cfg AppConfig, path string) error {
	if path == "" {
		var err error
		if path, err = DefaultPath(); err != nil {
			return err
		}
	}

	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("config: création du dossier %s: %w", dir, err)
		}
	}

	var buf []byte
	{
		var err error
		buf, err = marshal(cfg)
		if err != nil {
			return err
		}
	}

	// Atomic write: a sound file is never replaced by a partly
	// written one.
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, buf, 0o600); err != nil {
		return fmt.Errorf("config: écriture de %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("config: remplacement de %s: %w", path, err)
	}
	return nil
}

// marshal produces the final JSON (2-space indentation, unescaped UTF-8,
// no final newline), with the same settings as
// json.dumps(..., indent=2, ensure_ascii=False) on the Python side.
func marshal(cfg AppConfig) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(cfg); err != nil {
		return nil, fmt.Errorf("config: sérialisation: %w", err)
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func ensureDir(path string) (string, error) {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return "", fmt.Errorf("config: création de %s: %w", path, err)
	}
	return path, nil
}
