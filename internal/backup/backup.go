// Package backup implements the generation of a full EduSync AD backup.
package backup

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/estemobs/EduSync-AD/internal/crypto"
	"github.com/estemobs/EduSync-AD/internal/models"
)

// Element is a file to include in the archive.
type Element struct {
	Section        string
	Racine         string // "config" or "data"
	Relatif        string
	Source         string // source file path (optional)
	Contenu        []byte // in-memory content (optional)
	SnapshotSQLite bool   // copier via backup SQLite
	Membre         string // computed: payload/<section>/<relatif>
}

func (e *Element) calculerMembre() {
	e.Membre = PrefixeMembre + "/" + e.Section + "/" + e.Relatif
}

// OptionsBackup configures the generation of the backup.
type OptionsBackup struct {
	Config            *config.AppConfig
	RepertoireConfig  string
	RepertoireDonnees string
	RepertoireSortie  string

	InclureConfig      bool
	InclureJournal     bool
	InclureCoffre      bool
	InclureModeles     bool
	InclureCertificats bool
	InclureRGPD        bool

	Chiffrer   bool
	MotDePasse string // if not empty, forces portable encryption
	KeyPath    string // local key (default: config_dir/secret.key)

	RapportRGPD   map[string]any // pre-generated GDPR report
	PortalService interface{}    // portal service used to generate the GDPR report

	Progress func(int, int) // callback progression (actuel, total)
}

// ResultatBackup holds the metadata of the generated backup.
type ResultatBackup struct {
	ArchiveChemin  string
	GenerationDate string
	Inclus         []string
	NbFichiers     int
	TailleOctets   int64
	EmpreinteZIP   string
	Verification   map[string]any
	Config         map[string]any
	VersionDonnees *int
	Avertissements []string
}

