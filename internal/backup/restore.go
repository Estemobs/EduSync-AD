// Package backup implements the restore of an EduSync AD backup.
package backup

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"

	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/estemobs/EduSync-AD/internal/models"
)

// OptionsRestore configures the restore.
type OptionsRestore struct {
	CheminArchive       string
	MotDePasse          string
	CheminDestination   string // "" = native folders
	KeyPath             string
	AppliquerMigrations bool
	Progress            func(int, int) // callback progression
}

// ResultatRestore holds the result of the restore.
type ResultatRestore struct {
	Reussite         bool
	ElementsRestores []string
	Erreurs          []string
	Avertissements   []string
	Destination      string
	Integrite        map[string]any
	NbFichiers       int
	VersionDonnees   *int
	Migrations       *MigrationResult
}

// RestorerDansNouvelleMachine restores a backup.
func RestorerDansNouvelleMachine(ctx context.Context, opts OptionsRestore) (*ResultatRestore, error) {
	resultat := &ResultatRestore{
		Destination: func() string {
			if opts.CheminDestination != "" {
				return opts.CheminDestination
			}
			return "natif"
		}(),
		Integrite: map[string]any{
			"valide":       false,
			"verification": "aucune",
			"details":      []string{},
		},
	}

	// 1. Check the archive
	archive := opts.CheminArchive
	if _, err := os.Stat(archive); err != nil {
		resultat.Erreurs = append(resultat.Erreurs, fmt.Sprintf("Archive not found: %s", archive))
		return resultat, nil
	}

	// 2. Read / decrypt
	octetsZIP, err := OuvrirArchive(archive, opts.MotDePasse, opts.KeyPath)
	if err != nil {
		resultat.Erreurs = append(resultat.Erreurs, err.Error())
		resultat.Integrite = map[string]any{
			"valide":       false,
			"verification": "aucune",
			"details":      []string{err.Error()},
		}
		return resultat, nil
	}

	// 3. Full integrity
	details := VerifierManifeste(octetsZIP)
	if len(details) > 0 {
		resultat.Erreurs = append(resultat.Erreurs, "Archive refused — integrity not verified: "+strings.Join(details, " ; "))
		resultat.Integrite = map[string]any{
			"valide":       false,
			"verification": "complète",
			"details":      details,
		}
		return resultat, nil
	}
	resultat.Integrite = map[string]any{
		"valide":       true,
		"verification": "complète",
		"details":      []string{},
	}

	manifeste, err := LireManifeste(octetsZIP)
	if err != nil {
		resultat.Erreurs = append(resultat.Erreurs, fmt.Sprintf("Unreadable manifest: %v", err))
		return resultat, nil
	}

	// 4. Racines de destination
	var racineConfig, racineDonnees string
	var avertissementsRacines []string
	if opts.CheminDestination != "" {
		base := opts.CheminDestination
		racineConfig = filepath.Join(base, "config")
		racineDonnees = filepath.Join(base, "data")
	} else {
		var err error
		racineConfig, err = config.ConfigDir()
		if err != nil {
			resultat.Erreurs = append(resultat.Erreurs, fmt.Sprintf("Native config directory: %v", err))
			return resultat, nil
		}
		racineDonnees, err = config.DataDir()
		if err != nil {
			resultat.Erreurs = append(resultat.Erreurs, fmt.Sprintf("Native data directory: %v", err))
			return resultat, nil
		}
		avertissementsRacines = []string{
			"Destination not given: restoring to the native directories of the application (current configuration and data overwritten).",
		}
	}
	resultat.Avertissements = append(resultat.Avertissements, avertissementsRacines...)

	// 5. Version compatibility
	if !verifierVersions(manifeste, racineDonnees, &resultat.Erreurs) {
		return resultat, nil
	}

	// 6. Extraction
	entries := extraireEntrees(manifeste)
	racines := map[string]string{"config": racineConfig, "data": racineDonnees}

	zr, err := zip.NewReader(bytes.NewReader(octetsZIP), int64(len(octetsZIP)))
	if err != nil {
		resultat.Erreurs = append(resultat.Erreurs, fmt.Sprintf("unreadable ZIP: %v", err))
		return resultat, nil
	}

	files := make(map[string]*zip.File)
	for _, f := range zr.File {
		files[f.Name] = f
	}

	if opts.Progress != nil {
		opts.Progress(0, len(entries))
	}

	for i, entree := range entries {
		select {
		case <-ctx.Done():
			return resultat, ctx.Err()
		default:
		}

		base := racines[entree.Racine]
		if base == "" {
			resultat.Erreurs = append(resultat.Erreurs, fmt.Sprintf("Unknown root: %s", entree.Racine))
			continue
		}

		cible := filepath.Join(base, entree.Relatif)
		// Double garde anti zip-slip
		if !strings.HasPrefix(filepath.Clean(cible), filepath.Clean(base)+string(os.PathSeparator)) && cible != base {
			resultat.Erreurs = append(resultat.Erreurs, fmt.Sprintf("Path outside the destination refused: %s", entree.Relatif))
			continue
		}

		zf, ok := files[entree.Chemin]
		if !ok {
			resultat.Erreurs = append(resultat.Erreurs, fmt.Sprintf("File missing from the ZIP: %s", entree.Chemin))
			continue
		}

		rc, err := zf.Open()
		if err != nil {
			resultat.Erreurs = append(resultat.Erreurs, fmt.Sprintf("Opening %s: %v", entree.Chemin, err))
			continue
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			resultat.Erreurs = append(resultat.Erreurs, fmt.Sprintf("Reading %s: %v", entree.Chemin, err))
			continue
		}

		if err := os.MkdirAll(filepath.Dir(cible), 0o700); err != nil {
			resultat.Erreurs = append(resultat.Erreurs, fmt.Sprintf("Creating the folder %s: %v", filepath.Dir(cible), err))
			continue
		}

		// 0600 permissions for secret.key
		perm := os.FileMode(0o600)
		if err := os.WriteFile(cible, data, perm); err != nil {
			resultat.Erreurs = append(resultat.Erreurs, fmt.Sprintf("Writing %s: %v", entree.Relatif, err))
			continue
		}

		resultat.ElementsRestores = append(resultat.ElementsRestores, entree.Racine+"/"+entree.Relatif)
		resultat.NbFichiers++

		if opts.Progress != nil {
			opts.Progress(i+1, len(entries))
		}
	}

	// 7. Avertissements post-restauration
	alerter(racineConfig, entries, &resultat.Avertissements)

	// 8. Migration of the legacy data
	if opts.AppliquerMigrations && len(resultat.Erreurs) == 0 {
		migrations, err := MigrerDonneesVnVn1(racineConfig, racineDonnees)
		if err != nil {
			resultat.Erreurs = append(resultat.Erreurs, fmt.Sprintf("Cannot migrate: %v", err))
		} else {
			resultat.Migrations = migrations
			if !migrations.Reussite {
				resultat.Erreurs = append(resultat.Erreurs, "Migration failed: "+strings.Join(migrations.Erreurs, " ; "))
			}
		}
	}

	resultat.VersionDonnees = manifeste.VersionDonnees
	resultat.Reussite = len(resultat.Erreurs) == 0
	return resultat, nil
}

