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

	appliques, err := AppliquerRestaurationEnAttente(configDir, dataDir, "")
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
	if appliques, err := AppliquerRestaurationEnAttente(configDir, dataDir, ""); err != nil || appliques != nil {
		t.Errorf("sans attente: %v %v", appliques, err)
	}
}

func TestAppliquerRestaurationRollsBackOnFailure(t *testing.T) {
	racine := t.TempDir()
	configDir, dataDir := filepath.Join(racine, "config"), filepath.Join(racine, "data")
	staging := CheminRestaurationEnAttente(dataDir)
	for chemin, contenu := range map[string]string{
		filepath.Join(configDir, "config.json"):             "actuelle",
		filepath.Join(staging, "config", "config.json"):     "restaurée",
		filepath.Join(staging, "data", "modeles", "a.json"): "{}",
	} {
		if err := os.MkdirAll(filepath.Dir(chemin), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(chemin, []byte(contenu), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// A file where the "modeles" folder should go makes the data step fail
	// after config.json was already replaced.
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "modeles"), []byte("bloque"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := AppliquerRestaurationEnAttente(configDir, dataDir, ""); err == nil {
		t.Fatal("une erreur est attendue")
	}
	if got, _ := os.ReadFile(filepath.Join(configDir, "config.json")); string(got) != "actuelle" {
		t.Errorf("config.json non rétablie : %q", got)
	}
	if _, err := os.Stat(filepath.Join(staging, NomErreurRestauration)); err != nil {
		t.Errorf("erreur non consignée : %v", err)
	}
}

func TestAppliquerRestaurationCustomJournalPath(t *testing.T) {
	racine := t.TempDir()
	dataDir := filepath.Join(racine, "data")
	journal := filepath.Join(racine, "ailleurs", "journal.db")
	src := filepath.Join(CheminRestaurationEnAttente(dataDir), "data", NomJournal)
	if err := os.MkdirAll(filepath.Dir(src), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("restauré"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := AppliquerRestaurationEnAttente(filepath.Join(racine, "config"), dataDir, journal); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(journal); string(got) != "restauré" {
		t.Errorf("journal personnalisé = %q", got)
	}
}

func TestPreparationIncompleteIsNeverApplied(t *testing.T) {
	racine := t.TempDir()
	configDir, dataDir := filepath.Join(racine, "config"), filepath.Join(racine, "data")
	partiel := filepath.Join(CheminPreparationRestauration(dataDir), "config", "config.json")
	if err := os.MkdirAll(filepath.Dir(partiel), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(partiel, []byte("partiel"), 0o600); err != nil {
		t.Fatal(err)
	}
	appliques, err := AppliquerRestaurationEnAttente(configDir, dataDir, "")
	if err != nil || appliques != nil {
		t.Fatalf("préparation incomplète appliquée: %v %v", appliques, err)
	}
	if _, err := os.Stat(filepath.Join(configDir, "config.json")); !os.IsNotExist(err) {
		t.Error("fichier d'une préparation incomplète copié")
	}
	if _, err := os.Stat(CheminPreparationRestauration(dataDir)); !os.IsNotExist(err) {
		t.Error("préparation incomplète non purgée")
	}
}

func TestPublierRestaurationReplacesPending(t *testing.T) {
	dataDir := t.TempDir()
	ancien := filepath.Join(CheminRestaurationEnAttente(dataDir), "config", "a")
	nouveau := filepath.Join(CheminPreparationRestauration(dataDir), "config", "b")
	for _, f := range []string{ancien, nouveau} {
		if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := PublierRestauration(dataDir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(CheminRestaurationEnAttente(dataDir), "config", "b")); err != nil {
		t.Error("nouvelle restauration non publiée")
	}
	if _, err := os.Stat(ancien); !os.IsNotExist(err) {
		t.Error("ancienne restauration conservée")
	}
}
