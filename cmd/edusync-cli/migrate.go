package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/estemobs/EduSync-AD/internal/backup"
	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/estemobs/EduSync-AD/internal/vault"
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
	depuisPython := fs.Bool("from-python", false, "reprendre les données de la version Python (obligatoire)")
	dossierConfig := fs.String("config-dir", "", "dossier de configuration (défaut : natif, partagé avec Python)")
	dossierDonnees := fs.String("data-dir", "", "dossier de données (défaut : natif, partagé avec Python)")
	simulation := fs.Bool("dry-run", false, "valider et lister les migrations sans rien écrire")
	jsonOut := fs.Bool("json", false, "sortie JSON")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if !*depuisPython {
		return &codeSortie{code: 2, err: errors.New("seule la source --from-python est prise en charge")}
	}

	r := rapportMigration{Simulation: *simulation, Inventaire: map[string]bool{}, Validation: map[string]string{}}
	var err error
	if r.DossierConfig, err = dossierOuDefaut(*dossierConfig, config.ConfigDir); err != nil {
		return &codeSortie{code: 1, err: err}
	}
	if r.DossierDonnees, err = dossierOuDefaut(*dossierDonnees, config.DataDir); err != nil {
		return &codeSortie{code: 1, err: err}
	}

	// 1. Validate everything before writing anything.
	if erreurs := validerDonneesPython(&r); len(erreurs) > 0 {
		_ = sortieMigration(stdout, r, *jsonOut)
		return &codeSortie{code: 1, err: fmt.Errorf("données invalides, rien n'a été modifié : %v", erreurs)}
	}

	if *simulation {
		res, err := backup.MigrerDonneesVnVn1(r.DossierConfig, r.DossierDonnees, backup.WithModeTest(true))
		r.Migrations = res
		if err != nil {
			return &codeSortie{code: 1, err: err}
		}
		_, r.ChampsNonReconnus = configReecritureSansPerte(filepath.Join(r.DossierConfig, backup.NomConfig))
		return sortieMigration(stdout, r, *jsonOut)
	}

	// 2. Encrypted safety backup (the ".bak" of the roadmap), restorable with
	//    `backup restore`.
	sauvegarde, err := backup.GenererBackupComplet(context.Background(), backup.OptionsBackup{
		RepertoireConfig: r.DossierConfig, RepertoireDonnees: r.DossierDonnees,
		RepertoireSortie: filepath.Join(r.DossierDonnees, "sauvegardes"),
		InclureConfig:    true, InclureJournal: true, InclureCoffre: true, InclureModeles: true, InclureCertificats: true,
		Chiffrer: true, KeyPath: filepath.Join(r.DossierConfig, backup.NomCle),
	})
	if err != nil {
		return &codeSortie{code: 1, err: fmt.Errorf("sauvegarde de sécurité impossible, rien n'a été modifié : %w", err)}
	}
	r.Sauvegarde = sauvegarde.ArchiveChemin

	// 3. Data migrations (identifier format, journal columns, vault case).
	res, err := backup.MigrerDonneesVnVn1(r.DossierConfig, r.DossierDonnees)
	r.Migrations = res
	if err != nil {
		_ = sortieMigration(stdout, r, *jsonOut)
		return &codeSortie{code: 1, err: fmt.Errorf("migration interrompue (sauvegarde : %s) : %w", r.Sauvegarde, err)}
	}

	// 4. Rewrite the settings in the Go format, only if lossless.
	cheminConfig := filepath.Join(r.DossierConfig, backup.NomConfig)
	if r.Inventaire["config"] {
		var possible bool
		possible, r.ChampsNonReconnus = configReecritureSansPerte(cheminConfig)
		if possible {
			cfg, err := config.Load(cheminConfig)
			if err == nil {
				err = config.Save(cfg, cheminConfig)
			}
			if err != nil {
				return &codeSortie{code: 1, err: fmt.Errorf("réécriture de la configuration (sauvegarde : %s) : %w", r.Sauvegarde, err)}
			}
			r.ConfigReecrite = true
		} else {
			r.Avertissements = append(r.Avertissements,
				"configuration laissée telle quelle : des champs ne sont pas encore gérés par la version Go")
		}
	}
	return sortieMigration(stdout, r, *jsonOut)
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
			echec("cle", fmt.Errorf("%d octets au lieu de 32", len(cle)))
		} else {
			r.Validation["cle"] = "ok"
		}
	}

	cheminCoffre := filepath.Join(r.DossierDonnees, backup.NomCoffre)
	if existe("coffre", cheminCoffre) {
		if !r.Inventaire["cle"] {
			echec("coffre", errors.New("secret.key absent : le coffre ne pourrait pas être relu"))
		} else if v, err := vault.New(cheminCoffre, cheminCle); err != nil {
			echec("coffre", err)
		} else {
			n, err := v.Count()
			_ = v.Close()
			if err != nil {
				echec("coffre", err)
			} else {
				r.Validation["coffre"] = fmt.Sprintf("ok (%d entrée(s))", n)
			}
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

// compterActions reads the journal without altering its schema.
func compterActions(chemin string) (int, error) {
	abs, err := filepath.Abs(chemin)
	if err != nil {
		return 0, err
	}
	p := filepath.ToSlash(abs)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // Windows drive letter
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: p, RawQuery: "mode=ro"}).String())
	if err != nil {
		return 0, err
	}
	defer db.Close()
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM actions").Scan(&n); err != nil {
		return 0, fmt.Errorf("table actions illisible: %w", err)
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
	var original map[string]json.RawMessage
	if err := json.Unmarshal(brut, &original); err != nil {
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
	var champsGo map[string]json.RawMessage
	if err := json.Unmarshal(reecrit, &champsGo); err != nil {
		return false, nil
	}
	var perdus []string
	for cle := range original {
		if _, ok := champsGo[cle]; !ok {
			perdus = append(perdus, cle)
		}
	}
	sort.Strings(perdus)
	return len(perdus) == 0, perdus
}

func sortieMigration(stdout io.Writer, r rapportMigration, jsonOut bool) error {
	if jsonOut {
		return ecrireJSON(stdout, r)
	}
	if r.Simulation {
		fmt.Fprintln(stdout, "Simulation : aucune donnée modifiée.")
	}
	fmt.Fprintf(stdout, "Configuration : %s\nDonnées       : %s\n", r.DossierConfig, r.DossierDonnees)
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
		fmt.Fprintf(stdout, "Sauvegarde de sécurité : %s\n", r.Sauvegarde)
	}
	if m := r.Migrations; m != nil {
		switch {
		case m.DejaMigre:
			fmt.Fprintf(stdout, "Données déjà en version %d.\n", m.VersionDepart)
		case r.Simulation:
			fmt.Fprintf(stdout, "Migrations à appliquer : %v\n", m.MigrationsEnAttente)
		default:
			fmt.Fprintf(stdout, "Migrations appliquées : %v (version %d → %d)\n", m.MigrationsAppliquees, m.VersionDepart, m.VersionArrivee)
		}
	}
	if r.ConfigReecrite {
		fmt.Fprintln(stdout, "Configuration réécrite au format Go.")
	}
	if len(r.ChampsNonReconnus) > 0 {
		fmt.Fprintf(stdout, "Champs non gérés par la version Go : %v\n", r.ChampsNonReconnus)
	}
	for _, a := range r.Avertissements {
		fmt.Fprintf(stdout, "  ⚠ %s\n", a)
	}
	return nil
}
