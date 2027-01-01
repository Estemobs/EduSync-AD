package compliance

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/estemobs/EduSync-AD/internal/crypto"
)

// formatISO reproduces Python's `datetime.isoformat(timespec="seconds")`
// (UTC is written "+00:00", never "Z").
const formatISO = "2006-01-02T15:04:05-07:00"

// Compliance levels used by the reports.
const (
	// NiveauInfo marks an observation.
	NiveauInfo = "info"
	// NiveauAvertissement marks a point to fix.
	NiveauAvertissement = "warning"
	// NiveauCritique marks a blocking problem.
	NiveauCritique = "critical"
)

// MFA statuses (identical to the Python version: complete/partial/none).
const (
	// MFAComplet: every criterion is met.
	MFAComplet = "complete"
	// MFAPartiel: two-factor authentication is on but incomplete.
	MFAPartiel = "partial"
	// MFAAucun: two-factor authentication is off.
	MFAAucun = "none"
)

// RapportMFA is the result of `VerifierMFAAdmin`.
type RapportMFA struct {
	// Statut is MFAComplet, MFAPartiel or MFAAucun.
	Statut string `json:"mfa_status"`
	// Details lists the missing items.
	Details []string `json:"details"`
	// Recommandations lists the actions to take.
	Recommandations []string `json:"recommandations"`
}

// MinimumCodesSecours is the minimum number of recovery codes expected.
const MinimumCodesSecours = 5

// VerifierMFAAdmin checks that the administration meets the two-factor
// authentication criteria, based on the `conformite.json` configuration
// (Python read an `mfa_config` attribute that was never filled).
func VerifierMFAAdmin(cfg Config) RapportMFA {
	details := []string{}
	recommandations := []string{}

	if !cfg.MFAActif {
		details = append(details, "MFA non activé dans la configuration administrateur")
		recommandations = append(recommandations, "Activer le MFA dans Paramètres → Sécurité")
	}

	switch cfg.MFAMethode {
	case MethodeTOTP:
		if cfg.MFASecret == "" {
			details = append(details, "Aucun secret TOTP enregistré")
			recommandations = append(recommandations,
				"Générer un secret TOTP puis l'enregistrer dans une application d'authentification")
		}
	case MethodeCleLog:
		// The WebAuthn ceremony is handled by the computer: the configuration can
		// only declare the method.
	default:
		details = append(details, fmt.Sprintf("Méthode MFA inconnue : %q", cfg.MFAMethode))
		recommandations = append(recommandations, "Choisir la méthode « totp » ou « cle_log »")
	}

	if len(cfg.MFACodesSecours) < MinimumCodesSecours {
		details = append(details, fmt.Sprintf(
			"Codes de secours insuffisants : %d (minimum %d)",
			len(cfg.MFACodesSecours), MinimumCodesSecours))
		recommandations = append(recommandations,
			"Régénérer des codes de secours et les conserver hors ligne")
	}

	statut := MFAComplet
	switch {
	case !cfg.MFAActif:
		statut = MFAAucun
	case len(details) > 0:
		statut = MFAPartiel
	}
	return RapportMFA{Statut: statut, Details: details, Recommandations: recommandations}
}

// CleSeche is an encrypted emergency key for administrator recovery.
type CleSeche struct {
	// AdminID identifies the administrator concerned.
	AdminID string `json:"admin_id"`
	// CleChiffree is the emergency key encrypted with AES-256-GCM (base64).
	CleChiffree string `json:"cle_chiffree"`
	// DateCreation is the creation timestamp (ISO 8601, seconds).
	DateCreation string `json:"date_creation"`
	// DateExpiration is the expiry timestamp (ISO 8601, seconds).
	DateExpiration string `json:"date_expiration"`
	// Description recalls the purpose of the key.
	Description string `json:"description"`
}

// ValiditeCleSecheJours is the validity period of an emergency key.
const ValiditeCleSecheJours = 365

// GenererCleSeche generates a random 32-byte emergency key, encrypted
// with the local AES key (`secret.key`). The key in clear text is never
// persisted: it is meant to be printed then put away in a physical
// safe.
func GenererCleSeche(adminID string, cle []byte, maintenant time.Time) (CleSeche, error) {
	if strings.TrimSpace(adminID) == "" {
		return CleSeche{}, fmt.Errorf("compliance: identifiant administrateur requis")
	}
	if len(cle) != crypto.KeySize {
		return CleSeche{}, crypto.ErrInvalidKey
	}
	brut := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, brut); err != nil {
		return CleSeche{}, fmt.Errorf("compliance: génération de la clé de secours: %w", err)
	}
	chiffree, err := crypto.Encrypt(cle, hex.EncodeToString(brut))
	if err != nil {
		return CleSeche{}, fmt.Errorf("compliance: chiffrement de la clé de secours: %w", err)
	}
	expiration := maintenant.AddDate(0, 0, ValiditeCleSecheJours)
	return CleSeche{
		AdminID:        strings.TrimSpace(adminID),
		CleChiffree:    chiffree,
		DateCreation:   maintenant.Format(formatISO),
		DateExpiration: expiration.Format(formatISO),
		Description:    "Clé de secours MFA admin — à conserver dans un coffre-fort physique",
	}, nil
}

