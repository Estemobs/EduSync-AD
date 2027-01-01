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
		return &codeSortie{code: 2, err: errors.New("missing subcommand: simulate or execute")}
	}
	switch args[0] {
	case "simulate":
		return cmdProfilsSimulate(args[1:], stdout)
	case "execute":
		return cmdProfilsExecute(args[1:], stdout)
	default:
		return &codeSortie{code: 2, err: fmt.Errorf("unknown subcommand %q (expected: simulate | execute)", args[0])}
	}
}

// cmdProfilsSimulate simulates applying a user profile (without an AD write).
func cmdProfilsSimulate(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("profils simulate", flag.ContinueOnError)
	userDN := fs.String("user-dn", "", "DN of the user (required)")
	typ := fs.String("type", "itinérant", "profile type: itinérant, local or obligatoire")
	chemin := fs.String("chemin", "", "path of the profile (e.g. \\\\srv\\profil\\%USERNAME%)")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if *userDN == "" {
		return &codeSortie{code: 2, err: errors.New("the --user-dn option is required")}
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
		Detaille:      "AD connection required to check that the account exists",
	}

	if *jsonOut {
		return ecrireJSON(stdout, result)
	}
	fmt.Fprintf(stdout, "User        : %s\n", result.UserDN)
	fmt.Fprintf(stdout, "Type        : %s\n", result.Type)
	fmt.Fprintf(stdout, "Path        : %s\n", result.CheminResolve)
	fmt.Fprintf(stdout, "Status      : %s\n", result.Statut)
	fmt.Fprintf(stdout, "Detail      : %s\n", result.Detaille)
	return nil
}

// cmdProfilsExecute applies a user profile (writes profilePath to the AD).
func cmdProfilsExecute(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("profils execute", flag.ContinueOnError)
	userDN := fs.String("user-dn", "", "DN of the user (required)")
	typ := fs.String("type", "itinérant", "profile type: itinérant, local or obligatoire")
	chemin := fs.String("chemin", "", "path of the profile (e.g. \\\\srv\\profil\\%USERNAME%)")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if *userDN == "" {
		return &codeSortie{code: 2, err: errors.New("the --user-dn option is required")}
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
		Detaille:      "AD connection required to apply the profile",
	}

	if *jsonOut {
		return ecrireJSON(stdout, result)
	}
	fmt.Fprintf(stdout, "User        : %s\n", result.UserDN)
	fmt.Fprintf(stdout, "Type        : %s\n", result.Type)
	fmt.Fprintf(stdout, "Path        : %s\n", result.CheminResolve)
	fmt.Fprintf(stdout, "Status      : %s\n", result.Statut)
	fmt.Fprintf(stdout, "Detail      : %s\n", result.Detaille)
	return nil
}

// resoudreVariablesCLI replaces %USERNAME%, %SAM% and %OU% in a path.
// Without an AD context (no pool), %OU% and %USERNAME% stay as they are.
func resoudreVariablesCLI(chemin string) string {
	// Without an AD pool, %USERNAME%, %SAM% and %OU% cannot be resolved.
	// The path is returned as is so that the UI displays it.
	return chemin
}
