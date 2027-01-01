package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/estemobs/EduSync-AD/internal/audit"
	"github.com/estemobs/EduSync-AD/internal/models"
)

// configIsolee isolates the user configuration in a temporary folder:
// the assistant reads `config.json` to know the identifier naming rules, so the
// tests must not depend on the computer that runs them.
func configIsolee(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
}

func TestAssistantSmartID(t *testing.T) {
	configIsolee(t)

	out, err := execution(t, "assistant", "smart-id", "--prenom", "Thomas", "--nom", "Martin")
	if err != nil {
		t.Fatalf("smart-id: %v", err)
	}
	if strings.TrimSpace(out) != "thomas.martin" {
		t.Fatalf("output = %q", out)
	}

	out, err = execution(t, "assistant", "smart-id", "--prenom", "Thomas", "--nom", "Martin",
		"--format", "prenomNom")
	if err != nil {
		t.Fatalf("smart-id: %v", err)
	}
	if strings.TrimSpace(out) != "thomasMartin" {
		t.Fatalf("output = %q", out)
	}
}

func TestAssistantSmartIDDoublon(t *testing.T) {
	configIsolee(t)

	out, err := execution(t, "assistant", "smart-id", "--prenom", "Thomas", "--nom", "Martin",
		"--existing", "thomas.martin, autre.identifiant", "--json")
	if err != nil {
		t.Fatalf("smart-id: %v", err)
	}
	var resultat struct {
		Identifiant string `json:"identifiant"`
		Doublon     bool   `json:"doublon"`
		Format      string `json:"format"`
	}
	if err := json.Unmarshal([]byte(out), &resultat); err != nil {
		t.Fatalf("invalid JSON (%s): %v", out, err)
	}
	if resultat.Identifiant != "thomas.martin2" || !resultat.Doublon {
		t.Fatalf("result = %+v", resultat)
	}
	if resultat.Format != "prenom.nom" {
		t.Fatalf("format = %q", resultat.Format)
	}
}

func TestAssistantSmartIDOptionsObligatoires(t *testing.T) {
	configIsolee(t)

	if _, err := execution(t, "assistant", "smart-id", "--nom", "Martin"); err == nil {
		t.Fatal("an error is expected without --prenom")
	}
	if _, err := execution(t, "assistant", "smart-id", "--prenom", "Thomas"); err == nil {
		t.Fatal("an error is expected without --nom")
	}
}

func TestAssistantSecurity(t *testing.T) {
	configIsolee(t)

	out, err := execution(t, "assistant", "security", "--json")
	if err != nil {
		t.Fatalf("security: %v", err)
	}
	var rapport struct {
		Score           int `json:"score"`
		Recommandations []struct {
			Type    string `json:"type"`
			Niveau  string `json:"niveau"`
			Message string `json:"message"`
		} `json:"recommandations"`
	}
	if err := json.Unmarshal([]byte(out), &rapport); err != nil {
		t.Fatalf("invalid JSON (%s): %v", out, err)
	}
	if rapport.Score <= 0 || rapport.Score > 100 {
		t.Fatalf("score = %d", rapport.Score)
	}
}

func TestAssistantSecuritySuperAdmin(t *testing.T) {
	configIsolee(t)

	out, err := execution(t, "assistant", "security", "--role", "super_admin", "--portees-vides", "--json")
	if err != nil {
		t.Fatalf("security: %v", err)
	}
	if !strings.Contains(out, "\"type\": \"rbac\"") {
		t.Fatalf("RBAC recommendation missing: %s", out)
	}
}

func TestAssistantJournal(t *testing.T) {
	configIsolee(t)

	chemin := filepath.Join(t.TempDir(), "journal.db")
	journal, err := audit.Open(chemin)
	if err != nil {
		t.Fatalf("opening the log: %v", err)
	}
	entrees := []models.ActionLogEntry{
		{Timestamp: "2026-10-17T09:00:00+00:00", ActionType: "create_user",
			Resultat: "succes", Utilisateur: "admin"},
		{Timestamp: "2026-10-17T23:00:00+00:00", ActionType: "delete_user",
			Resultat: "echec", Utilisateur: "aide"},
	}
	for _, entree := range entrees {
		if err := journal.Record(entree); err != nil {
			t.Fatalf("writing the log: %v", err)
		}
	}
	if err := journal.Close(); err != nil {
		t.Fatalf("closing the log: %v", err)
	}

	out, err := execution(t, "assistant", "journal", "--journal", chemin, "--json")
	if err != nil {
		t.Fatalf("log: %v", err)
	}
	var rapport struct {
		Total        int `json:"total"`
		Echecs       int `json:"echecs"`
		HorsHoraires int `json:"hors_horaires"`
	}
	if err := json.Unmarshal([]byte(out), &rapport); err != nil {
		t.Fatalf("invalid JSON (%s): %v", out, err)
	}
	if rapport.Total != 2 || rapport.Echecs != 1 || rapport.HorsHoraires != 1 {
		t.Fatalf("report = %+v", rapport)
	}
}

func TestAssistantAnomaliesSansSite(t *testing.T) {
	configIsolee(t)

	// No saved site: the command must explain what to do rather than
	// try a connection.
	_, err := execution(t, "assistant", "anomalies")
	if err == nil || !strings.Contains(err.Error(), "no saved site") {
		t.Fatalf("error = %v", err)
	}

	_, err = execution(t, "assistant", "cleanup")
	if err == nil || !strings.Contains(err.Error(), "no saved site") {
		t.Fatalf("error = %v", err)
	}
}

func TestAssistantSousCommandeInconnue(t *testing.T) {
	configIsolee(t)

	if _, err := execution(t, "assistant", "inconnue"); err == nil {
		t.Fatal("an error is expected for an unknown subcommand")
	}
	if _, err := execution(t, "assistant"); err == nil {
		t.Fatal("an error is expected without a subcommand")
	}
}