// GenererBackupComplet creates a full backup following the options.
func GenererBackupComplet(ctx context.Context, opts OptionsBackup) (*ResultatBackup, error) {
	// Default values
	if opts.RepertoireConfig == "" {
		dir, err := config.ConfigDir()
		if err != nil {
			return nil, fmt.Errorf("config directory: %w", err)
		}
		opts.RepertoireConfig = dir
	}
	if opts.RepertoireDonnees == "" {
		dir, err := config.DataDir()
		if err != nil {
			return nil, fmt.Errorf("data directory: %w", err)
		}
		opts.RepertoireDonnees = dir
	}
	if opts.RepertoireSortie == "" {
		dir, err := config.DataDir()
		if err != nil {
			return nil, fmt.Errorf("data directory: %w", err)
		}
		opts.RepertoireSortie = filepath.Join(dir, "sauvegardes")
	}

	chiffrerEffectif := opts.Chiffrer || opts.MotDePasse != ""

	// With local encryption, make sure the key exists BEFORE the collection
	if chiffrerEffectif && opts.MotDePasse == "" {
		keyPath := opts.KeyPath
		if keyPath == "" {
			dir, _ := config.ConfigDir()
			keyPath = filepath.Join(dir, "secret.key")
		}
		if _, err := crypto.LoadOrCreateKey(keyPath); err != nil {
			return nil, fmt.Errorf("local key not accessible: %w", err)
		}
	}

	// Collect the elements
	elements, avertissements := collecter(opts)
	if opts.Progress != nil {
		opts.Progress(0, len(elements))
	}

	// Data version (migration registry)
	versionDonnees := versionDonnees(opts.RepertoireDonnees, &avertissements)

	// Staging in a temporary folder
	tmpDir, err := os.MkdirTemp("", "edusync-backup-*")
	if err != nil {
		return nil, fmt.Errorf("temporary directory: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	staging := tmpDir
	sections := make(map[string][]map[string]any)

	for i, elem := range elements {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}

		elem.calculerMembre()
		cible := filepath.Join(staging, elem.Membre)

		var data []byte
		if elem.Contenu != nil {
			data = elem.Contenu
		} else if elem.Source != "" {
			data, err = lireFichier(elem.Source, elem.SnapshotSQLite)
			if err != nil {
				return nil, fmt.Errorf("collecting %s/%s: %w", elem.Section, elem.Relatif, err)
			}
		} else {
			return nil, fmt.Errorf("item without source or content: %s/%s", elem.Section, elem.Relatif)
		}

		if err := os.MkdirAll(filepath.Dir(cible), 0o700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(cible, data, 0o600); err != nil {
			return nil, err
		}

		entree := map[string]any{
			"chemin":  elem.Membre,
			"section": elem.Section,
			"racine":  elem.Racine,
			"relatif": elem.Relatif,
			"sha256":  Empreinte(data),
			"taille":  len(data),
		}
		sections[elem.Section] = append(sections[elem.Section], entree)

		if opts.Progress != nil {
			opts.Progress(i+1, len(elements))
		}
	}

	// Flatten for the global digest
	var toutes []map[string]any
	for _, liste := range sections {
		toutes = append(toutes, liste...)
	}

	// Manifeste
	manifeste := map[string]any{
		"format":              FormatArchive,
		"format_version":      VersionFormatArchive,
		"version_application": models.Version,
		"version_donnees":     versionDonnees,
		"generation_date":     time.Now().Format(time.RFC3339),
		"options": map[string]any{
			"include_config":      opts.InclureConfig,
			"include_journal":     opts.InclureJournal,
			"include_coffre":      opts.InclureCoffre,
			"include_modeles":     opts.InclureModeles,
			"include_certificats": opts.InclureCertificats,
			"include_rgpd":        opts.InclureRGPD,
			"chiffre":             chiffrerEffectif,
		},
		"sections":          sections,
		"empreinte_globale": CalculerEmpreinteGlobale(toutes),
		"avertissements":    avertissements,
	}

	manifesteData, _ := json.MarshalIndent(manifeste, "", "  ")
	manifestePath := filepath.Join(staging, ManifesteNom)
	if err := os.WriteFile(manifestePath, manifesteData, 0o600); err != nil {
		return nil, fmt.Errorf("writing the manifest: %w", err)
	}

	// Create the ZIP
	zipPath := filepath.Join(staging, "archive.zip")
	if err := creerZIP(zipPath, staging); err != nil {
		return nil, fmt.Errorf("creating the ZIP: %w", err)
	}

	octetsZIP, err := os.ReadFile(zipPath)
	if err != nil {
		return nil, fmt.Errorf("reading the ZIP: %w", err)
	}

	// Write the final archive
	if err := os.MkdirAll(opts.RepertoireSortie, 0o700); err != nil {
		return nil, fmt.Errorf("output directory: %w", err)
	}

	archiveChemin := cheminArchiveUnique(opts.RepertoireSortie, chiffrerEffectif)
	infos, err := EcrireArchive(archiveChemin, octetsZIP, chiffrerEffectif, opts.MotDePasse, opts.KeyPath)
	if err != nil {
		return nil, err
	}

	verification := map[string]any{
		"chiffre":       infos["chiffre"],
		"algorithme":    infos["algorithme"],
		"kdf":           infos["kdf"],
		"source_cle":    infos["cle"],
		"empreinte_zip": infos["empreinte_zip"],
	}
	if !infos["chiffre"].(bool) {
		verification["mise_en_garde"] = MiseEnGardeNonChiffre
	}

	// Sections incluses (non vides)
	var inclus []string
	for _, s := range Sections {
		if len(sections[s]) > 0 {
			inclus = append(inclus, s)
		}
	}

	statInfo, _ := os.Stat(archiveChemin)

	return &ResultatBackup{
		ArchiveChemin:  archiveChemin,
		GenerationDate: time.Now().Format(time.RFC3339),
		Inclus:         inclus,
		NbFichiers:     len(toutes),
		TailleOctets:   statInfo.Size(),
		EmpreinteZIP:   infos["empreinte_zip"].(string),
		Verification:   verification,
		Config: map[string]any{
			"inclure_config":      opts.InclureConfig,
			"inclure_journal":     opts.InclureJournal,
			"inclure_coffre":      opts.InclureCoffre,
			"inclure_modeles":     opts.InclureModeles,
			"inclure_certificats": opts.InclureCertificats,
			"inclure_rgpd":        opts.InclureRGPD,
			"chiffre":             chiffrerEffectif,
		},
		VersionDonnees: versionDonnees,
		Avertissements: avertissements,
	}, nil
}

// collecter builds the list of the elements to archive.
func collecter(opts OptionsBackup) ([]Element, []string) {
	var elements []Element
	var avertissements []string
	vus := make(map[string]bool)

	ajouter := func(elem Element) {
		elem.calculerMembre()
		cle := elem.Source
		if cle == "" {
			cle = elem.Membre
		}
		if cle != "" && vus[cle] {
			return
		}
		if cle != "" {
			vus[cle] = true
		}
		elements = append(elements, elem)
	}

	configDir := opts.RepertoireConfig
	dataDir := opts.RepertoireDonnees

	// Configuration
	if opts.InclureConfig {
		if opts.Config != nil {
			data, _ := json.MarshalIndent(opts.Config, "", "  ")
			ajouter(Element{
				Section: "configuration",
				Racine:  "config",
				Relatif: NomAppConfig,
				Contenu: data,
			})
		}
		entries, _ := os.ReadDir(configDir)
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			if entry.Name() == NomAppConfig || contains(FichiersModeles, entry.Name()) {
				continue
			}
			ajouter(Element{
				Section: "configuration",
				Racine:  "config",
				Relatif: entry.Name(),
				Source:  filepath.Join(configDir, entry.Name()),
			})
		}
	}

	// Templates
	if opts.InclureModeles {
		trouves := 0
		for _, nom := range FichiersModeles {
			path := filepath.Join(configDir, nom)
			if info, err := os.Stat(path); err == nil && !info.IsDir() {
				ajouter(Element{
					Section: "modeles",
					Racine:  "config",
					Relatif: nom,
					Source:  path,
				})
				trouves++
			}
		}
		if trouves == 0 {
			avertissements = append(avertissements, "No template/label found — section \"modeles\" skipped.")
		}
	}

	// Certificats
	if opts.InclureCertificats {
		trouves := 0
		exts := []string{".pem", ".crt", ".cer"}
		for _, ext := range exts {
			matches, _ := filepath.Glob(filepath.Join(configDir, "*"+ext))
			for _, m := range matches {
				if info, err := os.Stat(m); err == nil && !info.IsDir() {
					rel := "certificats/" + filepath.Base(m)
					ajouter(Element{
						Section: "certificats",
						Racine:  "config",
						Relatif: rel,
						Source:  m,
					})
					trouves++
				}
			}
		}
		// CA certificate referenced in the config
		if opts.Config != nil && opts.Config.LDAPSCheminCertificatCA != "" {
			ca := opts.Config.LDAPSCheminCertificatCA
			if info, err := os.Stat(ca); err == nil && !info.IsDir() {
				rel := "certificats/" + filepath.Base(ca)
				ajouter(Element{
					Section: "certificats",
					Racine:  "config",
					Relatif: rel,
					Source:  ca,
				})
				trouves++
			} else {
				avertissements = append(avertissements, fmt.Sprintf("CA certificate not found: %s", ca))
			}
		}
		if trouves == 0 {
			avertissements = append(avertissements, "No LDAPS certificate found — section \"certificats\" skipped.")
		}
	}

	// Journal
	if opts.InclureJournal {
		journalPath := filepath.Join(dataDir, NomJournal)
		if info, err := os.Stat(journalPath); err == nil && !info.IsDir() {
			ajouter(Element{
				Section:        "journal",
				Racine:         "data",
				Relatif:        NomJournal,
				Source:         journalPath,
				SnapshotSQLite: true,
			})
		} else {
			avertissements = append(avertissements, fmt.Sprintf("Action log not found: %s — nothing to archive.", journalPath))
		}
	}

	// Coffre
	if opts.InclureCoffre {
		coffrePath := filepath.Join(dataDir, NomCoffre)
		if info, err := os.Stat(coffrePath); err == nil && !info.IsDir() {
			ajouter(Element{
				Section:        "coffre",
				Racine:         "data",
				Relatif:        NomCoffre,
				Source:         coffrePath,
				SnapshotSQLite: true,
			})
		} else {
			avertissements = append(avertissements, fmt.Sprintf("Password vault not found: %s — nothing to archive.", coffrePath))
		}

		keyPath := filepath.Join(configDir, NomCle)
		if info, err := os.Stat(keyPath); err == nil && !info.IsDir() {
			if chiffrerEffectif := opts.Chiffrer || opts.MotDePasse != ""; chiffrerEffectif {
				ajouter(Element{
					Section: "coffre",
					Racine:  "config",
					Relatif: NomCle,
					Source:  keyPath,
				})
			} else {
				avertissements = append(avertissements,
					fmt.Sprintf("%s left out of the unencrypted archive — the restored vault will not be readable on another machine.", NomCle))
			}
		}
	}

	// RGPD
	if opts.InclureRGPD {
		rapport := obtenirRapportRGPD(opts, dataDir, configDir, &avertissements)
		if rapport != nil {
			data, _ := json.MarshalIndent(rapport, "", "  ")
			ajouter(Element{
				Section: "rgpd",
				Racine:  "data",
				Relatif: CheminRapportRGPD,
				Contenu: data,
			})
		}
	}

	// Registre migrations
	registrePath := filepath.Join(dataDir, RegistreMigrations)
	if info, err := os.Stat(registrePath); err == nil && !info.IsDir() {
		ajouter(Element{
			Section: "meta",
			Racine:  "data",
			Relatif: RegistreMigrations,
			Source:  registrePath,
		})
	}

	// Sort by section then relative path, for reproducibility
	sort.Slice(elements, func(i, j int) bool {
		if elements[i].Section != elements[j].Section {
			return elements[i].Section < elements[j].Section
		}
		return elements[i].Relatif < elements[j].Relatif
	})

	return elements, avertissements
}

// lireFichier reads a file, with an SQLite snapshot if asked.
func lireFichier(source string, snapshotSQLite bool) ([]byte, error) {
	if snapshotSQLite {
		return snapshotSQLiteFile(source)
	}
	return os.ReadFile(source)
}

// SqliteURI builds a file: URI for path (exported for the CLI).
func SqliteURI(path, query string) string { return sqliteURI(path, query) }

// sqliteURI builds a file: URI for path, escaping characters such as `#`,
// `?` or `%` and handling Windows drive letters.
func sqliteURI(path, query string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p, RawQuery: query}).String()
}