// extraireEntrees flattens the sections of the manifest.
func extraireEntrees(mf *Manifeste) []EntreeManifeste {
	var entries []EntreeManifeste
	for _, liste := range mf.Sections {
		for _, e := range liste {
			entries = append(entries, e)
		}
	}
	return entries
}

// verifierVersions refuses an archive/destination that is too recent.
func verifierVersions(mf *Manifeste, racineDonnees string, erreurs *[]string) bool {
	// Version of the archive
	if mf.VersionDonnees != nil && *mf.VersionDonnees > models.DataVersionCurrent {
		*erreurs = append(*erreurs, fmt.Sprintf(
			"Archive created with data version %d (max supported: %d) — the application must be updated.",
			*mf.VersionDonnees, models.DataVersionCurrent))
		return false
	}

	// Version of the destination
	registrePath := filepath.Join(racineDonnees, RegistreMigrations)
	if _, err := os.Stat(registrePath); err == nil {
		data, _ := os.ReadFile(registrePath)
		var reg map[string]any
		if json.Unmarshal(data, &reg) == nil {
			if v, ok := reg["version"].(float64); ok {
				if int(v) > models.DataVersionCurrent {
					*erreurs = append(*erreurs, fmt.Sprintf(
						"Destination version %d (max supported: %d) — restore refused to avoid overwriting newer data.",
						int(v), models.DataVersionCurrent))
					return false
				}
			}
		}
	}
	return true
}

// alerter adds post-restore warnings.
func alerter(racineConfig string, entries []EntreeManifeste, avertissements *[]string) {
	relatifs := make(map[string]bool)
	for _, e := range entries {
		relatifs[e.Relatif] = true
	}

	// Vault without a key
	coffreRestaure := false
	for rel := range relatifs {
		if strings.HasSuffix(rel, NomCoffre) {
			coffreRestaure = true
			break
		}
	}
	if coffreRestaure && !relatifs[NomCle] {
		*avertissements = append(*avertissements,
			"Password vault restored without its encryption key: the passwords will not be readable from this machine.")
	}

	// Referenced CA certificate
	configPath := filepath.Join(racineConfig, NomAppConfig)
	if data, err := os.ReadFile(configPath); err == nil {
		var cfg map[string]any
		if json.Unmarshal(data, &cfg) == nil {
			if ldaps, ok := cfg["ldaps"].(map[string]any); ok {
				if ca, ok := ldaps["chemin_certificat_ca"].(string); ok && ca != "" {
					if _, err := os.Stat(ca); err != nil {
						*avertissements = append(*avertissements,
							fmt.Sprintf("Referenced CA certificate not found (%s): put the restored file back in place and update ldaps_chemin_certificat_ca.", ca))
					}
				}
			}
		}
	}
}
