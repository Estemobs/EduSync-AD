package compliance

import (
	"strings"
	"testing"
	"time"

	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/estemobs/EduSync-AD/internal/crypto"
	"github.com/estemobs/EduSync-AD/internal/models"
)

// cleTest returns a valid AES key for the tests.
func cleTest(t *testing.T) []byte {
	t.Helper()
	cle, err := crypto.NewKey()
	if err != nil {
		t.Fatalf("generating the key: %v", err)
	}
	return cle
}

// TestVerifierMFAAdmin covers the three statuses.
func TestVerifierMFAAdmin(t *testing.T) {
	// No MFA: status "none", two gaps reported.
	rapport := VerifierMFAAdmin(ConfigDefaut())
	if rapport.Statut != MFAAucun {
		t.Fatalf("status = %q", rapport.Statut)
	}
	if len(rapport.Details) < 2 || len(rapport.Recommandations) < 2 {
		t.Fatalf("report = %+v", rapport)
	}

	// MFA on but without a secret or recovery codes: "partial".
	partiel := Config{MFAActif: true, MFAMethode: MethodeTOTP, DureeSessionMinutes: 480, ConservationJours: 365}
	rapport = VerifierMFAAdmin(partiel)
	if rapport.Statut != MFAPartiel {
		t.Fatalf("status = %q (%+v)", rapport.Statut, rapport)
	}

	// Complete configuration.
	codes, empreintes, err := GenererCodesSecours()
	if err != nil {
		t.Fatal(err)
	}
	_ = codes // the codes in clear text are only persisted as digests
	complet := partiel
	complet.MFASecret = "JBSWY3DPEHPK3PXP"
	complet.MFACodesSecours = empreintes
	rapport = VerifierMFAAdmin(complet)
	if rapport.Statut != MFAComplet {
		t.Fatalf("status = %q (%+v)", rapport.Statut, rapport)
	}
	if len(rapport.Details) != 0 {
		t.Errorf("details = %v", rapport.Details)
	}

	// Unknown method: reported.
	inconnu := complet
	inconnu.MFAMethode = "sms"
	if rapport := VerifierMFAAdmin(inconnu); rapport.Statut != MFAPartiel {
		t.Errorf("status = %q", rapport.Statut)
	}
}

func TestGenererCleSeche(t *testing.T) {
	cle := cleTest(t)
	moment := time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)

	seche, err := GenererCleSeche("Administrator", cle, moment)
	if err != nil {
		t.Fatal(err)
	}
	if seche.AdminID != "Administrator" {
		t.Errorf("admin = %q", seche.AdminID)
	}
	if seche.DateCreation != "2026-10-17T12:00:00+00:00" {
		t.Errorf("creation = %q", seche.DateCreation)
	}
	attendu := moment.AddDate(0, 0, ValiditeCleSecheJours).Format(formatISO)
	if seche.DateExpiration != attendu {
		t.Errorf("expiry = %q, expected %q", seche.DateExpiration, attendu)
	}
	if seche.Description == "" {
		t.Error("empty description")
	}

	// The key is read back with the local AES key and is 32 bytes long (64
	// hexadecimal characters in the Python version).
	clair, err := crypto.Decrypt(cle, seche.CleChiffree)
	if err != nil {
		t.Fatalf("decryption: %v", err)
	}
	if len(clair) != 64 {
		t.Errorf("clear-text key = %d characters", len(clair))
	}

	if _, err := GenererCleSeche("  ", cle, moment); err == nil {
		t.Error("an empty identifier must be refused")
	}
	if _, err := GenererCleSeche("admin", []byte("court"), moment); err == nil {
		t.Error("an invalid AES key must be refused")
	}
}

func TestVerifierSessionUnique(t *testing.T) {
	cfg := ConfigDefaut()
	cfg.SessionUnique = true

	// No session: compliant.
	rapport := VerifierSessionUnique(cfg, nil)
	if rapport.Statut != "compliant" || len(rapport.Doublons) != 0 {
		t.Fatalf("report = %+v", rapport)
	}

	// Two sessions for the same operator: violation named.
	sessions := []Session{
		{Operateur: "admin", Domaine: "EDUSYNC.LOCAL", SessionID: "a"},
		{Operateur: "ADMIN", Domaine: "edusync.local", SessionID: "b"},
		{Operateur: "aide", Domaine: "EDUSYNC.LOCAL", SessionID: "c"},
	}
	rapport = VerifierSessionUnique(cfg, sessions)
	if rapport.Statut != "violation" {
		t.Fatalf("status = %q", rapport.Statut)
	}
	if len(rapport.Doublons) != 1 || !strings.Contains(rapport.Doublons[0], "admin@edusync.local") {
		t.Fatalf("doublons = %v", rapport.Doublons)
	}
	if rapport.SessionsActives != 3 {
		t.Errorf("sessions = %d", rapport.SessionsActives)
	}

	// Policy off.
	cfg.SessionUnique = false
	rapport = VerifierSessionUnique(cfg, sessions)
	if rapport.Statut != "desactive" {
		t.Fatalf("status = %q", rapport.Statut)
	}
}

