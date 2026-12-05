package backup

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAppliquerRestaurationEnAttente(t *testing.T) {
	racine := t.TempDir()
	configDir, dataDir := filepath.Join(racine, "config"), filepath.Join(racine, "data")
	staging := CheminRestaurationEnAttente(dataDir)
	ecrire := func(chemin, contenu string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(chemin), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(chemin, []byte(contenu), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ecrire(filepath.Join(configDir, "config.json"), "actuelle")
	ecrire(filepath.Join(dataDir, "journal.db"), "ancien")
	ecrire(filepath.Join(dataDir, "journal.db-wal"), "wal périmé")
	ecrire(filepath.Join(staging, "config", "config.json"), "restaurée")
	ecrire(filepath.Join(staging, "data", "journal.db"), "nouveau")
	ecrire(filepath.Join(staging, "data", "modeles", "a.json"), "{}")

	appliques, err := AppliquerRestaurationEnAttente(configDir, dataDir)
	if err != nil {
		t.Fatalf("application: %v", err)
	}
	if len(appliques) != 3 {
		t.Errorf("fichiers appliqués: %v", appliques)
	}
	for chemin, attendu := range map[string]string{
		filepath.Join(configDir, "config.json"):     "restaurée",
		filepath.Join(dataDir, "journal.db"):        "nouveau",
		filepath.Join(dataDir, "modeles", "a.json"): "{}",
	} {
		if got, _ := os.ReadFile(chemin); string(got) != attendu {
			t.Errorf("%s = %q, attendu %q", chemin, got, attendu)
		}
	}
	if _, err := os.Stat(filepath.Join(dataDir, "journal.db-wal")); !os.IsNotExist(err) {
		t.Error("le WAL périmé doit être supprimé")
	}
	if _, err := os.Stat(staging); !os.IsNotExist(err) {
		t.Error("le dossier d'attente doit être supprimé")
	}

	// Nothing staged: no-op.
	if appliques, err := AppliquerRestaurationEnAttente(configDir, dataDir); err != nil || appliques != nil {
		t.Errorf("sans attente: %v %v", appliques, err)
	}
}
