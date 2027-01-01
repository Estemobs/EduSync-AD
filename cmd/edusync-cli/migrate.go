package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/estemobs/EduSync-AD/internal/backup"
	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/estemobs/EduSync-AD/internal/crypto"
)

// rapportMigration is the JSON report of `migrate --from-python`.
type rapportMigration struct {
	DossierConfig     string                  `json:"dossier_config"`
	DossierDonnees    string                  `json:"dossier_donnees"`
	Simulation        bool                    `json:"simulation"`
	Inventaire        map[string]bool         `json:"inventaire"`
	Validation        map[string]string       `json:"validation"`
	Sauvegarde        string                  `json:"sauvegarde,omitempty"`
	Migrations        *backup.MigrationResult `json:"migrations,omitempty"`
	ConfigReecrite    bool                    `json:"config_reecrite"`
	ChampsNonReconnus []string                `json:"champs_non_reconnus,omitempty"`
	Avertissements    []string                `json:"avertissements,omitempty"`
}

// cmdMigrate takes over the data of the Python version (same folders, same
// formats): it validates everything with the Go code, makes an encrypted
// safety backup, applies the pending data migrations and rewrites the
// settings in the Go format when nothing would be lost.
func cmdMigrate(args []string, stdout, _ io.Writer) error {
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	depuisPython := fs.Bool("from-python", false, "take over the data of the Python version (required)")
	dossierConfig := fs.String("config-dir", "", "configuration folder (default: native, shared with Python)")
	dossierDonnees := fs.String("data-dir", "", "data folder (default: native, shared with Python)")
	simulation := fs.Bool("dry-run", false, "validate and list the migrations without writing anything")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if !*depuisPython {
		return &codeSortie{code: 2, err: errors.New("only the --from-python source is supported")}
	}

	r := rapportMigration{Simulation: *simulation, Inventaire: map[string]bool{}, Validation: map[string]string{}}
	var err error
	if r.DossierConfig, err = dossierOuDefaut(*dossierConfig, config.ConfigDir); err != nil {
		return &codeSortie{code: 1, err: err}
	}
	if r.DossierDonnees, err = dossierOuDefaut(*dossierDonnees, config.DataDir); err != nil {
		return &codeSortie{code: 1, err: err}
	}

	// 1. Validate everything, read-only, before writing anything.
	if erreurs := validerDonneesPython(&r); len(erreurs) > 0 {
		_ = sortieMigration(stdout, r, *jsonOut)
		return &codeSortie{code: 1, err: fmt.Errorf("invalid data, nothing was modified: %v", erreurs)}
	}

	// 2. What would change (registry check only, no write).
	prevu, err := backup.MigrerDonneesVnVn1(r.DossierConfig, r.DossierDonnees, backup.WithModeTest(true))
	if err == nil {
		err = erreursMigration(prevu)
	}
	if err != nil {
		r.Migrations = prevu
		_ = sortieMigration(stdout, r, *jsonOut)
		return &codeSortie{code: 1, err: fmt.Errorf("migration refused, nothing was modified: %w", err)}
	}
	cheminConfig := filepath.Join(r.DossierConfig, backup.NomConfig)
	if *simulation || prevu.DejaMigre {
		// identifiant_format is handled by migration 0001, not lost.
		_, perdus := configReecritureSansPerte(cheminConfig)
		for _, champ := range perdus {
			if champ != "identifiant_format" {
				r.ChampsNonReconnus = append(r.ChampsNonReconnus, champ)
			}
		}
		r.Migrations = prevu
		return sortieMigration(stdout, r, *jsonOut)
	}

	// 3. Safety backup (the ".bak" of the roadmap), restorable with
	//    `backup restore`. Encrypted with the existing local key; without a
	//    key there is no vault, and the archive is written without one.
	sauvegarde, err := backup.GenererBackupComplet(context.Background(), backup.OptionsBackup{
		RepertoireConfig: r.DossierConfig, RepertoireDonnees: r.DossierDonnees,
		RepertoireSortie: filepath.Join(r.DossierDonnees, "sauvegardes"),
		InclureConfig:    true, InclureJournal: true, InclureCoffre: true, InclureModeles: true, InclureCertificats: true,
		Chiffrer: r.Inventaire["cle"], KeyPath: filepath.Join(r.DossierConfig, backup.NomCle),
	})
	if err != nil {
		return &codeSortie{code: 1, err: fmt.Errorf("safety backup impossible, nothing was modified: %w", err)}
	}
	r.Sauvegarde = sauvegarde.ArchiveChemin

	// 4. Data migrations (identifier format, journal columns, vault case).
	res, err := backup.MigrerDonneesVnVn1(r.DossierConfig, r.DossierDonnees)
	r.Migrations = res
	if err == nil {
		err = erreursMigration(res)
	}
	if err != nil {
		_ = sortieMigration(stdout, r, *jsonOut)
		return &codeSortie{code: 1, err: fmt.Errorf("migration interrupted, restore with 'backup restore %s': %w", r.Sauvegarde, err)}
	}

	// 5. Rewrite the settings in the Go format, only if nothing is lost.
	_, r.ChampsNonReconnus = configReecritureSansPerte(cheminConfig)
	if r.Inventaire["config"] {
		if len(r.ChampsNonReconnus) == 0 {
			cfg, err := config.Load(cheminConfig)
			if err == nil {
				err = config.Save(cfg, cheminConfig)
			}
			if err != nil {
				return &codeSortie{code: 1, err: fmt.Errorf("rewriting the configuration (backup: %s): %w", r.Sauvegarde, err)}
			}
			r.ConfigReecrite = true
		} else {
			r.Avertissements = append(r.Avertissements,
				"configuration left as is: some fields are not handled by the Go version yet")
		}
	}
	return sortieMigration(stdout, r, *jsonOut)
}

