package main

import (
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/estemobs/EduSync-AD/internal/ad"
)

// cmdHomeDirs handles the commands related to the home folders (M17).
func cmdHomeDirs(args []string, stdout, _ io.Writer) error {
	if len(args) == 0 {
		return &codeSortie{code: 2, err: errors.New("missing subcommand: simulate or execute")}
	}
	switch args[0] {
	case "simulate":
		return cmdHomeDirsSimulate(args[1:], stdout)
	case "execute":
		return cmdHomeDirsExecute(args[1:], stdout)
	default:
		return &codeSortie{code: 2, err: fmt.Errorf("unknown subcommand %q (expected: simulate | execute)", args[0])}
	}
}

// cmdHomeDirsSimulate simulates applying a home folder (without an AD write).
func cmdHomeDirsSimulate(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("homedirs simulate", flag.ContinueOnError)
	userDN := fs.String("user-dn", "", "DN of the user (required)")
	typ := fs.String("type", "standard", "folder type: standard or personnalise")
	chemin := fs.String("chemin", "\\\\srv\\homes\\%USERNAME%", "path of the home folder")
	lettre := fs.String("lettre", "H", "drive letter")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if *userDN == "" {
		return &codeSortie{code: 2, err: errors.New("the --user-dn option is required")}
	}

	params := ad.HomeDirParams{
		UserDN:        *userDN,
		Type:          ad.HomeDirType(*typ),
		Chemin:        *chemin,
		LettreLecteur: *lettre,
	}

	result := ad.HomeDirResult{
		UserDN:        params.UserDN,
		Type:          params.Type,
		Chemin:        params.Chemin,
		LettreLecteur: params.LettreLecteur,
		Statut:        "attente_ad",
		Detaille:      "AD connection required to check that the account exists",
	}

	if *jsonOut {
		return ecrireJSON(stdout, result)
	}
	fmt.Fprintf(stdout, "User        : %s\n", result.UserDN)
	fmt.Fprintf(stdout, "Type        : %s\n", result.Type)
	fmt.Fprintf(stdout, "Path        : %s\n", result.Chemin)
	fmt.Fprintf(stdout, "Drive       : %s\n", result.LettreLecteur)
	fmt.Fprintf(stdout, "Status      : %s\n", result.Statut)
	fmt.Fprintf(stdout, "Detail      : %s\n", result.Detaille)
	return nil
}

// cmdHomeDirsExecute applies a home folder (writes homeDirectory and homeDrive).
func cmdHomeDirsExecute(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("homedirs execute", flag.ContinueOnError)
	userDN := fs.String("user-dn", "", "DN of the user (required)")
	typ := fs.String("type", "standard", "folder type: standard or personnalise")
	chemin := fs.String("chemin", "\\\\srv\\homes\\%USERNAME%", "path of the home folder")
	lettre := fs.String("lettre", "H", "drive letter")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if *userDN == "" {
		return &codeSortie{code: 2, err: errors.New("the --user-dn option is required")}
	}

	params := ad.HomeDirParams{
		UserDN:        *userDN,
		Type:          ad.HomeDirType(*typ),
		Chemin:        *chemin,
		LettreLecteur: *lettre,
	}

	result := ad.HomeDirResult{
		UserDN:        params.UserDN,
		Type:          params.Type,
		Chemin:        params.Chemin,
		LettreLecteur: params.LettreLecteur,
		Statut:        "attente_ad",
		Detaille:      "AD connection required to apply the home folder",
	}

	if *jsonOut {
		return ecrireJSON(stdout, result)
	}
	fmt.Fprintf(stdout, "User        : %s\n", result.UserDN)
	fmt.Fprintf(stdout, "Type        : %s\n", result.Type)
	fmt.Fprintf(stdout, "Path        : %s\n", result.Chemin)
	fmt.Fprintf(stdout, "Drive       : %s\n", result.LettreLecteur)
	fmt.Fprintf(stdout, "Status      : %s\n", result.Statut)
	fmt.Fprintf(stdout, "Detail      : %s\n", result.Detaille)
	return nil
}