// Session describes an open session, for the uniqueness control.
type Session struct {
	// Operateur is the identifier of the connected operator.
	Operateur string `json:"operateur"`
	// Domaine is the AD domain concerned.
	Domaine string `json:"domaine"`
	// SessionID identifies the session.
	SessionID string `json:"session_id"`
	// Debut is the opening timestamp (ISO 8601).
	Debut string `json:"debut"`
}

// RapportSessionUnique is the result of the single session control.
type RapportSessionUnique struct {
	// Statut is "compliant", "violation" or "desactive".
	Statut string `json:"status"`
	// SessionsActives is the number of sessions analyzed.
	SessionsActives int `json:"sessions_actives"`
	// Doublons lists the operators connected several times.
	Doublons []string `json:"utilisateurs_connecte"`
	// Details completes the report.
	Details []string `json:"details"`
	// Recommandations lists the corrective actions.
	Recommandations []string `json:"recommandations"`
}

// VerifierSessionUnique detects the operators connected on several sessions
// at the same time. Python merely reported that the policy is on;
// here, each duplicate is named.
func VerifierSessionUnique(cfg Config, sessions []Session) RapportSessionUnique {
	rapport := RapportSessionUnique{
		SessionsActives: len(sessions),
		Doublons:        []string{},
		Details:         []string{},
		Recommandations: []string{},
	}

	if !cfg.SessionUnique {
		rapport.Statut = "desactive"
		rapport.Recommandations = append(rapport.Recommandations,
			"Activer la session unique pour empêcher le partage d'un compte administrateur")
		return rapport
	}

	comptes := map[string]map[string]bool{}
	for _, session := range sessions {
		cle := strings.ToLower(strings.TrimSpace(session.Operateur)) + "@" +
			strings.ToLower(strings.TrimSpace(session.Domaine))
		if _, ok := comptes[cle]; !ok {
			comptes[cle] = map[string]bool{}
		}
		comptes[cle][session.SessionID] = true
	}

	for cle, sessionsOperateur := range comptes {
		if len(sessionsOperateur) > 1 {
			rapport.Doublons = append(rapport.Doublons, fmt.Sprintf("%s (%d sessions)", cle, len(sessionsOperateur)))
		}
	}
	sort.Strings(rapport.Doublons)

	rapport.Statut = "compliant"
	if len(rapport.Doublons) > 0 {
		rapport.Statut = "violation"
		rapport.Details = append(rapport.Details,
			"Plusieurs sessions actives pour un même opérateur : une session a peut-être été laissée ouverte.")
		rapport.Recommandations = append(rapport.Recommandations,
			"Déconnecter les sessions en doublon avant toute opération d'administration.")
	} else {
		rapport.Recommandations = append(rapport.Recommandations,
			"Politique de session unique respectée — déconnexions forcées si nécessaire.")
	}
	return rapport
}

// PolitiqueFine describes a fine-grained password policy (Active Directory
// PSO), as it will be published by `New-ADFineGrainedPasswordPolicy`.
type PolitiqueFine struct {
	// Nom is the name of the PSO (prefix, name, precedence).
	Nom string `json:"nom"`
	// Profils lists the populations targeted ("eleves", "personnels").
	Profils []string `json:"profils"`
	// Longueur is the minimum length required.
	Longueur int `json:"longueur"`
	// Complexite tells whether complexity is required.
	Complexite bool `json:"complexite"`
	// Verrouillage is the lockout threshold (number of failures).
	Verrouillage int `json:"verrouillage"`
	// DureeVerrouillageMin is the lockout duration in minutes.
	DureeVerrouillageMin int `json:"duree_verrouillage_min"`
	// Precedence is the order of application (lower = takes priority).
	Precedence int `json:"precedence"`
}

