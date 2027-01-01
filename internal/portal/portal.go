// Package portal implements the self-service portal (M27): password reset
// and identifier lookup through a one-time code sent
// by mail, and account creation requests approved by an
// administrator.
//
// The module is independent from the interface (no dependency on the ui package):
// the directory, the mail sending, the clock and the store are injected, which
// makes it possible to test everything without a domain controller or an SMTP server.
//
// Design choices taken from the Python version (`core/portal.py`):
//   - no external dependency: SQLite (modernc.org/sqlite) and net/http;
//   - the codes are never stored in clear text: PBKDF2-HMAC-SHA256 derivation
//     (random salt per ticket), single use, with an expiry and a cap on
//     attempts;
//   - no account enumeration: the response is the same whether the account
//     exists or not.
package portal

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/estemobs/EduSync-AD/internal/config"
)

// FichierConfig is the name of the settings file (configuration folder).
const FichierConfig = "portail.json"

// FichierBase is the name of the SQLite file of the portal (data folder).
const FichierBase = "portail.db"

// LongueurCode is the number of digits of the code sent by mail
// (6 digits = 10^6 combinations).
const LongueurCode = 6

// FenetreLimitationMinutes bounds the number of sendings per identifier.
const FenetreLimitationMinutes = 15

// iterationsPBKDF2 makes the derivation of a code costly on purpose
// (a few tens of milliseconds).
const iterationsPBKDF2 = 60_000

// MessageCodeGenerique is the single response, whatever the requested account
// (anti-enumeration).
const MessageCodeGenerique = "Si un compte correspond, un code vient d'être envoyé à " +
	"l'adresse de messagerie associée."

// Verification scopes of a code.
const (
	ScopeReinitialisation = "reinitialisation"
	ScopeConsultation     = "consultation"
)

// Scopes lists the accepted scopes.
var Scopes = []string{ScopeReinitialisation, ScopeConsultation}

// Profiles of an account creation request.
const (
	ProfilEleve     = "eleve"
	ProfilPersonnel = "personnel"
)

// Profils lists the accepted profiles.
var Profils = []string{ProfilEleve, ProfilPersonnel}

// Statuses of an account creation request.
const (
	StatutEnAttente = "en_attente"
	StatutApprouvee = "approuvee"
	StatutRefusee   = "refusee"
)

// LabelsPolitique ties each profile to its label (password policy
// applied to the resets).
var LabelsPolitique = map[string]string{
	ProfilEleve:     "Élèves",
	ProfilPersonnel: "Personnels",
}

// formatISO is the timestamp format written to the database. It reproduces exactly
// `datetime.isoformat(timespec="seconds")` on a UTC instant on the Python side
// ("2026-10-17T12:34:56+00:00"): the dates written by either
// implementation are therefore interchangeable and can be compared as they are.
const formatISO = "2006-01-02T15:04:05-07:00"

// ErreurPortail is a business error fit for display (message already in French).
type ErreurPortail struct{ Message string }

// Error implements error.
func (e *ErreurPortail) Error() string { return e.Message }

// nouvelleErreurPortail builds a business error.
func nouvelleErreurPortail(format string, args ...any) *ErreurPortail {
	return &ErreurPortail{Message: fmt.Sprintf(format, args...)}
}

// ─── Configuration ─────────────────────────────────────────────────────────

// Config groups the settings of the portal: `portail.json` file (clear text,
// no secret). The field order follows the Python dataclass so that the
// JSON produced is identical.
type Config struct {
	// Actif: automatic start of the server together with the session.
	Actif bool `json:"actif"`
	// Hote is the listening interface: 127.0.0.1 = the administrator's computer,
	// 0.0.0.0 = the whole internal network.
	Hote string `json:"hote"`
	Port int    `json:"port"`
	// CodeMinutes is the validity period of a code.
	CodeMinutes int `json:"code_minutes"`
	// TentativesMax is the maximum number of attempts (right or wrong)
	// per code.
	TentativesMax int `json:"tentatives_max"`
	// EnvoisMax is the maximum number of codes requested for the same
	// identifier.
	EnvoisMax int `json:"envois_max"`
	// Password policy applied to the resets.
	Politique string `json:"politique"`
	// OUAccueil is the OU in which an account is created when a request
	// is approved.
	OUAccueil string `json:"ou_accueil"`
	// NotificationMail sends the generated identifiers on approval.
	NotificationMail bool   `json:"notification_mail"`
	Titre            string `json:"titre"`
}

// ConfigDefaut returns the default settings (identical to PortalConfig()).
func ConfigDefaut() Config {
	return Config{
		Actif:            false,
		Hote:             "127.0.0.1",
		Port:             8787,
		CodeMinutes:      10,
		TentativesMax:    5,
		EnvoisMax:        3,
		Politique:        ProfilEleve,
		OUAccueil:        "",
		NotificationMail: true,
		Titre:            "Self-service portal",
	}
}