// erreursMigration turns a refused or partly failed migration into an error:
// MigrerDonneesVnVn1 reports those in the result with a nil error.
func erreursMigration(res *backup.MigrationResult) error {
	if res == nil {
		return errors.New("no migration result")
	}
	if len(res.Erreurs) > 0 {
		return errors.New(strings.Join(res.Erreurs, " ; "))
	}
	if !res.Reussite && !res.DejaMigre && len(res.MigrationsEnAttente) == 0 && len(res.MigrationsAppliquees) == 0 {
		return errors.New("migration not completed")
	}
	return nil
}

func dossierOuDefaut(explicite string, defaut func() (string, error)) (string, error) {
	if explicite != "" {
		return explicite, nil
	}
	return defaut()
}

// validerDonneesPython checks each existing piece of data with the Go code.
func validerDonneesPython(r *rapportMigration) []string {
	var erreurs []string
	echec := func(element string, err error) {
		r.Validation[element] = err.Error()
		erreurs = append(erreurs, element+": "+err.Error())
	}
	existe := func(element, chemin string) bool {
		_, err := os.Stat(chemin)
		r.Inventaire[element] = err == nil
		return err == nil
	}

	cheminConfig := filepath.Join(r.DossierConfig, backup.NomConfig)
	if existe("config", cheminConfig) {
		if _, err := config.Load(cheminConfig); err != nil {
			echec("config", err)
		} else {
			r.Validation["config"] = "ok"
		}
	}

	cheminCle := filepath.Join(r.DossierConfig, backup.NomCle)
	if existe("cle", cheminCle) {
		if cle, err := os.ReadFile(cheminCle); err != nil {
			echec("cle", err)
		} else if len(cle) != 32 {
			echec("cle", fmt.Errorf("%d bytes instead of 32", len(cle)))
		} else {
			r.Validation["cle"] = "ok"
		}
	}

	cheminCoffre := filepath.Join(r.DossierDonnees, backup.NomCoffre)
	if existe("coffre", cheminCoffre) {
		if !r.Inventaire["cle"] {
			echec("coffre", errors.New("secret.key missing: the vault could not be read back"))
		} else if n, err := verifierCoffre(cheminCoffre, cheminCle); err != nil {
			echec("coffre", err)
		} else {
			r.Validation["coffre"] = fmt.Sprintf("ok (%d entries)", n)
		}
	}

	cheminJournal := filepath.Join(r.DossierDonnees, backup.NomJournal)
	if existe("journal", cheminJournal) {
		if n, err := compterActions(cheminJournal); err != nil {
			echec("journal", err)
		} else {
			r.Validation["journal"] = fmt.Sprintf("ok (%d action(s))", n)
		}
	}

	if existe("registre", backup.RegistrePath(r.DossierDonnees)) {
		if v, err := backup.DetecterVersionDonnees(backup.RegistrePath(r.DossierDonnees)); err != nil {
			echec("registre", err)
		} else {
			r.Validation["registre"] = fmt.Sprintf("ok (version %d)", v)
		}
	}
	return erreurs
}

// ouvrirLecture opens a SQLite file read-only.
func ouvrirLecture(chemin string) (*sql.DB, error) {
	return sql.Open("sqlite", backup.SqliteURI(chemin, "mode=ro"))
}