// snapshotSQLiteFile returns a consistent copy of a SQLite database, even
// while the application holds it open, using VACUUM INTO.
func snapshotSQLiteFile(source string) ([]byte, error) {
	tmpDir, err := os.MkdirTemp("", "sqlite-snapshot-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)
	cible := filepath.Join(tmpDir, "snapshot.db")

	srcDB, err := sql.Open("sqlite", sqliteURI(source, "mode=ro&_pragma=busy_timeout(5000)"))
	if err != nil {
		return nil, err
	}
	defer srcDB.Close()

	if _, err := srcDB.Exec("VACUUM INTO ?", cible); err != nil {
		return nil, fmt.Errorf("SQLite copy: %w", err)
	}
	return os.ReadFile(cible)
}

// versionDonnees reads the version from the migration registry.
func versionDonnees(dataDir string, avertissements *[]string) *int {
	registrePath := filepath.Join(dataDir, RegistreMigrations)
	data, err := os.ReadFile(registrePath)
	if err != nil {
		return nil
	}
	var reg map[string]any
	if err := json.Unmarshal(data, &reg); err != nil {
		*avertissements = append(*avertissements, fmt.Sprintf("Unreadable migrations registry: %v", err))
		return nil
	}
	if v, ok := reg["version"].(float64); ok {
		vi := int(v)
		return &vi
	}
	return nil
}

// obtenirRapportRGPD gets the GDPR report (given > generated > disk).
func obtenirRapportRGPD(opts OptionsBackup, dataDir, configDir string, avertissements *[]string) map[string]any {
	if opts.RapportRGPD != nil {
		return opts.RapportRGPD
	}
	// TODO: generate through portal_service if available (circular import to avoid)
	// For now, look on the disk
	candidats := []string{
		filepath.Join(dataDir, CheminRapportRGPD),
		filepath.Join(configDir, "rapport_rgpd.json"),
	}
	for _, c := range candidats {
		if data, err := os.ReadFile(c); err == nil {
			var rapport map[string]any
			if err := json.Unmarshal(data, &rapport); err == nil {
				return rapport
			}
			*avertissements = append(*avertissements, fmt.Sprintf("Unreadable GDPR report (%s): %v", c, err))
			return nil
		}
	}
	*avertissements = append(*avertissements, "No GDPR report available — section \"rgpd\" skipped.")
	return nil
}

// creerZIP creates a ZIP archive of the staging folder.
func creerZIP(zipPath, staging string) error {
	zipFile, err := os.Create(zipPath)
	if err != nil {
		return err
	}
	defer zipFile.Close()

	zw := zip.NewWriter(zipFile)
	ajouter := func(nom, source string) error {
		data, err := os.ReadFile(source)
		if err != nil {
			return err
		}
		f, err := zw.Create(nom)
		if err != nil {
			return err
		}
		_, err = f.Write(data)
		return err
	}

	// Manifest first, as the Python implementation writes it.
	manifeste := filepath.Join(staging, ManifesteNom)
	if err := ajouter(ManifesteNom, manifeste); err != nil {
		return err
	}
	err = filepath.Walk(staging, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() || path == zipPath || path == manifeste {
			return nil
		}
		rel, err := filepath.Rel(staging, path)
		if err != nil {
			return err
		}
		return ajouter(filepath.ToSlash(rel), path)
	})
	if err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return zipFile.Close()
}

