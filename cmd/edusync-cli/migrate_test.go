package main

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/estemobs/EduSync-AD/internal/backup"
	"github.com/estemobs/EduSync-AD/internal/vault"
)

// donneesPython builds a data set as left by the Python version 1.x:
// old single identifier format, journal without audit columns, vault
// with a mixed-case account.
func donneesPython(t *testing.T) (configDir, dataDir string) {
	t.Helper()
	racine := t.TempDir()
	configDir, dataDir = filepath.Join(racine, "config"), filepath.Join(racine, "data")
	for _, d := range []string{configDir, dataDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := os.ReadFile("../../internal/config/testdata/config_python.json")
	if err != nil {
		t.Fatal(err)
	}
	var champs map[string]any
	if err := json.Unmarshal(cfg, &champs); err != nil {
		t.Fatal(err)
	}
	delete(champs, "identifiant_format_eleve")
	delete(champs, "identifiant_format_personnel")
	champs["identifiant_format"] = "p.nom"
	cfg, _ = json.Marshal(champs)
	if err := os.WriteFile(filepath.Join(configDir, backup.NomConfig), cfg, 0o600); err != nil {
		t.Fatal(err)
	}

	cle := filepath.Join(configDir, backup.NomCle)
	v, err := vault.New(filepath.Join(dataDir, backup.NomCoffre), cle)
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Store("eleve1", "Secret1!"); err != nil {
		t.Fatal(err)
	}
	_ = v.Close()
	coffre, _ := sql.Open("sqlite", "file:"+filepath.Join(dataDir, backup.NomCoffre))
	if _, err := coffre.Exec(`UPDATE mots_de_passe SET sam = 'Eleve1'`); err != nil {
		t.Fatal(err)
	}
	coffre.Close()

	journal, _ := sql.Open("sqlite", "file:"+filepath.Join(dataDir, backup.NomJournal))
	if _, err := journal.Exec(`CREATE TABLE actions (id INTEGER PRIMARY KEY, timestamp TEXT, action_type TEXT);
		INSERT INTO actions (timestamp, action_type) VALUES ('2025-01-01', 'creation');
		CREATE TABLE pending_deletions (id INTEGER PRIMARY KEY, sam TEXT);`); err != nil {
		t.Fatal(err)
	}
	journal.Close()
	return configDir, dataDir
}

func lireTout(t *testing.T, dossiers ...string) map[string]string {
	t.Helper()
	etat := map[string]string{}
	for _, d := range dossiers {
		_ = filepath.WalkDir(d, func(p string, e os.DirEntry, err error) error {
			if err == nil && !e.IsDir() {
				data, _ := os.ReadFile(p)
				etat[p] = string(data)
			}
			return nil
		})
	}
	return etat
}

func TestMigrateDryRunChangesNothing(t *testing.T) {
	configDir, dataDir := donneesPython(t)
	avant := lireTout(t, configDir, dataDir)

	out, err := execution(t, "migrate", "--from-python", "--config-dir", configDir, "--data-dir", dataDir, "--dry-run", "--json")
	if err != nil {
		t.Fatalf("dry-run: %v\n%s", err, out)
	}
	var r rapportMigration
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("JSON: %v\n%s", err, out)
	}
	if !r.Simulation || r.Migrations == nil || len(r.Migrations.MigrationsEnAttente) != 3 {
		t.Errorf("rapport: %+v", r.Migrations)
	}
	if r.Validation["coffre"] != "ok (1 entrée(s))" || !strings.HasPrefix(r.Validation["journal"], "ok") {
		t.Errorf("validation: %v", r.Validation)
	}
	apres := lireTout(t, configDir, dataDir)
	if len(apres) != len(avant) {
		t.Fatalf("fichiers créés en simulation: %d → %d", len(avant), len(apres))
	}
	for p, contenu := range avant {
		if apres[p] != contenu {
			t.Errorf("%s modifié en simulation", p)
		}
	}
}

