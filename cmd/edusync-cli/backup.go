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

// cmdBackup handles the backup / restore of the local data (M32).
func cmdBackup(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return &codeSortie{code: 2, err: errors.New("missing subcommand: create, verify or restore")}
	}
	switch args[0] {
	case "create":
		return cmdBackupCreate(args[1:], stdout, stderr)
	case "verify":
		return cmdBackupVerify(args[1:], stdout)
	case "restore":
		return cmdBackupRestore(args[1:], stdout)
	default:
		return &codeSortie{code: 2, err: fmt.Errorf("unknown subcommand %q", args[0])}
	}
}

// motDePasseBackup returns the archive password from --password or stdin.
func motDePasseBackup(valeur string, depuisStdin bool) (string, error) {
	if !depuisStdin {
		return valeur, nil
	}
	donnees, err := io.ReadAll(os.Stdin)
	if err != nil {
		return "", &codeSortie{code: 1, err: fmt.Errorf("reading the standard input: %w", err)}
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
			return nil, fmt.Errorf("unknown section %q (expected: configuration, journal, coffre, modeles, certificats, rgpd)", s)
		}
		exclues[s] = true
	}
	return exclues, nil
}

func cmdBackupCreate(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("backup create", flag.ContinueOnError)
	sortie := fs.String("out", "", "destination folder (default: <data>/sauvegardes)")
	exclure := fs.String("exclude", "", "sections to exclude, comma-separated")
	chiffrer := fs.Bool("encrypt", false, "encrypt with the local key (archive not portable)")
	motDePasse := fs.String("password", "", "password of the portable archive (prefer --password-stdin)")
	stdin := fs.Bool("password-stdin", false, "read the archive password from the standard input")
	cle := fs.String("key", "", "local key (default: secret.key in the configuration folder)")
	dossierConfig := fs.String("config-dir", "", "configuration folder (default: native)")
	dossierDonnees := fs.String("data-dir", "", "data folder (default: native)")
	jsonOut := fs.Bool("json", false, "JSON output")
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
			fmt.Fprintf(stderr, "warning: %v (default configuration backed up)\n", errCfg)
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
	fmt.Fprintf(stdout, "Backup created: %s\n", res.ArchiveChemin)
	fmt.Fprintf(stdout, "%d file(s), %d bytes, sections: %s\n", res.NbFichiers, res.TailleOctets, strings.Join(res.Inclus, ", "))
	for _, a := range res.Avertissements {
		fmt.Fprintf(stdout, "  ⚠ %s\n", a)
	}
	return nil
}

func cmdBackupVerify(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("backup verify", flag.ContinueOnError)
	motDePasse := fs.String("password", "", "archive password (prefer --password-stdin)")
	stdin := fs.Bool("password-stdin", false, "read the password from the standard input")
	cle := fs.String("key", "", "local key")
	jsonOut := fs.Bool("json", false, "JSON output")
	positionnels, err := parseAvecArgument(fs, args)
	if err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if len(positionnels) != 1 {
		return &codeSortie{code: 2, err: errors.New("usage: backup verify <archive>")}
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
		fmt.Fprintf(stdout, "Valid archive (verification: %v), %v file(s).\n", backup.VerificationEnglish(res["verification"]), res["nb_fichiers"])
	}
	if !valide {
		return &codeSortie{code: 1, err: fmt.Errorf("invalid archive: %v %v", res["erreur"], res["details"])}
	}
	return nil
}

func cmdBackupRestore(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("backup restore", flag.ContinueOnError)
	destination := fs.String("dest", "", "restore folder (default: native folders, requires --yes)")
	motDePasse := fs.String("password", "", "archive password (prefer --password-stdin)")
	stdin := fs.Bool("password-stdin", false, "read the password from the standard input")
	cle := fs.String("key", "", "local key")
	migrer := fs.Bool("migrate", true, "apply the data migrations after the restore")
	oui := fs.Bool("yes", false, "confirm overwriting the native folders")
	jsonOut := fs.Bool("json", false, "JSON output")
	positionnels, err := parseAvecArgument(fs, args)
	if err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if len(positionnels) != 1 {
		return &codeSortie{code: 2, err: errors.New("usage: backup restore <archive> [--dest folder]")}
	}
	if *destination == "" && !*oui {
		return &codeSortie{code: 2, err: errors.New("restoring to the native folders overwrites the current configuration: add --yes, or --dest for another folder")}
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
		fmt.Fprintf(stdout, "Restore to %s: %d item(s).\n", res.Destination, len(res.ElementsRestores))
		for _, a := range res.Avertissements {
			fmt.Fprintf(stdout, "  ⚠ %s\n", a)
		}
	}
	if !res.Reussite {
		return &codeSortie{code: 1, err: fmt.Errorf("restore failed: %s", strings.Join(res.Erreurs, " ; "))}
	}
	return nil
}
