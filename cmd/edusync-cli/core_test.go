package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/estemobs/EduSync-AD/internal/config"
)

func ecrireCSV(t *testing.T, chemin string, lignes []string) {
	t.Helper()
	f, err := os.Create(chemin)
	if err != nil {
		t.Fatalf("CSV creation: %v", err)
	}
	defer f.Close()
	for _, ligne := range lignes {
		_, _ = f.WriteString(ligne + "\n")
	}
}

func TestUsersImportSimulate(t *testing.T) {
	chemin := filepath.Join(t.TempDir(), "users.csv")
	ecrireCSV(t, chemin, []string{
		"prenom;nom;classe;ou;email",
		"Léa;Martin;6e_A;;lea.martin@lycee.fr",
		"Jean;Durand;6e_A;;jean.durand@lycee.fr",
		"Léa;Martin;6e_A;;lea.martin@lycee.fr", // doublon
	})

	out, err := execution(t, "users", "import-simulate", "-f", chemin)
	if err != nil {
		t.Fatalf("users import-simulate: %v", err)
	}
	if !strings.Contains(out, "3 valid") {
		t.Errorf("expected 3 valid, output: %s", out)
	}
	if !strings.Contains(out, "lea.martin2") {
		t.Errorf("duplicate not resolved, output: %s", out)
	}
}

func TestUsersImportSimulateJSON(t *testing.T) {
	chemin := filepath.Join(t.TempDir(), "users.csv")
	ecrireCSV(t, chemin, []string{
		"prenom;nom;classe;ou;email",
		"Léa;Martin;6e_A;;lea.martin@lycee.fr",
	})

	out, err := execution(t, "users", "import-simulate", "-f", chemin, "--json")
	if err != nil {
		t.Fatalf("users import-simulate --json: %v", err)
	}
	var r resultatUsersImport
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, out)
	}
	if r.Total != 1 {
		t.Errorf("total = %d, expected 1", r.Total)
	}
	if r.Valides != 1 {
		t.Errorf("valid = %d, expected 1", r.Valides)
	}
	if r.Lignes[0].Identifiant == "" {
		t.Error("empty identifier")
	}
	if r.Lignes[0].Mail == "" {
		t.Error("empty mail")
	}
	if !strings.Contains(r.Lignes[0].OUCible, "OU=Eleves") {
		t.Errorf("ou_cible = %q", r.Lignes[0].OUCible)
	}
}

func TestUsersImportSimulateSansFichier(t *testing.T) {
	_, err := execution(t, "users", "import-simulate")
	if err == nil {
		t.Fatal("a missing subcommand must fail")
	}
	_, err = execution(t, "users", "import-simulate", "-f", "/inexistant.csv")
	if err == nil {
		t.Fatal("a missing file must fail")
	}
}

func TestPasswordSimulate(t *testing.T) {
	out, err := execution(t, "password", "simulate", "-n", "5", "--type", "eleve")
	if err != nil {
		t.Fatalf("password simulate: %v", err)
	}
	if !strings.Contains(out, "5 valid") {
		t.Errorf("expected 5 valid, output: %s", out)
	}
}

func TestPasswordSimulateJSON(t *testing.T) {
	out, err := execution(t, "password", "simulate", "-n", "2", "--type", "personnel", "--json")
	if err != nil {
		t.Fatalf("password simulate --json: %v", err)
	}
	var r resultatPasswordSim
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, out)
	}
	if r.Total != 2 {
		t.Errorf("total = %d, expected 2", r.Total)
	}
	if r.Politique != "personnel" {
		t.Errorf("policy = %q, expected personnel", r.Politique)
	}
	if r.Longueur != 12 {
		t.Errorf("length = %d, expected 12", r.Longueur)
	}
	for _, l := range r.Lignes {
		if l.MDP == "" {
			t.Error("empty password")
		}
		if len(l.MDP) < 12 {
			t.Errorf("password too short: %s", l.MDP)
		}
	}
}

