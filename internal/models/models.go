// Package models defines the domain types of EduSync-AD.
//
// These types are the Go mirror of the Python dataclasses of
// src/edusync_ad/core/models.py. The JSON keys stay in French
// snake_case so that the exchanged files (configuration, exports)
// stay readable by both implementations, see ROADMAP_GO_MIGRATION.md §8.
//
// Project rule: no functional loss. Any change to this file
// must stay compatible with the files produced by the Python version.
package models

// AccountType tells students from staff (separate password
// policies).
type AccountType string

const (
	AccountEleve     AccountType = "eleve"
	AccountPersonnel AccountType = "personnel"
)

// DoublonRule describes the rule that resolves duplicate identifiers.
type DoublonRule string

const (
	DoublonSuffixeNumerique    DoublonRule = "suffixe_numerique"
	DoublonSuffixeNumeriqueSep DoublonRule = "suffixe_numerique_separateur"
	DoublonPrefixeNumerique    DoublonRule = "prefixe_numerique"
	DoublonLettresPrenom       DoublonRule = "lettres_prenom"
	DoublonLettresNom          DoublonRule = "lettres_nom"
	DoublonAnneeSuffixe        DoublonRule = "annee_suffixe"
)

// ValidDoublonRule accepts a value read from a configuration file.
func ValidDoublonRule(v string) bool {
	switch DoublonRule(v) {
	case DoublonSuffixeNumerique, DoublonSuffixeNumeriqueSep, DoublonPrefixeNumerique,
		DoublonLettresPrenom, DoublonLettresNom, DoublonAnneeSuffixe:
		return true
	}
	return false
}

// PrenomComposeRule describes how a compound first name is reduced to
// make the identifier.
type PrenomComposeRule string

const (
	PrenomPremierPrenom PrenomComposeRule = "premier_prenom"
	PrenomConcatenation PrenomComposeRule = "concatenation"
	PrenomTroncature    PrenomComposeRule = "troncature"
)

// ValidPrenomComposeRule accepts a value read from a configuration
// file.
func ValidPrenomComposeRule(v string) bool {
	switch PrenomComposeRule(v) {
	case PrenomPremierPrenom, PrenomConcatenation, PrenomTroncature:
		return true
	}
	return false
}

// PasswordPolicy is the password policy (students and staff are
// configured separately). The PatternFixe field is left out of the JSON when
// it is empty, which matches `pattern_fixe = None` on the Python side exactly.
type PasswordPolicy struct {
	Longueur            int    `json:"longueur"`
	Majuscules          bool   `json:"majuscules"`
	Chiffres            bool   `json:"chiffres"`
	CaracteresSpeciaux  bool   `json:"caracteres_speciaux"`
	MotDePasseIdentique bool   `json:"mot_de_passe_identique"`
	PatternFixe         string `json:"pattern_fixe,omitempty"`
}

// DefaultPasswordPolicy takes the default values of the Python dataclass.
func DefaultPasswordPolicy() PasswordPolicy {
	return PasswordPolicy{
		Longueur:            10,
		Majuscules:          true,
		Chiffres:            true,
		CaracteresSpeciaux:  false,
		MotDePasseIdentique: false,
	}
}

// RawUserRow is a raw row as imported from the CSV (before
// generation). "ou" may be empty: the OU is then resolved from
// "classe" or from a default OU.
type RawUserRow struct {
	Prenom        string `json:"prenom"`
	Nom           string `json:"nom"`
	OU            string `json:"ou"`
	Classe        string `json:"classe,omitempty"`
	Email         string `json:"email,omitempty"`
	DateNaissance string `json:"date_naissance,omitempty"`
	Numero        string `json:"numero,omitempty"`
}

// GeneratedUser is a preview row ready to be written to
// the AD (result of Validate → Simulate, before Execute).
type GeneratedUser struct {
	Source      RawUserRow `json:"source"`
	Identifiant string     `json:"identifiant"`
	MotDePasse  string     `json:"mot_de_passe"`
	AdresseMail string     `json:"adresse_mail"`
	OUCible     string     `json:"ou_cible"`
	// ClassOUMissing is set when OUCible comes from the class and does not
	// exist in the directory yet.
	ClassOUMissing bool   `json:"class_ou_missing,omitempty"`
	Groupe         string `json:"groupe,omitempty"`
	DoublonResolu  bool   `json:"doublon_resolu"`
	DoublonAD      bool   `json:"doublon_ad"`
	Erreur         string `json:"erreur,omitempty"`
}

// NomComplet returns "first name last name".
func (u GeneratedUser) NomComplet() string {
	return u.Source.Prenom + " " + u.Source.Nom
}

// ConnectionInfo describes the AD target of the current session.
type ConnectionInfo struct {
	Domaine     string `json:"domaine"`
	Controleur  string `json:"controleur"`
	Utilisateur string `json:"utilisateur"`
	UseLDAPS    bool   `json:"use_ldaps"`
}

// DepartRow is a row of the departures file.
type DepartRow struct {
	Identifiant string   `json:"identifiant"`
	UserDN      string   `json:"user_dn,omitempty"`
	NomComplet  string   `json:"nom_complet,omitempty"`
	GroupesDN   []string `json:"groupes_dns,omitempty"`
	Erreur      string   `json:"erreur,omitempty"`
}

// MigrationRow is a row of the class migration file.
type MigrationRow struct {
	Identifiant   string `json:"identifiant"`
	OUSource      string `json:"ou_source"`
	OUDestination string `json:"ou_destination"`
	UserDN        string `json:"user_dn,omitempty"`
	NomComplet    string `json:"nom_complet,omitempty"`
	Erreur        string `json:"erreur,omitempty"`
}

// ActionLogEntry is an entry of the action log (append-only).
// The ou_source / ou_destination fields are always present in the JSON
// (empty value = no OU concerned) to stay accepted by the Python
// dataclass, which declares them as required.
type ActionLogEntry struct {
	Timestamp     string `json:"timestamp"`
	ActionType    string `json:"action_type"`
	Compte        string `json:"compte"`
	OUSource      string `json:"ou_source"`
	OUDestination string `json:"ou_destination"`
	Resultat      string `json:"resultat"`
	SessionID     string `json:"session_id"`
	Simulation    bool   `json:"simulation"`
	Detail        string `json:"detail"`
	Utilisateur   string `json:"utilisateur"`
	Domaine       string `json:"domaine"`
}

// Version of the application (set at build time through -ldflags).
var Version = "dev"

// DataVersionCurrent is the supported version of the data schema.
// Must match the last migration in internal/backup/migration.go.
const DataVersionCurrent = 4