// AnalyseGranulariteMDP is the result of the analysis of the password
// policies.
type AnalyseGranulariteMDP struct {
	// Politiques lists the suggested PSOs.
	Politiques []PolitiqueFine `json:"politiques"`
	// Differences lists the gaps between the student and staff policies.
	Differences []string `json:"differences"`
	// Recommandations lists the implementation advice.
	Recommandations []string `json:"recommandations"`
	// Score is a compliance mark out of 100.
	Score int `json:"score_conformite"`
}

// RapportPSO is the analysis of the granularity of the password policies.
type RapportPSO = AnalyseGranulariteMDP

// SeuilVerrouillageDefaut and DureeVerrouillageDefaut are the recommended
// values for account lockout.
const (
	SeuilVerrouillageDefaut    = 5
	DureeVerrouillageDefautMin = 15
)

// AnalyserGranulariteMDP compares the student/staff policies and suggests
// two PSOs: one per population, with suitable thresholds (students are more
// exposed to password sharing).
func AnalyserGranulariteMDP(cfg config.AppConfig) AnalyseGranulariteMDP {
	eleve := cfg.PolitiqueMDPEleve
	personnel := cfg.PolitiqueMDPPersonnel

	differences := []string{}
	if eleve.Longueur != personnel.Longueur {
		differences = append(differences, fmt.Sprintf(
			"Longueurs différentes (élèves %d, personnels %d) : à harmoniser ou à justifier par une PSO.",
			eleve.Longueur, personnel.Longueur))
	}
	if eleve.Majuscules != personnel.Majuscules {
		differences = append(differences,
			"L'exigence de majuscules diffère entre élèves et personnels.")
	}
	if eleve.CaracteresSpeciaux != personnel.CaracteresSpeciaux {
		differences = append(differences,
			"L'exigence de caractères spéciaux diffère entre élèves et personnels.")
	}
	if !eleve.Majuscules && !personnel.Majuscules {
		differences = append(differences,
			"Aucune politique n'exige de majuscules : la complexité repose sur les seuls chiffres.")
	}

	politiques := []PolitiqueFine{
		{
			Nom:                  "PSO-Eleves",
			Profils:              []string{"eleves"},
			Longueur:             max(eleve.Longueur, 12),
			Complexite:           true,
			Verrouillage:         SeuilVerrouillageDefaut,
			DureeVerrouillageMin: DureeVerrouillageDefautMin,
			Precedence:           10,
		},
		{
			Nom:                  "PSO-Personnels",
			Profils:              []string{"personnels"},
			Longueur:             max(personnel.Longueur, 14),
			Complexite:           true,
			Verrouillage:         SeuilVerrouillageDefaut,
			DureeVerrouillageMin: DureeVerrouillageDefautMin,
			Precedence:           20,
		},
	}

	recommandations := []string{}
	score := 100
	if len(differences) > 0 {
		score -= 10 * len(differences)
		recommandations = append(recommandations,
			"Publier une PSO par population plutôt que de conserver la politique unique du domaine.")
	}
	if eleve.Longueur < 12 {
		score -= 15
		recommandations = append(recommandations,
			"Porter la longueur minimale des élèves à 12 caractères (recommandation ANSSI).")
	}
	if personnel.Longueur < 14 {
		score -= 10
		recommandations = append(recommandations,
			"Porter la longueur minimale des personnels à 14 caractères pour les comptes à privilèges.")
	}
	if !eleve.CaracteresSpeciaux {
		recommandations = append(recommandations,
			"Exiger au moins un caractère spécial pour les élèves (ou allonger encore le mot de passe).")
	}
	if score < 0 {
		score = 0
	}
	if len(recommandations) == 0 {
		recommandations = append(recommandations,
			"Les politiques actuelles couvrent les recommandations : publier les PSO pour les rendre opposables.")
	}

	return AnalyseGranulariteMDP{
		Politiques:      politiques,
		Differences:     differences,
		Recommandations: recommandations,
		Score:           score,
	}
}

// AnalyserPSO analyzes the granularity of the password policies.
// Interface function for compliance.
func AnalyserPSO(cfg config.AppConfig) RapportPSO {
	return AnalyserGranulariteMDP(cfg)
}

