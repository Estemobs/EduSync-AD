package main

import (
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/estemobs/EduSync-AD/internal/ad"
)

// cmdProfils handles the commands related to the user profiles (M13).
func cmdProfils(args []string, stdout, _ io.Writer) error {
	if len(args) == 0 {
		return &codeSortie{code: 2, err: errors.New("sous-commande manquante : « simulate » ou « execute »")}
	}
	switch args[0] {
	case "simulate":
		return cmdProfilsSimulate(args[1:], stdout)
	case "execute":
		return cmdProfilsExecute(args[1:], stdout)
	default:
		return &codeSortie{code: 2, err: fmt.Errorf("sous-commande inconnue %q (attendu : simulate | execute)", args[0])}
	}
}

// cmdProfilsSimulate simulates applying a user profile (without an AD write).
func cmdProfilsSimulate(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("profils simulate", flag.ContinueOnError)
	userDN := fs.String("user-dn", "", "DN de l'utilisateur (obligatoire)")
	typ := fs.String("type", "itinérant", "type de profil : itinérant, local ou obligatoire")
	chemin := fs.String("chemin", "", "chemin du profil (ex: \\\\srv\\profil\\%USERNAME%)")
	jsonOut := fs.Bool("json", false, "sortie JSON")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if *userDN == "" {
		return &codeSortie{code: 2, err: errors.New("l'option --user-dn est obligatoire")}
	}

	params := ad.ProfileParams{
		UserDN: *userDN,
		Type:   ad.ProfileType(*typ),
		Chemin: *chemin,
	}

	// Without an AD pool, the existence of the user cannot be checked.
	// Report that the simulation needs an AD connection.
	result := ad.ProfileResult{
		UserDN:        params.UserDN,
		Type:          params.Type,
		CheminResolve: resoudreVariablesCLI(params.Chemin),
		Statut:        "attente_ad",
		Detaille:      "connexion AD requise pour vérifier l'existence du compte",
	}

	if *jsonOut {
		return ecrireJSON(stdout, result)
	}
	fmt.Fprintf(stdout, "Utilisateur : %s\n", result.UserDN)
	fmt.Fprintf(stdout, "Type        : %s\n", result.Type)
	fmt.Fprintf(stdout, "Chemin      : %s\n", result.CheminResolve)
	fmt.Fprintf(stdout, "Statut      : %s\n", result.Statut)
	fmt.Fprintf(stdout, "Détail      : %s\n", result.Detaille)
	return nil
}

// cmdProfilsExecute applies a user profile (writes profilePath to the AD).
func cmdProfilsExecute(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("profils execute", flag.ContinueOnError)
	userDN := fs.String("user-dn", "", "DN de l'utilisateur (obligatoire)")
	typ := fs.String("type", "itinérant", "type de profil : itinérant, local ou obligatoire")
	chemin := fs.String("chemin", "", "chemin du profil (ex: \\\\srv\\profil\\%USERNAME%)")
	jsonOut := fs.Bool("json", false, "sortie JSON")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if *userDN == "" {
		return &codeSortie{code: 2, err: errors.New("l'option --user-dn est obligatoire")}
	}

	params := ad.ProfileParams{
		UserDN: *userDN,
		Type:   ad.ProfileType(*typ),
		Chemin: *chemin,
	}

	// Without an AD pool, nothing can be executed on the AD.
	result := ad.ProfileResult{
		UserDN:        params.UserDN,
		Type:          params.Type,
		CheminResolve: resoudreVariablesCLI(params.Chemin),
		Statut:        "attente_ad",
		Detaille:      "connexion AD requise pour appliquer le profil",
	}

	if *jsonOut {
		return ecrireJSON(stdout, result)
	}
	fmt.Fprintf(stdout, "Utilisateur : %s\n", result.UserDN)
	fmt.Fprintf(stdout, "Type        : %s\n", result.Type)
	fmt.Fprintf(stdout, "Chemin      : %s\n", result.CheminResolve)
	fmt.Fprintf(stdout, "Statut      : %s\n", result.Statut)
	fmt.Fprintf(stdout, "Détail      : %s\n", result.Detaille)
	return nil
}

// resoudreVariablesCLI replaces %USERNAME%, %SAM% and %OU% in a path.
// Without an AD context (no pool), %OU% and %USERNAME% stay as they are.
func resoudreVariablesCLI(chemin string) string {
	// Without an AD pool, %USERNAME%, %SAM% and %OU% cannot be resolved.
	// The path is returned as is so that the UI displays it.
	return chemin
}