// compterActions reads the journal without altering its schema.
func compterActions(chemin string) (int, error) {
	db, err := ouvrirLecture(chemin)
	if err != nil {
		return 0, err
	}
	defer db.Close()
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM actions").Scan(&n); err != nil {
		return 0, fmt.Errorf("unreadable actions table: %w", err)
	}
	return n, nil
}

// verifierCoffre counts the vault entries read-only and checks that the key
// decrypts one of them, without touching the file.
func verifierCoffre(chemin, cheminCle string) (int, error) {
	cle, err := os.ReadFile(cheminCle)
	if err != nil {
		return 0, err
	}
	db, err := ouvrirLecture(chemin)
	if err != nil {
		return 0, err
	}
	defer db.Close()
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM mots_de_passe").Scan(&n); err != nil {
		return 0, fmt.Errorf("unreadable mots_de_passe table: %w", err)
	}
	if n > 0 {
		var jeton string
		if err := db.QueryRow("SELECT secret FROM mots_de_passe LIMIT 1").Scan(&jeton); err != nil {
			return 0, err
		}
		if _, err := crypto.Decrypt(cle, jeton); err != nil {
			return 0, fmt.Errorf("secret.key does not decrypt the vault: %w", err)
		}
	}
	return n, nil
}

// configReecritureSansPerte reports whether saving the settings through the Go
// model keeps every top-level field, and lists those it would drop.
func configReecritureSansPerte(chemin string) (bool, []string) {
	brut, err := os.ReadFile(chemin)
	if err != nil {
		return false, nil
	}
	cfg, err := config.Load(chemin)
	if err != nil {
		return false, nil
	}
	reecrit, err := json.Marshal(cfg)
	if err != nil {
		return false, nil
	}
	var go_ map[string]any
	if err := json.Unmarshal(reecrit, &go_); err != nil {
		return false, nil
	}
	var orig map[string]any
	if err := json.Unmarshal(brut, &orig); err != nil {
		return false, nil
	}
	perdus := champsPerdus("", orig, go_)
	sort.Strings(perdus)
	return len(perdus) == 0, perdus
}

// champsPerdus lists the fields (dotted paths, at any depth) present with a
// non-empty value in the original settings but missing from the Go output.
func champsPerdus(prefixe string, original, reecrit map[string]any) []string {
	var perdus []string
	for cle, valeur := range original {
		chemin := cle
		if prefixe != "" {
			chemin = prefixe + "." + cle
		}
		autre, ok := reecrit[cle]
		if !ok {
			if !valeurVide(valeur) {
				perdus = append(perdus, chemin)
			}
			continue
		}
		if sousOrig, ok := valeur.(map[string]any); ok {
			sousGo, _ := autre.(map[string]any)
			perdus = append(perdus, champsPerdus(chemin, sousOrig, sousGo)...)
		}
	}
	return perdus
}

func valeurVide(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}

func sortieMigration(stdout io.Writer, r rapportMigration, jsonOut bool) error {
	if jsonOut {
		return ecrireJSON(stdout, r)
	}
	if r.Simulation {
		fmt.Fprintln(stdout, "Simulation: no data modified.")
	}
	fmt.Fprintf(stdout, "Configuration: %s\nData         : %s\n", r.DossierConfig, r.DossierDonnees)
	elements := make([]string, 0, len(r.Inventaire))
	for e := range r.Inventaire {
		elements = append(elements, e)
	}
	sort.Strings(elements)
	for _, e := range elements {
		etat := "absent"
		if r.Inventaire[e] {
			etat = r.Validation[e]
		}
		fmt.Fprintf(stdout, "  %-9s %s\n", e, etat)
	}
	if r.Sauvegarde != "" {
		fmt.Fprintf(stdout, "Safety backup: %s\n", r.Sauvegarde)
	}
	if m := r.Migrations; m != nil {
		switch {
		case m.DejaMigre:
			fmt.Fprintf(stdout, "Data already at version %d.\n", m.VersionDepart)
		case r.Simulation:
			fmt.Fprintf(stdout, "Migrations to apply: %v\n", m.MigrationsEnAttente)
		default:
			fmt.Fprintf(stdout, "Migrations applied: %v (version %d → %d)\n", m.MigrationsAppliquees, m.VersionDepart, m.VersionArrivee)
		}
	}
	if r.ConfigReecrite {
		fmt.Fprintln(stdout, "Configuration rewritten in the Go format.")
	}
	if len(r.ChampsNonReconnus) > 0 {
		fmt.Fprintf(stdout, "Fields not handled by the Go version: %v\n", r.ChampsNonReconnus)
	}
	for _, a := range r.Avertissements {
		fmt.Fprintf(stdout, "  ⚠ %s\n", a)
	}
	return nil
}