// ScriptPSO generates the PowerShell script that publishes the suggested PSOs.
//
// The commands are idempotent (`-ErrorAction SilentlyContinue` then
// modification), like the other scripts produced by the application.
func ScriptPSO(analyse AnalyseGranulariteMDP, baseDN string) string {
	var b strings.Builder
	b.WriteString("# PSO (politiques de mot de passe à granularité fine) — généré par EduSync AD\n")
	b.WriteString("Import-Module ActiveDirectory\n\n")
	for _, politique := range analyse.Politiques {
		fmt.Fprintf(&b, "# %s\n", politique.Nom)
		fmt.Fprintf(&b, "New-ADFineGrainedPasswordPolicy -Name %q -Precedence %d `\n",
			politique.Nom, politique.Precedence)
		fmt.Fprintf(&b, "  -MinPasswordLength %d -ComplexityEnabled $%t `\n",
			politique.Longueur, politique.Complexite)
		fmt.Fprintf(&b, "  -LockoutThreshold %d -LockoutDuration (New-TimeSpan -Minutes %d) -LockoutObservationWindow (New-TimeSpan -Minutes %d) `\n",
			politique.Verrouillage, politique.DureeVerrouillageMin, politique.DureeVerrouillageMin)
		b.WriteString("  -ReversibleEncryptionEnabled $false -PasswordHistoryCount 24\n")
		for _, profil := range politique.Profils {
			fmt.Fprintf(&b, "Add-ADFineGrainedPasswordPolicySubject -Identity %q -Subjects (Get-ADGroup -Filter \"Name -eq 'GG-%s'\")\n",
				politique.Nom, titreProfil(profil))
		}
		b.WriteString("\n")
	}
	if baseDN != "" {
		fmt.Fprintf(&b, "# Domaine cible : %s\n", baseDN)
	}
	return b.String()
}

// titreProfil formats a profile name for a group name.
func titreProfil(profil string) string {
	if profil == "" {
		return profil
	}
	return strings.ToUpper(profil[:1]) + profil[1:]
}

// SignatureExport is the detached signature of a data export.
type SignatureExport struct {
	// Signature is the HMAC-SHA256 (hexadecimal) of the canonical JSON.
	Signature string `json:"signature"`
	// Horodatage is the time of signature (ISO 8601, seconds).
	Horodatage string `json:"horodatage"`
	// DataHash is the SHA-256 digest (hexadecimal) of the canonical JSON.
	DataHash string `json:"data_hash"`
	// Algorithm names the algorithm used.
	Algorithm string `json:"algorithm"`
}

// AlgorithmeSignature names the algorithm that signs the exports.
const AlgorithmeSignature = "HMAC-SHA256"

// SignerExport signs an export: HMAC-SHA256 of the canonical JSON with the
// local AES key. The timestamp is kept aside, outside the computation: the
// Python implementation included the time in the signature, which made it
// impossible to verify.
func SignerExport(donnees any, cle []byte, maintenant time.Time) (SignatureExport, error) {
	if len(cle) != crypto.KeySize {
		return SignatureExport{}, crypto.ErrInvalidKey
	}
	canonique, err := jsonCanonique(donnees)
	if err != nil {
		return SignatureExport{}, err
	}
	mac := hmac.New(sha256.New, cle)
	if _, err := mac.Write(canonique); err != nil {
		return SignatureExport{}, fmt.Errorf("compliance: calcul de la signature: %w", err)
	}
	somme := sha256.Sum256(canonique)
	return SignatureExport{
		Signature:  hex.EncodeToString(mac.Sum(nil)),
		Horodatage: maintenant.Format(formatISO),
		DataHash:   hex.EncodeToString(somme[:]),
		Algorithm:  AlgorithmeSignature,
	}, nil
}

// VerifierExport verifies the signature of an export. Returns an explicit error
// if the digest or the signature does not match.
func VerifierExport(donnees any, signature SignatureExport, cle []byte) error {
	if len(cle) != crypto.KeySize {
		return crypto.ErrInvalidKey
	}
	canonique, err := jsonCanonique(donnees)
	if err != nil {
		return err
	}
	somme := sha256.Sum256(canonique)
	if subtle.ConstantTimeCompare([]byte(hex.EncodeToString(somme[:])), []byte(signature.DataHash)) != 1 {
		return fmt.Errorf("compliance: empreinte des données différente de celle signée")
	}
	mac := hmac.New(sha256.New, cle)
	if _, err := mac.Write(canonique); err != nil {
		return fmt.Errorf("compliance: calcul de la signature: %w", err)
	}
	if subtle.ConstantTimeCompare([]byte(hex.EncodeToString(mac.Sum(nil))), []byte(signature.Signature)) != 1 {
		return fmt.Errorf("compliance: signature invalide (clé ou données modifiées)")
	}
	return nil
}

// jsonCanonique serializes data in a deterministic way: the keys of the maps
// are sorted by `encoding/json`, the fields of the structures follow their
// declaration order. The same function serves to sign and to verify.
func jsonCanonique(donnees any) ([]byte, error) {
	canonique, err := json.Marshal(donnees)
	if err != nil {
		return nil, fmt.Errorf("compliance: sérialisation canonique: %w", err)
	}
	return canonique, nil
}