func TestMigrateFromPython(t *testing.T) {
	configDir, dataDir := donneesPython(t)

	out, err := execution(t, "migrate", "--from-python", "--config-dir", configDir, "--data-dir", dataDir, "--json")
	if err != nil {
		t.Fatalf("migrate: %v\n%s", err, out)
	}
	var r rapportMigration
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("JSON: %v\n%s", err, out)
	}
	if r.Sauvegarde == "" {
		t.Fatal("pas de sauvegarde de sécurité")
	}
	if res := backup.VerifierIntegriteBackup(r.Sauvegarde, "", filepath.Join(configDir, backup.NomCle)); res["valide"] != true {
		t.Errorf("sauvegarde de sécurité invalide: %v", res)
	}
	if !r.Migrations.Reussite || r.Migrations.VersionArrivee != backup.DataVersionCurrent {
		t.Errorf("migrations: %+v", r.Migrations)
	}

	// The migrated vault is readable by the Go code under the lower-case name.
	v, err := vault.New(filepath.Join(dataDir, backup.NomCoffre), filepath.Join(configDir, backup.NomCle))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if mdp, ok := v.Get("eleve1"); !ok || mdp != "Secret1!" {
		t.Errorf("coffre migré: %q %v", mdp, ok)
	}

	// Settings: split identifier format, other Python fields kept.
	var cfg map[string]any
	data, _ := os.ReadFile(filepath.Join(configDir, backup.NomConfig))
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg["identifiant_format_eleve"] != "p.nom" || cfg["domaine_mail"] != "lycee-example.fr" {
		t.Errorf("config migrée: %v", cfg)
	}

	// Second run: nothing left to migrate.
	out, err = execution(t, "migrate", "--from-python", "--config-dir", configDir, "--data-dir", dataDir, "--json")
	if err != nil {
		t.Fatalf("deuxième passage: %v", err)
	}
	_ = json.Unmarshal([]byte(out), &r)
	if !r.Migrations.DejaMigre {
		t.Errorf("deuxième passage: %+v", r.Migrations)
	}
	if archives, _ := filepath.Glob(filepath.Join(dataDir, "sauvegardes", "*")); len(archives) != 1 {
		t.Errorf("le deuxième passage ne doit pas refaire de sauvegarde : %v", archives)
	}
}

func TestMigrateRefusesInvalidDataWithoutWriting(t *testing.T) {
	configDir, dataDir := donneesPython(t)
	if err := os.WriteFile(filepath.Join(configDir, backup.NomCle), []byte("trop court"), 0o600); err != nil {
		t.Fatal(err)
	}
	avant := lireTout(t, configDir, dataDir)
	if _, err := execution(t, "migrate", "--from-python", "--config-dir", configDir, "--data-dir", dataDir); err == nil {
		t.Fatal("clé invalide acceptée")
	}
	if apres := lireTout(t, configDir, dataDir); len(apres) != len(avant) {
		t.Errorf("fichiers écrits malgré l'échec de validation")
	}
}

func TestMigrateNeedsSource(t *testing.T) {
	if _, err := execution(t, "migrate"); err == nil {
		t.Fatal("--from-python obligatoire")
	}
}

func TestMigrateRefusesNewerDataVersion(t *testing.T) {
	configDir, dataDir := donneesPython(t)
	reg := `{"format": "edusync-migrations", "version": 99, "historique": []}`
	if err := os.WriteFile(backup.RegistrePath(dataDir), []byte(reg), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--dry-run"}, {}} {
		base := []string{"migrate", "--from-python", "--config-dir", configDir, "--data-dir", dataDir}
		if _, err := execution(t, append(base, args...)...); err == nil {
			t.Errorf("version 99 acceptée (%v)", args)
		}
	}
	if archives, _ := filepath.Glob(filepath.Join(dataDir, "sauvegardes", "*")); len(archives) != 0 {
		t.Errorf("sauvegarde créée malgré le refus : %v", archives)
	}
}

func TestMigrateKeepsUnknownNestedFields(t *testing.T) {
	configDir, dataDir := donneesPython(t)
	chemin := filepath.Join(configDir, backup.NomConfig)
	var cfg map[string]any
	data, _ := os.ReadFile(chemin)
	_ = json.Unmarshal(data, &cfg)
	politique := cfg["politique_mdp_eleve"].(map[string]any)
	politique["option_python_seulement"] = 3
	data, _ = json.Marshal(cfg)
	if err := os.WriteFile(chemin, data, 0o600); err != nil {
		t.Fatal(err)
	}

	out, err := execution(t, "migrate", "--from-python", "--config-dir", configDir, "--data-dir", dataDir, "--json")
	if err != nil {
		t.Fatalf("migrate: %v\n%s", err, out)
	}
	var r rapportMigration
	_ = json.Unmarshal([]byte(out), &r)
	if r.ConfigReecrite {
		t.Error("configuration réécrite alors qu'un champ imbriqué serait perdu")
	}
	if len(r.ChampsNonReconnus) != 1 || r.ChampsNonReconnus[0] != "politique_mdp_eleve.option_python_seulement" {
		t.Errorf("champs non reconnus : %v", r.ChampsNonReconnus)
	}
	data, _ = os.ReadFile(chemin)
	if !strings.Contains(string(data), "option_python_seulement") {
		t.Error("champ Python perdu")
	}
}
