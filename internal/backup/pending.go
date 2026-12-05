package backup

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// NomRestaurationEnAttente is the folder, inside the data folder, where the
// UI stages a restore. It is applied at the next start, before the journal
// and the vault are opened, so live SQLite files are never overwritten.
const NomRestaurationEnAttente = "restauration_en_attente"

// CheminRestaurationEnAttente returns the staging folder for a data folder.
func CheminRestaurationEnAttente(repertoireDonnees string) string {
	return filepath.Join(repertoireDonnees, NomRestaurationEnAttente)
}

// AppliquerRestaurationEnAttente moves a staged restore (staging/config and
// staging/data, as written by RestorerDansNouvelleMachine) into the live
// folders, then removes the staging folder. It returns the files applied; with
// nothing staged it returns (nil, nil). On error the staging folder is kept.
func AppliquerRestaurationEnAttente(repertoireConfig, repertoireDonnees string) ([]string, error) {
	staging := CheminRestaurationEnAttente(repertoireDonnees)
	if _, err := os.Stat(staging); os.IsNotExist(err) {
		return nil, nil
	}
	var appliques []string
	for racine, cible := range map[string]string{"config": repertoireConfig, "data": repertoireDonnees} {
		source := filepath.Join(staging, racine)
		err := filepath.WalkDir(source, func(chemin string, d os.DirEntry, err error) error {
			if err != nil {
				if os.IsNotExist(err) && chemin == source {
					return filepath.SkipDir
				}
				return err
			}
			if d.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(source, chemin)
			if err != nil {
				return err
			}
			dest := filepath.Join(cible, rel)
			if err := copierFichier(chemin, dest); err != nil {
				return fmt.Errorf("restauration de %s: %w", rel, err)
			}
			// A stale WAL of the replaced database would be replayed onto
			// the restored one and corrupt it.
			for _, suffixe := range []string{"-wal", "-shm"} {
				_ = os.Remove(dest + suffixe)
			}
			appliques = append(appliques, filepath.Join(racine, rel))
			return nil
		})
		if err != nil {
			return appliques, err
		}
	}
	if err := os.RemoveAll(staging); err != nil {
		return appliques, fmt.Errorf("suppression de %s: %w", staging, err)
	}
	return appliques, nil
}

// copierFichier writes src to dest atomically (temp file + rename), 0600.
func copierFichier(src, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return err
	}
	entree, err := os.Open(src)
	if err != nil {
		return err
	}
	defer entree.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".restauration-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, entree); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dest)
}
