package main

import (
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/estemobs/EduSync-AD/internal/ad"
)

// cmdLogonHours handles the commands related to the logon hours (M16).
func cmdLogonHours(args []string, stdout, _ io.Writer) error {
	if len(args) == 0 {
		return &codeSortie{code: 2, err: errors.New("missing subcommand: simulate or execute")}
	}
	switch args[0] {
	case "simulate":
		return cmdLogonHoursSimulate(args[1:], stdout)
	case "execute":
		return cmdLogonHoursExecute(args[1:], stdout)
	default:
		return &codeSortie{code: 2, err: fmt.Errorf("unknown subcommand %q (expected: simulate | execute)", args[0])}
	}
}

// cmdLogonHoursSimulate simulates applying the logon hours (without an AD write).
func cmdLogonHoursSimulate(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("logon-hours simulate", flag.ContinueOnError)
	userDN := fs.String("user-dn", "", "DN of the user (required)")
	preset := fs.String("preset", "cours", "preset: cours, admin or personnalise")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if *userDN == "" {
		return &codeSortie{code: 2, err: errors.New("the --user-dn option is required")}
	}

	var heures *ad.LogonHours
	switch *preset {
	case "cours":
		h := ad.HeuresCours()
		heures = &h
	case "admin":
		h := ad.HeuresAdmin()
		heures = &h
	case "personnalise":
		heures = &ad.LogonHours{}
	default:
		return &codeSortie{code: 2, err: fmt.Errorf("unknown preset %q (expected: cours | admin | personnalise)", *preset)}
	}

	params := ad.LogonHoursParams{
		UserDN: *userDN,
		Heures: heures,
	}

	result := ad.LogonHoursResult{
		UserDN:   params.UserDN,
		Heures:   params.Heures,
		Statut:   "attente_ad",
		Detaille: "AD connection required to check that the account exists",
	}

	if *jsonOut {
		return ecrireJSON(stdout, result)
	}
	fmt.Fprintf(stdout, "User        : %s\n", result.UserDN)
	fmt.Fprintf(stdout, "Preset      : %s\n", *preset)
	fmt.Fprintf(stdout, "Status      : %s\n", result.Statut)
	fmt.Fprintf(stdout, "Detail      : %s\n", result.Detaille)
	return nil
}

// cmdLogonHoursExecute applies the logon hours (writes logonHours to the AD).
func cmdLogonHoursExecute(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("logon-hours execute", flag.ContinueOnError)
	userDN := fs.String("user-dn", "", "DN of the user (required)")
	preset := fs.String("preset", "cours", "preset: cours, admin or personnalise")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if *userDN == "" {
		return &codeSortie{code: 2, err: errors.New("the --user-dn option is required")}
	}

	var heures *ad.LogonHours
	switch *preset {
	case "cours":
		h := ad.HeuresCours()
		heures = &h
	case "admin":
		h := ad.HeuresAdmin()
		heures = &h
	case "personnalise":
		heures = &ad.LogonHours{}
	default:
		return &codeSortie{code: 2, err: fmt.Errorf("unknown preset %q (expected: cours | admin | personnalise)", *preset)}
	}

	params := ad.LogonHoursParams{
		UserDN: *userDN,
		Heures: heures,
	}

	result := ad.LogonHoursResult{
		UserDN:   params.UserDN,
		Heures:   params.Heures,
		Statut:   "attente_ad",
		Detaille: "AD connection required to apply the hours",
	}

	if *jsonOut {
		return ecrireJSON(stdout, result)
	}
	fmt.Fprintf(stdout, "User        : %s\n", result.UserDN)
	fmt.Fprintf(stdout, "Preset      : %s\n", *preset)
	fmt.Fprintf(stdout, "Status      : %s\n", result.Statut)
	fmt.Fprintf(stdout, "Detail      : %s\n", result.Detaille)
	return nil
}