// cheminArchiveUnique generates a unique archive name.
func cheminArchiveUnique(repertoireSortie string, chiffrer bool) string {
	suffixe := ".zip"
	if chiffrer {
		suffixe = ".zip.aes"
	}
	base := time.Now().Format("20060102_150405")
	for i := 0; i < 1000; i++ {
		nom := base
		if i > 0 {
			nom = fmt.Sprintf("%s_%d", base, i)
		}
		candidat := filepath.Join(repertoireSortie, "edusync_backup_"+nom+suffixe)
		if _, err := os.Stat(candidat); os.IsNotExist(err) {
			return candidat
		}
	}
	return filepath.Join(repertoireSortie, fmt.Sprintf("edusync_backup_%s%s", time.Now().Format("20060102_150405.000000"), suffixe))
}

// VerifierIntegriteBackup checks the integrity of an existing archive.
func VerifierIntegriteBackup(cheminArchive, motDePasse, keyPath string) map[string]any {
	resultat := map[string]any{
		"valide":              false,
		"verification":        "aucune",
		"chiffre":             false,
		"erreur":              nil,
		"details":             []string{},
		"avertissements":      []string{},
		"taille":              int64(0),
		"date_creation":       "",
		"contient":            []string{},
		"nb_fichiers":         0,
		"empreinte_zip":       "",
		"empreinte_globale":   "",
		"format_version":      nil,
		"version_application": "",
		"version_donnees":     nil,
	}

	info, err := os.Stat(cheminArchive)
	if err != nil {
		resultat["erreur"] = fmt.Sprintf("File not found: %s", cheminArchive)
		resultat["details"] = []string{resultat["erreur"].(string)}
		return resultat
	}
	resultat["taille"] = info.Size()
	resultat["date_creation"] = info.ModTime().Format(time.RFC3339)

	contenu, err := os.ReadFile(cheminArchive)
	if err != nil {
		resultat["erreur"] = fmt.Sprintf("Cannot read: %v", err)
		resultat["details"] = []string{resultat["erreur"].(string)}
		return resultat
	}

	var octetsZIP []byte
	if EstEnveloppe(contenu) {
		resultat["chiffre"] = true
		env, err := LireEnveloppe(contenu)
		if err != nil {
			resultat["erreur"] = err.Error()
			resultat["details"] = []string{err.Error()}
			return resultat
		}
		if err := env.VerifierCorps(); err != nil {
			resultat["erreur"] = err.Error()
			resultat["details"] = []string{err.Error()}
			return resultat
		}
		resultat["empreinte_zip"] = env.EmpreinteZIP

		peutDechiffrer := true
		algo := fmt.Sprintf("%v", env.KDF["algorithme"])
		if algo == KDFMotDePasse {
			peutDechiffrer = motDePasse != ""
		} else if algo == KDFCleLocale {
			if _, err := LireCleLocale(keyPath); err != nil {
				peutDechiffrer = false
				resultat["avertissements"] = append(resultat["avertissements"].([]string),
					fmt.Sprintf("Local key not found: %v — verification limited to the envelope.", err))
			}
		}

		if peutDechiffrer {
			octetsZIP, err = OuvrirArchive(cheminArchive, motDePasse, keyPath)
			if err != nil {
				resultat["erreur"] = err.Error()
				resultat["details"] = []string{err.Error()}
				return resultat
			}
			resultat["verification"] = "complète"
		} else {
			resultat["verification"] = "enveloppe"
			resultat["avertissements"] = append(resultat["avertissements"].([]string),
				"Full verification impossible without a password: only the envelope was checked.")
			resultat["valide"] = true // enveloppe valide
			return resultat
		}
	} else if bytes.HasPrefix(contenu, []byte(MagicZIP)) {
		resultat["empreinte_zip"] = Empreinte(contenu)
		octetsZIP = contenu
		resultat["verification"] = "complète"
	} else {
		resultat["erreur"] = "Unrecognized archive format"
		resultat["details"] = []string{resultat["erreur"].(string)}
		return resultat
	}

	if octetsZIP == nil {
		resultat["valide"] = true
		return resultat
	}

	details := VerifierManifeste(octetsZIP)
	if len(details) > 0 {
		resultat["erreur"] = strings.Join(details, " ; ")
		resultat["details"] = details
		return resultat
	}

	mf, _ := LireManifeste(octetsZIP)
	sections := mf.Sections
	resultat["contient"] = sortedKeys(sections)
	resultat["nb_fichiers"] = totalEntries(sections)
	resultat["empreinte_globale"] = mf.EmpreinteGlobale
	resultat["format_version"] = mf.FormatVersion
	resultat["version_application"] = mf.VersionAppli
	resultat["version_donnees"] = mf.VersionDonnees
	resultat["valide"] = true

	return resultat
}

func sortedKeys(m map[string][]EntreeManifeste) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func totalEntries(m map[string][]EntreeManifeste) int {
	total := 0
	for _, v := range m {
		total += len(v)
	}
	return total
}

// contient checks whether a value is in a slice
func contains(slice []string, item string) bool {
	for _, s := range slice {
		if s == item {
			return true
		}
	}
	return false
}

// VerificationEnglish returns the English wording of a verification level
// ("aucune", "enveloppe", "complète"). Any other value is returned as is.
func VerificationEnglish(niveau any) any {
	switch niveau {
	case "complète":
		return "full"
	case "enveloppe":
		return "envelope only"
	case "aucune":
		return "none"
	}
	return niveau
}
