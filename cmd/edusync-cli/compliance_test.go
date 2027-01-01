package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/estemobs/EduSync-AD/internal/compliance"
)

func TestComplianceMFA(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "data"))

	// Without a configuration, the MFA must be "none"
	out, err := execution(t, "compliance", "mfa")
	if err != nil {
		t.Fatalf("compliance mfa: %v", err)
	}
	if !strings.Contains(out, "MFA status: none") {
		t.Errorf("expected status none, got: %s", out)
	}
	if !strings.Contains(out, "MFA not enabled") {
		t.Errorf("detail missing: %s", out)
	}
}

func TestComplianceRGPD(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "data"))

	out, err := execution(t, "compliance", "rgpd")
	if err != nil {
		t.Fatalf("compliance rgpd: %v", err)
	}
	if !strings.Contains(out, "GDPR report") {
		t.Errorf("title missing: %s", out)
	}
	if !strings.Contains(out, "accounts: 0") {
		t.Errorf("account inventory missing: %s", out)
	}
}

func TestCompliancePSO(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "data"))

	out, err := execution(t, "compliance", "pso")
	if err != nil {
		t.Fatalf("compliance pso: %v", err)
	}
	if !strings.Contains(out, "Compliance score") {
		t.Errorf("score missing: %s", out)
	}
	if !strings.Contains(out, "PSO-Eleves") || !strings.Contains(out, "PSO-Personnels") {
		t.Errorf("proposed PSOs missing: %s", out)
	}
}

func TestComplianceSignVerify(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "data"))

	// Create a test JSON file
	fichier := filepath.Join(dir, "test.json")
	donnees := map[string]string{"cle": "valeur", "autre": "test"}
	brut, _ := json.MarshalIndent(donnees, "", "  ")
	if err := os.WriteFile(fichier, brut, 0o600); err != nil {
		t.Fatal(err)
	}

	// Signer
	sigFile := filepath.Join(dir, "signature.json")
	out, err := execution(t, "compliance", "sign", "-fichier", fichier, "-sortie", sigFile)
	if err != nil {
		t.Fatalf("compliance sign: %v\n%s", err, out)
	}

	var sig compliance.SignatureExport
	if err := json.Unmarshal([]byte(out), &sig); err != nil {
		t.Fatalf("invalid signature JSON: %v\n%s", err, out)
	}
	if sig.Signature == "" || sig.DataHash == "" || sig.Algorithm != "HMAC-SHA256" {
		t.Errorf("incomplete signature: %+v", sig)
	}

	// Verify
	out, err = execution(t, "compliance", "verify", "-fichier", fichier, "-signature", sigFile)
	if err != nil {
		t.Fatalf("compliance verify: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Valid signature") {
		t.Errorf("verification failed: %s", out)
	}

	// Modify the file -> the verification must fail
	donneesMod := map[string]string{"cle": "valeur_modifiee", "autre": "test"}
	brut2, _ := json.MarshalIndent(donneesMod, "", "  ")
	if err := os.WriteFile(fichier, brut2, 0o600); err != nil {
		t.Fatal(err)
	}

	_, err = execution(t, "compliance", "verify", "-fichier", fichier, "-signature", sigFile)
	if err == nil {
		t.Error("the verification should have failed after a change")
	}
}

func TestComplianceSecret(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "data"))

	out, err := execution(t, "compliance", "secret", "--json")
	if err != nil {
		t.Fatalf("compliance secret: %v", err)
	}
	var res map[string]any
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if res["mfa_secret"] == "" {
		t.Error("secret missing")
	}
	if len(res["mfa_secret"].(string)) < 20 {
		t.Errorf("secret too short: %s", res["mfa_secret"])
	}
	if res["methode"] != "totp" {
		t.Errorf("unexpected method: %v", res["methode"])
	}
	codes := res["codes_secours"].([]any)
	if len(codes) != 10 {
		t.Errorf("expected 10 codes, got %d", len(codes))
	}
	empreintes := res["codes_empreintes"].([]any)
	if len(empreintes) != 10 {
		t.Errorf("expected 10 hashes, got %d", len(empreintes))
	}
}

func TestComplianceSession(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "data"))

	// Without a log or sessions, the report must be compliant (0 sessions)
	out, err := execution(t, "compliance", "session", "--json")
	if err != nil {
		t.Fatalf("compliance session: %v", err)
	}
	var res compliance.RapportSessionUnique
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if res.Statut != "compliant" {
		t.Errorf("expected status compliant, got: %s", res.Statut)
	}
	if res.SessionsActives != 0 {
		t.Errorf("expected 0 sessions, got %d", res.SessionsActives)
	}
}