func TestAnalyserGranulariteMDP(t *testing.T) {
	// Default configuration: different and short policies → lowered
	// score and PSOs suggested.
	analyse := AnalyserGranulariteMDP(config.DefaultAppConfig())
	if len(analyse.Politiques) != 2 {
		t.Fatalf("politiques = %+v", analyse.Politiques)
	}
	if analyse.Politiques[0].Longueur < 12 || analyse.Politiques[1].Longueur < 14 {
		t.Errorf("not enough lengths reported: %+v", analyse.Politiques)
	}
	if len(analyse.Differences) == 0 {
		t.Error("the default policies differ: a gap is expected")
	}
	if analyse.Score >= 100 {
		t.Errorf("score = %d, expected < 100", analyse.Score)
	}

	// Hardened and identical policies: no more length gap.
	cfg := config.DefaultAppConfig()
	cfg.PolitiqueMDPEleve = models.PasswordPolicy{
		Longueur: 14, Majuscules: true, Chiffres: true, CaracteresSpeciaux: true,
	}
	cfg.PolitiqueMDPPersonnel = cfg.PolitiqueMDPEleve
	analyse = AnalyserGranulariteMDP(cfg)
	if analyse.Score < 90 {
		t.Errorf("score = %d, expected ≥ 90 (%+v)", analyse.Score, analyse.Differences)
	}
	for _, difference := range analyse.Differences {
		if strings.Contains(difference, "Different lengths") {
			t.Errorf("unexpected length gap: %q", difference)
		}
	}
}

func TestScriptPSO(t *testing.T) {
	analyse := AnalyserGranulariteMDP(config.DefaultAppConfig())
	script := ScriptPSO(analyse, "DC=lycee,DC=local")
	for _, attendu := range []string{
		"New-ADFineGrainedPasswordPolicy",
		"PSO-Eleves",
		"PSO-Personnels",
		"Add-ADFineGrainedPasswordPolicySubject",
		"DC=lycee,DC=local",
	} {
		if !strings.Contains(script, attendu) {
			t.Errorf("script without %q", attendu)
		}
	}
	if strings.Contains(script, "Nom inconnu") {
		t.Error("inconsistent script")
	}
}

func TestSignerEtVerifierExport(t *testing.T) {
	cle := cleTest(t)
	moment := time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)
	donnees := map[string]any{"eleves": 42, "etablissement": "Collège Jean Moulin", "actif": true}

	signature, err := SignerExport(donnees, cle, moment)
	if err != nil {
		t.Fatal(err)
	}
	if signature.Algorithm != AlgorithmeSignature {
		t.Errorf("algorithme = %q", signature.Algorithm)
	}
	if len(signature.Signature) != 64 || len(signature.DataHash) != 64 {
		t.Errorf("hashes with an unexpected size: %+v", signature)
	}
	if signature.Horodatage != "2026-10-17T12:00:00+00:00" {
		t.Errorf("horodatage = %q", signature.Horodatage)
	}

	if err := VerifierExport(donnees, signature, cle); err != nil {
		t.Fatalf("verification: %v", err)
	}

	// Modified data: refused.
	modifie := map[string]any{"eleves": 43, "etablissement": "Collège Jean Moulin", "actif": true}
	if err := VerifierExport(modifie, signature, cle); err == nil {
		t.Error("modified data must be detected")
	}

	// Wrong key: refused (same data, identical digest but different
	// signature).
	if err := VerifierExport(donnees, signature, cleTest(t)); err == nil {
		t.Error("a wrong key must invalidate the signature")
	}

	// The signature is deterministic for identical data.
	autre, err := SignerExport(donnees, cle, moment.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if autre.Signature != signature.Signature || autre.DataHash != signature.DataHash {
		t.Error("the signature must depend neither on the time nor on the call order")
	}
	if autre.Horodatage == signature.Horodatage {
		t.Error("the timestamps must differ")
	}

	if _, err := SignerExport(donnees, []byte("court"), moment); err == nil {
		t.Error("an invalid key must be refused")
	}
	if err := VerifierExport(donnees, signature, []byte("court")); err == nil {
		t.Error("an invalid key must be refused by the verification")
	}
}
