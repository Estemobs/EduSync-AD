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

// CheminPreparationRestauration is where a restore is extracted before it is
// complete; it only becomes the staging folder through an atomic rename, so
// an interrupted extraction is never applied.
func CheminPreparationRestauration(repertoireDonnees string) string {
	return CheminRestaurationEnAttente(repertoireDonnees) + ".tmp"
}

// PublierRestauration atomically replaces any pending restore with a
// completely extracted one.
func PublierRestauration(repertoireDonnees string) error {
	staging := CheminRestaurationEnAttente(repertoireDonnees)
	if err := os.RemoveAll(staging); err != nil {
		return err
	}
	return os.Rename(CheminPreparationRestauration(repertoireDonnees), staging)
}

// NomErreurRestauration is written in the staging folder when applying fails,
// so the UI can show why the restore is still pending.
const NomErreurRestauration = "erreur.txt"

// AppliquerRestaurationEnAttente moves a staged restore (staging/config and
// staging/data, as written by RestorerDansNouvelleMachine) into the live
// folders, config first then data, and removes the staging folder. The
// journal goes to cheminJournal when it is set (custom audit path). Every
// replaced file is first copied aside; if any step fails, the files already
// replaced are put back, the error is recorded in staging/erreur.txt and the
// staging folder is kept. With nothing staged it returns (nil, nil).
func AppliquerRestaurationEnAttente(repertoireConfig, repertoireDonnees, cheminJournal string) ([]string, error) {
	staging := CheminRestaurationEnAttente(repertoireDonnees)
	// Leftovers: an extraction that never completed, an applied folder that
	// could not be deleted last time.
	_ = os.RemoveAll(CheminPreparationRestauration(repertoireDonnees))
	_ = os.RemoveAll(staging + ".applique")
	if _, err := os.Stat(staging); os.IsNotExist(err) {
		return nil, nil
	}
	type remplacement struct{ source, dest, nom string }
	var plan []remplacement
	for _, racine := range []struct{ nom, cible string }{{"config", repertoireConfig}, {"data", repertoireDonnees}} {
		source := filepath.Join(staging, racine.nom)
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
			dest := filepath.Join(racine.cible, rel)
			if racine.nom == "data" && rel == NomJournal && cheminJournal != "" {
				dest = cheminJournal
			}
			plan = append(plan, remplacement{chemin, dest, filepath.Join(racine.nom, rel)})
			return nil
		})
		if err != nil {
			return nil, noterErreurRestauration(staging, err)
		}
	}

	// Keep the originals aside so a failure part-way can be rolled back.
	originaux := filepath.Join(staging, ".originaux")
	type sauvegarde struct{ dest, copie string }
	var faits []sauvegarde
	retablir := func() {
		for i := len(faits) - 1; i >= 0; i-- {
			if faits[i].copie == "" {
				_ = os.Remove(faits[i].dest)
			} else {
				_ = copierFichier(faits[i].copie, faits[i].dest)
			}
		}
	}
	var appliques []string
	for i, r := range plan {
		copie := ""
		if _, err := os.Stat(r.dest); err == nil {
			copie = filepath.Join(originaux, fmt.Sprintf("%04d", i))
			if err := copierFichier(r.dest, copie); err != nil {
				retablir()
				return nil, noterErreurRestauration(staging, fmt.Errorf("copie de %s: %w", r.nom, err))
			}
		}
		if err := copierFichier(r.source, r.dest); err != nil {
			retablir()
			return nil, noterErreurRestauration(staging, fmt.Errorf("restauration de %s: %w", r.nom, err))
		}
		faits = append(faits, sauvegarde{r.dest, copie})
		appliques = append(appliques, r.nom)
	}
	// A stale WAL of a replaced database would be replayed onto the restored
	// one and corrupt it.
	for _, r := range plan {
		for _, suffixe := range []string{"-wal", "-shm"} {
			_ = os.Remove(r.dest + suffixe)
		}
	}
	// Mark as applied with an atomic rename, so it is never replayed; the
	// deletion itself is best effort (retried at the next start).
	applique := staging + ".applique"
	if err := os.Rename(staging, applique); err != nil {
		_ = os.RemoveAll(staging)
	}
	_ = os.RemoveAll(applique)
	return appliques, nil
}

func noterErreurRestauration(staging string, err error) error {
	_ = os.WriteFile(filepath.Join(staging, NomErreurRestauration), []byte(err.Error()), 0o600)
	return err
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