// Valider returns the list of inconsistent settings (empty = valid).
func (c Config) Valider() []string {
	var erreurs []string
	if strings.TrimSpace(c.Hote) == "" {
		erreurs = append(erreurs, "Listening interface required (e.g. 127.0.0.1).")
	}
	if c.Port < 1 || c.Port > 65535 {
		erreurs = append(erreurs, "Invalid port (1-65535).")
	}
	if c.CodeMinutes < 1 || c.CodeMinutes > 60 {
		erreurs = append(erreurs, "Durée de validité du code invalide (1-60 minutes).")
	}
	if c.TentativesMax < 1 || c.TentativesMax > 10 {
		erreurs = append(erreurs, "Nombre de tentatives invalide (1-10).")
	}
	if c.EnvoisMax < 1 || c.EnvoisMax > 20 {
		erreurs = append(erreurs, "Nombre d'envois maximal invalide (1-20).")
	}
	if _, ok := LabelsPolitique[c.Politique]; !ok {
		erreurs = append(erreurs, fmt.Sprintf("Politique inconnue : %s", c.Politique))
	}
	if c.OUAccueil != "" && !strings.Contains(c.OUAccueil, "=") {
		erreurs = append(erreurs, fmt.Sprintf(
			"OU d'accueil invalide (DN attendu) : %s", c.OUAccueil))
	}
	return erreurs
}

// BaseURL is the address to give to the users.
func (c Config) BaseURL() string {
	hote := strings.TrimSpace(c.Hote)
	if hote == "0.0.0.0" || hote == "::" || hote == "*" {
		hote = "127.0.0.1"
	}
	return fmt.Sprintf("http://%s:%d", hote, c.Port)
}

// CheminConfigDefaut returns the path of `portail.json`.
func CheminConfigDefaut() (string, error) {
	dir, err := config.ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, FichierConfig), nil
}

// ChargerConfig reads `portail.json`. A missing, unreadable or
// partly filled file is never blocking: the missing values take
// their default (same tolerance as `load_portal_config`).
func ChargerConfig(chemin string) Config {
	if chemin == "" {
		if defaut, err := CheminConfigDefaut(); err == nil {
			chemin = defaut
		} else {
			return ConfigDefaut()
		}
	}
	cfg := ConfigDefaut()
	brut, err := os.ReadFile(chemin)
	if err != nil {
		return cfg
	}
	// The unknown keys are ignored, the missing keys keep the default.
	if err := json.Unmarshal(brut, &cfg); err != nil {
		return ConfigDefaut()
	}
	return cfg
}

// SauvegarderConfig writes `portail.json` after validation. The indented JSON
// (two spaces, unescaped UTF-8) is read back as is by the Python version.
func SauvegarderConfig(cfg Config, chemin string) (string, error) {
	if erreurs := cfg.Valider(); len(erreurs) > 0 {
		return "", nouvelleErreurPortail("Configuration du portail invalide : %s",
			strings.Join(erreurs, "; "))
	}
	if chemin == "" {
		defaut, err := CheminConfigDefaut()
		if err != nil {
			return "", err
		}
		chemin = defaut
	}
	if err := os.MkdirAll(filepath.Dir(chemin), 0o700); err != nil {
		return "", fmt.Errorf("portal: création du dossier de configuration: %w", err)
	}
	brut, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", fmt.Errorf("portal: encodage de %s: %w", FichierConfig, err)
	}
	if err := os.WriteFile(chemin, brut, 0o600); err != nil {
		return "", fmt.Errorf("portal: écriture de %s: %w", chemin, err)
	}
	return chemin, nil
}

// ─── Account read from the directory ──────────────────────────────────────

// Utilisateur is the minimal projection of an account for the portal.
type Utilisateur struct {
	DN        string `json:"dn"`
	SAM       string `json:"sam"`
	CN        string `json:"cn,omitempty"`
	Mail      string `json:"mail,omitempty"`
	Desactive bool   `json:"disabled"`
}

// NomAffichage returns the name to display (CN, or else the identifier).
func (u Utilisateur) NomAffichage() string {
	if u.CN != "" {
		return u.CN
	}
	return u.SAM
}

// ─── Account creation requests ────────────────────────────────────────────

// Demande is a pre-registration submitted from the portal.
type Demande struct {
	ID        string `json:"id"`
	Profil    string `json:"profil"`
	Prenom    string `json:"prenom"`
	Nom       string `json:"nom"`
	Mail      string `json:"mail"`
	Classe    string `json:"classe"`
	Motif     string `json:"motif"`
	Statut    string `json:"statut"`
	CreatedAt string `json:"created_at"`
	TraiteLe  string `json:"traite_le"`
	TraitePar string `json:"traite_par"`
	Note      string `json:"note"`
}

// NomComplet returns "first name last name".
func (d Demande) NomComplet() string {
	return strings.TrimSpace(d.Prenom + " " + d.Nom)
}

// horodatageISO formats an instant like the Python version.
func horodatageISO(moment time.Time) string {
	return moment.UTC().Format(formatISO)
}

// analyserISO reads back a timestamp written by Go or by Python.
func analyserISO(valeur string) (time.Time, error) {
	return time.Parse(time.RFC3339, valeur)
}

// chiffresAleatoires returns a string of n decimal digits (each
// digit drawn uniformly), like a formatted `secrets.randbelow(10**n)`.
func chiffresAleatoires(n int) (string, error) {
	limite := 1
	for i := 0; i < n; i++ {
		limite *= 10
	}
	valeur, err := entierAleatoire(limite)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%0*d", n, valeur), nil
}

// identifiantAleatoireHex returns n lowercase hexadecimal characters
// (equivalent of `uuid.uuid4().hex[:n]` for an opaque identifier).
func identifiantAleatoireHex(n int) (string, error) {
	octets, err := octetsAleatoires((n + 1) / 2)
	if err != nil {
		return "", err
	}
	hexa := fmt.Sprintf("%x", octets)
	return hexa[:n], nil
}
