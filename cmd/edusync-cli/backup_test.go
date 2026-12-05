package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// dossiersBackup prépare des dossiers config/données isolés avec un fichier
// de modèle connu, pour vérifier qu'il traverse sauvegarde et restauration.
func dossiersBackup(t *testing.T) (configDir, dataDir, sortie string) {
	t.Helper()
	racine := t.TempDir()
	configDir = filepath.Join(racine, "config")
	dataDir = filepath.Join(racine, "data")
	sortie = filepath.Join(racine, "out")
	for _, d := range []string{configDir, dataDir, sortie} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	cfg := `{"serveur_ad": "dc01.lycee.local", "domaine": "lycee.local"}`
	if err := os.WriteFile(filepath.Join(configDir, "config.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	return configDir, dataDir, sortie
}

func creerArchive(t *testing.T, extra ...string) string {
	t.Helper()
	configDir, dataDir, sortie := dossiersBackup(t)
	args := append([]string{"backup", "create", "--config-dir", configDir, "--data-dir", dataDir,
		"--out", sortie, "--json"}, extra...)
	out, err := execution(t, args...)
	if err != nil {
		t.Fatalf("create: %v\n%s", err, out)
	}
	var res struct {
		ArchiveChemin string
		NbFichiers    int
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("JSON: %v\n%s", err, out)
	}
	if res.NbFichiers == 0 || !strings.HasPrefix(res.ArchiveChemin, sortie) {
		t.Fatalf("archive inattendue: %+v", res)
	}
	if _, err := os.Stat(res.ArchiveChemin); err != nil {
		t.Fatalf("archive absente: %v", err)
	}
	return res.ArchiveChemin
}

func TestBackupCreateVerifyRestore(t *testing.T) {
	archive := creerArchive(t, "--password", "Sauvegarde#2026")

	if _, err := execution(t, "backup", "verify", archive, "--password", "Sauvegarde#2026"); err != nil {
		t.Fatalf("verify: %v", err)
	}
	if _, err := execution(t, "backup", "verify", archive, "--password", "mauvais"); err == nil {
		t.Fatal("verify doit échouer avec un mauvais mot de passe")
	}

	dest := t.TempDir()
	if out, err := execution(t, "backup", "restore", archive, "--password", "Sauvegarde#2026",
		"--dest", dest, "--migrate=false"); err != nil {
		t.Fatalf("restore: %v\n%s", err, out)
	}
	var trouve bool
	_ = filepath.WalkDir(dest, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && d.Name() == "config.json" {
			contenu, _ := os.ReadFile(p)
			trouve = strings.Contains(string(contenu), "dc01.lycee.local")
		}
		return nil
	})
	if !trouve {
		t.Error("config.json restauré introuvable ou incomplet")
	}
}

func TestBackupRestoreNativeNeedsConfirmation(t *testing.T) {
	_, err := execution(t, "backup", "restore", "archive.zip")
	if err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("restauration native sans --yes doit être refusée, err = %v", err)
	}
}

func TestBackupRejectsUnknownSection(t *testing.T) {
	if _, err := execution(t, "backup", "create", "--exclude", "photos"); err == nil {
		t.Fatal("section inconnue acceptée")
	}
}
