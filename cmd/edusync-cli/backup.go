package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/estemobs/EduSync-AD/internal/backup"
	"github.com/estemobs/EduSync-AD/internal/config"
)

// cmdBackup gère la sauvegarde / restauration des données locales (M32).
func cmdBackup(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return &codeSortie{code: 2, err: errors.New("sous-commande manquante : « create », « verify » ou « restore »")}
	}
	switch args[0] {
	case "create":
		return cmdBackupCreate(args[1:], stdout, stderr)
	case "verify":
		return cmdBackupVerify(args[1:], stdout)
	case "restore":
		return cmdBackupRestore(args[1:], stdout)
	default:
		return &codeSortie{code: 2, err: fmt.Errorf("sous-commande inconnue %q", args[0])}
	}
}

// motDePasseBackup returns the archive password from --password or stdin.
func motDePasseBackup(valeur string, depuisStdin bool) (string, error) {
	if !depuisStdin {
		return valeur, nil
	}
	donnees, err := io.ReadAll(os.Stdin)
	if err != nil {
		return "", &codeSortie{code: 1, err: fmt.Errorf("lecture de l'entrée standard: %w", err)}
	}
	return strings.TrimRight(string(donnees), "\r\n"), nil
}

// parseAvecArgument parses flags placed before or after a single positional
// argument (`verify <archive> --password x`), which flag.Parse alone stops at.
func parseAvecArgument(fs *flag.FlagSet, args []string) ([]string, error) {
	var positionnels []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			return positionnels, nil
		}
		positionnels = append(positionnels, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

// sectionsExclues parses --exclude (comma-separated section names).
func sectionsExclues(valeur string) (map[string]bool, error) {
	exclues := map[string]bool{}
	connues := map[string]bool{}
	for _, s := range backup.Sections {
		connues[s] = true
	}
	for _, s := range strings.Split(valeur, ",") {
		s = strings.TrimSpace(strings.ToLower(s))
		if s == "" {
			continue
		}
		if !connues[s] || s == backup.SectionMeta {
			return nil, fmt.Errorf("section inconnue %q (attendu : configuration, journal, coffre, modeles, certificats, rgpd)", s)
		}
		exclues[s] = true
	}
	return exclues, nil
}

func cmdBackupCreate(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("backup create", flag.ContinueOnError)
	sortie := fs.String("out", "", "dossier de destination (défaut : <données>/sauvegardes)")
	exclure := fs.String("exclude", "", "sections à exclure, séparées par des virgules")
	chiffrer := fs.Bool("encrypt", false, "chiffrer avec la clé locale (archive non portable)")
	motDePasse := fs.String("password", "", "mot de passe d'archive portable (préférer --password-stdin)")
	stdin := fs.Bool("password-stdin", false, "lire le mot de passe d'archive sur l'entrée standard")
	cle := fs.String("key", "", "clé locale (défaut : secret.key du dossier de configuration)")
	dossierConfig := fs.String("config-dir", "", "dossier de configuration (défaut : natif)")
	dossierDonnees := fs.String("data-dir", "", "dossier de données (défaut : natif)")
	jsonOut := fs.Bool("json", false, "sortie JSON")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	exclues, err := sectionsExclues(*exclure)
	if err != nil {
		return &codeSortie{code: 2, err: err}
	}
	mdp, err := motDePasseBackup(*motDePasse, *stdin)
	if err != nil {
		return err
	}

	opts := backup.OptionsBackup{
		RepertoireConfig:   *dossierConfig,
		RepertoireDonnees:  *dossierDonnees,
		RepertoireSortie:   *sortie,
		InclureConfig:      !exclues[backup.SectionConfiguration],
		InclureJournal:     !exclues[backup.SectionJournal],
		InclureCoffre:      !exclues[backup.SectionCoffre],
		InclureModeles:     !exclues[backup.SectionModeles],
		InclureCertificats: !exclues[backup.SectionCertificats],
		InclureRGPD:        !exclues[backup.SectionRGPD],
		Chiffrer:           *chiffrer,
		MotDePasse:         mdp,
		KeyPath:            *cle,
	}
	if opts.InclureConfig {
		cheminConfig := ""
		if *dossierConfig != "" {
			cheminConfig = strings.TrimRight(*dossierConfig, "/\\") + string(os.PathSeparator) + "config.json"
		}
		cfg, errCfg := config.Load(cheminConfig)
		if errCfg != nil {
			fmt.Fprintf(stderr, "avertissement: %v (configuration par défaut sauvegardée)\n", errCfg)
		}
		opts.Config = &cfg
	}

	res, err := backup.GenererBackupComplet(context.Background(), opts)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	if *jsonOut {
		return ecrireJSON(stdout, res)
	}
	fmt.Fprintf(stdout, "Sauvegarde créée : %s\n", res.ArchiveChemin)
	fmt.Fprintf(stdout, "%d fichier(s), %d octets, sections : %s\n", res.NbFichiers, res.TailleOctets, strings.Join(res.Inclus, ", "))
	for _, a := range res.Avertissements {
		fmt.Fprintf(stdout, "  ⚠ %s\n", a)
	}
	return nil
}

func cmdBackupVerify(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("backup verify", flag.ContinueOnError)
	motDePasse := fs.String("password", "", "mot de passe d'archive (préférer --password-stdin)")
	stdin := fs.Bool("password-stdin", false, "lire le mot de passe sur l'entrée standard")
	cle := fs.String("key", "", "clé locale")
	jsonOut := fs.Bool("json", false, "sortie JSON")
	positionnels, err := parseAvecArgument(fs, args)
	if err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if len(positionnels) != 1 {
		return &codeSortie{code: 2, err: errors.New("usage : backup verify <archive>")}
	}
	mdp, err := motDePasseBackup(*motDePasse, *stdin)
	if err != nil {
		return err
	}
	res := backup.VerifierIntegriteBackup(positionnels[0], mdp, *cle)
	valide, _ := res["valide"].(bool)
	if *jsonOut {
		if err := ecrireJSON(stdout, res); err != nil {
			return err
		}
	} else if valide {
		fmt.Fprintf(stdout, "Archive valide (vérification %v), %v fichier(s).\n", res["verification"], res["nb_fichiers"])
	}
	if !valide {
		return &codeSortie{code: 1, err: fmt.Errorf("archive invalide : %v %v", res["erreur"], res["details"])}
	}
	return nil
}

func cmdBackupRestore(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("backup restore", flag.ContinueOnError)
	destination := fs.String("dest", "", "dossier de restauration (défaut : dossiers natifs, exige --yes)")
	motDePasse := fs.String("password", "", "mot de passe d'archive (préférer --password-stdin)")
	stdin := fs.Bool("password-stdin", false, "lire le mot de passe sur l'entrée standard")
	cle := fs.String("key", "", "clé locale")
	migrer := fs.Bool("migrate", true, "appliquer les migrations de données après restauration")
	oui := fs.Bool("yes", false, "confirmer l'écrasement des dossiers natifs")
	jsonOut := fs.Bool("json", false, "sortie JSON")
	positionnels, err := parseAvecArgument(fs, args)
	if err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if len(positionnels) != 1 {
		return &codeSortie{code: 2, err: errors.New("usage : backup restore <archive> [--dest dossier]")}
	}
	if *destination == "" && !*oui {
		return &codeSortie{code: 2, err: errors.New("restaurer dans les dossiers natifs écrase la configuration actuelle : ajouter --yes, ou --dest pour un autre dossier")}
	}
	mdp, err := motDePasseBackup(*motDePasse, *stdin)
	if err != nil {
		return err
	}
	res, err := backup.RestorerDansNouvelleMachine(context.Background(), backup.OptionsRestore{
		CheminArchive:       positionnels[0],
		MotDePasse:          mdp,
		CheminDestination:   *destination,
		KeyPath:             *cle,
		AppliquerMigrations: *migrer,
	})
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	if *jsonOut {
		if err := ecrireJSON(stdout, res); err != nil {
			return err
		}
	} else {
		fmt.Fprintf(stdout, "Restauration vers %s : %d élément(s).\n", res.Destination, len(res.ElementsRestores))
		for _, a := range res.Avertissements {
			fmt.Fprintf(stdout, "  ⚠ %s\n", a)
		}
	}
	if !res.Reussite {
		return &codeSortie{code: 1, err: fmt.Errorf("restauration échouée : %s", strings.Join(res.Erreurs, " ; "))}
	}
	return nil
}
