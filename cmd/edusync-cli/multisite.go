package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/estemobs/EduSync-AD/internal/multisite"
)

// cmdMultisite handles the multi-site / multi-domain commands (M25).
func cmdMultisite(args []string, stdout, _ io.Writer) error {
	if len(args) == 0 {
		return &codeSortie{code: 2, err: errors.New("missing subcommand: list, add, remove, import-legacy or ensure")}
	}
	switch args[0] {
	case "list":
		return cmdMultisiteList(args[1:], stdout)
	case "add":
		return cmdMultisiteAdd(args[1:], stdout)
	case "remove":
		return cmdMultisiteRemove(args[1:], stdout)
	case "import-legacy":
		return cmdMultisiteImportLegacy(args[1:], stdout)
	case "ensure":
		return cmdMultisiteEnsure(args[1:], stdout)
	default:
		return &codeSortie{code: 2, err: fmt.Errorf("unknown subcommand %q", args[0])}
	}
}

// optionsMultisite declares the paths of the sites file and of the key.
func optionsMultisite(fs *flag.FlagSet) (*string, *string) {
	fichier := fs.String("file", "", "path of domaines.json (default: shared)")
	cle := fs.String("key", "", "path of the secret.key key (default: shared)")
	return fichier, cle
}

func cmdMultisiteList(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("multisite list", flag.ContinueOnError)
	fichier, cle := optionsMultisite(fs)
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	profils, err := multisite.ChargerSites(*fichier, *cle)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	if *jsonOut {
		return ecrireJSON(stdout, profils)
	}
	for _, profil := range profils {
		fmt.Fprintf(stdout, "%s\t%s\n", profil.ID, profil.DisplayName())
	}
	return nil
}

func cmdMultisiteAdd(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("multisite add", flag.ContinueOnError)
	fichier, cle := optionsMultisite(fs)
	label := fs.String("label", "", "label of the site (required)")
	domain := fs.String("domain", "", "domain name (required)")
	controleur := fs.String("controller", "", "domain controller")
	utilisateur := fs.String("username", "", "connection identifier")
	motDePasse := fs.String("password", "", "password (if remembered)")
	memoriser := fs.Bool("remember", false, "remember the password")
	verifierCert := fs.Bool("verify-cert", true, "verify the certificate of the controller")
	caCert := fs.String("ca-cert", "", "path of the authority certificate")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if strings.TrimSpace(*label) == "" || strings.TrimSpace(*domain) == "" {
		return &codeSortie{code: 2, err: errors.New("--label and --domain are required")}
	}

	profils, err := multisite.ChargerSites(*fichier, *cle)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	profil := multisite.NouveauProfil(*label, *domain,
		multisite.AvecControleur(*controleur),
		multisite.AvecIdentifiant(*utilisateur),
		multisite.AvecMotDePasse(*motDePasse, *memoriser),
		multisite.AvecVerificationCertificat(*verifierCert),
		multisite.AvecCACert(*caCert),
		multisite.AvecExistants(profils),
	)
	if errs := profil.Validate(); len(errs) > 0 {
		return &codeSortie{code: 2, err: fmt.Errorf("invalid profile: %s", strings.Join(errs, " "))}
	}
	profils = append(profils, profil)
	if err := multisite.SauvegarderSites(profils, *fichier, *cle); err != nil {
		return &codeSortie{code: 1, err: err}
	}
	if *jsonOut {
		return ecrireJSON(stdout, profil)
	}
	fmt.Fprintf(stdout, "Site added: %s (%s)\n", profil.DisplayName(), profil.ID)
	return nil
}

func cmdMultisiteRemove(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("multisite remove", flag.ContinueOnError)
	fichier, cle := optionsMultisite(fs)
	id := fs.String("id", "", "identifier of the site (required)")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if strings.TrimSpace(*id) == "" {
		return &codeSortie{code: 2, err: errors.New("--id is required")}
	}
	profils, err := multisite.ChargerSites(*fichier, *cle)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	restants := make([]multisite.ProfilDomaine, 0, len(profils))
	supprimes := 0
	for _, profil := range profils {
		if profil.ID == *id {
			supprimes++
			continue
		}
		restants = append(restants, profil)
	}
	if supprimes == 0 {
		return &codeSortie{code: 1, err: fmt.Errorf("no site with the identifier %s", *id)}
	}
	if err := multisite.SauvegarderSites(restants, *fichier, *cle); err != nil {
		return &codeSortie{code: 1, err: err}
	}
	if *jsonOut {
		return ecrireJSON(stdout, map[string]any{"supprimes": supprimes, "restants": len(restants)})
	}
	fmt.Fprintf(stdout, "Site deleted (%d left).\n", len(restants))
	return nil
}

func cmdMultisiteImportLegacy(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("multisite import-legacy", flag.ContinueOnError)
	fichier, cle := optionsMultisite(fs)
	herite := fs.String("legacy", "", "path of connection.local.json (default: shared)")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	profil, err := multisite.ImporterConnexionHeritee(*fichier, *cle, *herite)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	if profil == nil {
		if *jsonOut {
			return ecrireJSON(stdout, nil)
		}
		fmt.Fprintln(stdout, "No remembered connection to import.")
		return nil
	}
	profils, err := multisite.ChargerSites(*fichier, *cle)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	profils = append(profils, *profil)
	if err := multisite.SauvegarderSites(profils, *fichier, *cle); err != nil {
		return &codeSortie{code: 1, err: err}
	}
	if *jsonOut {
		return ecrireJSON(stdout, *profil)
	}
	fmt.Fprintf(stdout, "Site imported: %s (%s)\n", profil.DisplayName(), profil.ID)
	return nil
}

func cmdMultisiteEnsure(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("multisite ensure", flag.ContinueOnError)
	fichier, cle := optionsMultisite(fs)
	herite := fs.String("legacy", "", "path of connection.local.json (default: shared)")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	profils := multisite.AssurerSites(*fichier, *cle, *herite, func(message string) {
		fmt.Fprintln(stdout, message)
	})
	if *jsonOut {
		return ecrireJSON(stdout, profils)
	}
	for _, profil := range profils {
		fmt.Fprintf(stdout, "%s\t%s\n", profil.ID, profil.DisplayName())
	}
	return nil
}