func TestMigrationPlan(t *testing.T) {
	chemin := filepath.Join(t.TempDir(), "migration.csv")
	ecrireCSV(t, chemin, []string{
		"identifiant;ou_source;ou_cible",
		"l.martin;OU=6e,OU=Eleves,DC=X;OU=5e,OU=Eleves,DC=X",
		"j.durand;OU=5e,OU=Eleves,DC=X;OU=5e,OU=Eleves,DC=X",
		"sans.ou;;OU=5e,OU=Eleves,DC=X",
	})

	out, err := execution(t, "migration", "plan", "-f", chemin)
	if err != nil {
		t.Fatalf("migration plan: %v", err)
	}
	if !strings.Contains(out, "1 to move") {
		t.Errorf("expected 1 to move, output: %s", out)
	}
	if !strings.Contains(out, "2 unchanged") {
		t.Errorf("expected 2 unchanged, output: %s", out)
	}
}

func TestMigrationPlanJSON(t *testing.T) {
	chemin := filepath.Join(t.TempDir(), "migration.csv")
	ecrireCSV(t, chemin, []string{
		"identifiant;ou_source;ou_cible",
		"l.martin;OU=6e,OU=Eleves,DC=X;OU=5e,OU=Eleves,DC=X",
	})

	out, err := execution(t, "migration", "plan", "-f", chemin, "--json")
	if err != nil {
		t.Fatalf("migration plan --json: %v", err)
	}
	var r struct {
		Lignes []struct {
			Action string `json:"action"`
		} `json:"lignes"`
		WillMove int `json:"will_move"`
		WillSkip int `json:"will_skip"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, out)
	}
	if r.WillMove != 1 {
		t.Errorf("will_move = %d, expected 1", r.WillMove)
	}
	if r.WillSkip != 0 {
		t.Errorf("will_skip = %d, expected 0", r.WillSkip)
	}
	if len(r.Lignes) != 1 || r.Lignes[0].Action != "move" {
		t.Errorf("unexpected row: %+v", r.Lignes)
	}
}

func TestExportFields(t *testing.T) {
	out, err := execution(t, "export", "fields")
	if err != nil {
		t.Fatalf("export fields: %v", err)
	}
	if !strings.Contains(out, "sAMAccountName") {
		t.Error("sAMAccountName field missing")
	}
	if !strings.Contains(out, "L7160") || !strings.Contains(out, "L7163") {
		t.Error("label templates missing")
	}
}

func TestExportFieldsJSON(t *testing.T) {
	out, err := execution(t, "export", "fields")
	if err != nil {
		t.Fatalf("export fields: %v", err)
	}
	var r resultatExportFields
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, out)
	}
	if len(r.Champs) == 0 {
		t.Error("no fields returned")
	}
	if len(r.Templates) != 2 {
		t.Errorf("templates = %d, expected 2", len(r.Templates))
	}
	trouveSAM := false
	for _, c := range r.Champs {
		if c.Nom == "sAMAccountName" {
			trouveSAM = true
		}
	}
	if !trouveSAM {
		t.Error("sAMAccountName field is missing")
	}
}

// The simulation follows the same OU rules as the import of the application.
func TestUsersImportSimulateTargetOU(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("AppData", dir)
	path, err := config.DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultAppConfig()
	cfg.OUParenteClasses = "OU=Classes"
	if err := config.Save(cfg, path); err != nil {
		t.Fatal(err)
	}
	csv := filepath.Join(dir, "users.csv")
	ecrireCSV(t, csv, []string{"prenom;nom;classe;ou", "Léa;Martin;7A;", "Jean;Durand;7A;Staff", "Ana;Roy;;"})
	out, err := execution(t, "users", "import-simulate", "-f", csv, "--domain", "School.example", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var r resultatUsersImport
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	const base = "DC=School,DC=example"
	for i, want := range []string{"OU=7A,OU=Classes," + base, "OU=Staff," + base, "OU=Eleves," + base} {
		if r.Lignes[i].OUCible != want {
			t.Errorf("row %d: target OU = %q, want %q", i, r.Lignes[i].OUCible, want)
		}
	}
	if !strings.HasSuffix(r.Lignes[0].Mail, "@school.example") {
		t.Errorf("mail = %q", r.Lignes[0].Mail)
	}
}
