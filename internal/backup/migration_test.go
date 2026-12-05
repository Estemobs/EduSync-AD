package backup

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func ecrireJSONTest(t *testing.T, chemin string, valeur any) {
	t.Helper()
	data, _ := json.Marshal(valeur)
	if err := os.WriteFile(chemin, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// donneesV1 builds a version-1 (old Python) data set: single identifier
// format, journal without audit columns, vault with mixed-case duplicates.
func donneesV1(t *testing.T) (configDir, dataDir string) {
	t.Helper()
	racine := t.TempDir()
	configDir, dataDir = filepath.Join(racine, "config"), filepath.Join(racine, "data")
	for _, d := range []string{configDir, dataDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	ecrireJSONTest(t, filepath.Join(configDir, NomConfig), map[string]any{
		"domaine": "lycee.local", "identifiant_format": "prenom.nom",
	})

	journal, err := sql.Open("sqlite", "file:"+filepath.Join(dataDir, NomJournal))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := journal.Exec(`CREATE TABLE actions (id INTEGER PRIMARY KEY, timestamp TEXT, action_type TEXT);
		INSERT INTO actions (timestamp, action_type) VALUES ('2025-01-01', 'creation');
		CREATE TABLE pending_deletions (id INTEGER PRIMARY KEY, sam TEXT);`); err != nil {
		t.Fatal(err)
	}
	journal.Close()

	coffre, err := sql.Open("sqlite", "file:"+filepath.Join(dataDir, NomCoffre))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := coffre.Exec(`CREATE TABLE mots_de_passe (sam TEXT PRIMARY KEY, secret TEXT NOT NULL, horodatage TEXT NOT NULL);
		INSERT INTO mots_de_passe VALUES ('Thomas.Martin', 'ancien', '2025-01-01');
		INSERT INTO mots_de_passe VALUES ('thomas.martin', 'recent', '2025-02-01');
		INSERT INTO mots_de_passe VALUES ('Lea.Durand', 'x', '2025-01-01');`); err != nil {
		t.Fatal(err)
	}
	coffre.Close()
	return configDir, dataDir
}

func TestMigrerDonneesV1VersCourante(t *testing.T) {
	configDir, dataDir := donneesV1(t)

	res, err := MigrerDonneesVnVn1(configDir, dataDir)
	if err != nil {
		t.Fatalf("migration: %v (%+v)", err, res)
	}
	if !res.Reussite || res.VersionArrivee != DataVersionCurrent {
		t.Fatalf("résultat: %+v", res)
	}

	// 0001: identifier format split.
	var cfg map[string]any
	data, _ := os.ReadFile(filepath.Join(configDir, NomConfig))
	_ = json.Unmarshal(data, &cfg)
	if cfg["identifiant_format_eleve"] != "prenom.nom" || cfg["identifiant_format_personnel"] != "prenom.nom" {
		t.Errorf("config migrée: %v", cfg)
	}
	if _, reste := cfg["identifiant_format"]; reste {
		t.Error("ancien champ identifiant_format conservé")
	}

	// 0002: audit columns added, rows kept.
	journal, _ := sql.Open("sqlite", "file:"+filepath.Join(dataDir, NomJournal))
	defer journal.Close()
	var n int
	if err := journal.QueryRow("SELECT COUNT(*) FROM actions WHERE utilisateur IS NULL AND domaine IS NULL").Scan(&n); err != nil || n != 1 {
		t.Errorf("colonnes du journal: n=%d err=%v", n, err)
	}
	if err := journal.QueryRow("SELECT COUNT(delai_jours) FROM pending_deletions").Scan(&n); err != nil {
		t.Errorf("delai_jours absent: %v", err)
	}

	// 0003: vault lower-cased, latest duplicate wins, nothing lost.
	coffre, _ := sql.Open("sqlite", "file:"+filepath.Join(dataDir, NomCoffre))
	defer coffre.Close()
	secrets := map[string]string{}
	rows, err := coffre.Query("SELECT sam, secret FROM mots_de_passe")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var sam, secret string
		_ = rows.Scan(&sam, &secret)
		secrets[sam] = secret
	}
	rows.Close()
	if len(secrets) != 2 || secrets["thomas.martin"] != "recent" || secrets["lea.durand"] != "x" {
		t.Errorf("coffre migré: %v", secrets)
	}

	// Registry recorded, second run is a no-op.
	if v, _ := DetecterVersionDonnees(RegistrePath(dataDir)); v != DataVersionCurrent {
		t.Errorf("version du registre = %d", v)
	}
	res2, err := MigrerDonneesVnVn1(configDir, dataDir)
	if err != nil || !res2.DejaMigre {
		t.Errorf("deuxième passage: %+v %v", res2, err)
	}
}

func TestPlusRecentAcrossFormats(t *testing.T) {
	// Python isoformat (space) vs Go RFC3339 ('T', 'Z'): compare instants, not text.
	if !plusRecent("2025-02-01 10:00:00", 1, "2025-02-01T09:00:00Z", 2) {
		t.Error("10:00 doit être plus récent que 09:00 malgré le format")
	}
	if plusRecent("illisible", 1, "2025-01-01", 2) {
		t.Error("format illisible : la ligne la plus récente (rowid) doit gagner")
	}
}
