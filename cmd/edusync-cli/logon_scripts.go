package main

import (
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/estemobs/EduSync-AD/internal/ad"
)

// cmdLogonScripts handles the commands related to the logon scripts (M15).
func cmdLogonScripts(args []string, stdout, _ io.Writer) error {
	if len(args) == 0 {
		return &codeSortie{code: 2, err: errors.New("missing subcommand: simulate or execute")}
	}
	switch args[0] {
	case "simulate":
		return cmdLogonScriptsSimulate(args[1:], stdout)
	case "execute":
		return cmdLogonScriptsExecute(args[1:], stdout)
	default:
		return &codeSortie{code: 2, err: fmt.Errorf("unknown subcommand %q (expected: simulate | execute)", args[0])}
	}
}

// cmdLogonScriptsSimulate simulates applying a script (without an AD write).
func cmdLogonScriptsSimulate(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("logon-scripts simulate", flag.ContinueOnError)
	userDN := fs.String("user-dn", "", "DN of the user (required)")
	script := fs.String("script", "", "file of the NETLOGON share, for example connexion.bat (required)")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if *userDN == "" {
		return &codeSortie{code: 2, err: errors.New("the --user-dn option is required")}
	}

	params := ad.ScriptParams{
		UserDN: *userDN,
		Script: *script,
	}
	if err := params.Validate(); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	result := ad.ScriptResult{
		UserDN:   params.UserDN,
		Script:   params.Script,
		Statut:   "attente_ad",
		Detaille: "AD connection required to check that the account exists",
	}

	if *jsonOut {
		return ecrireJSON(stdout, result)
	}
	fmt.Fprintf(stdout, "User        : %s\n", result.UserDN)
	fmt.Fprintf(stdout, "Script      : %s\n", result.Script)
	fmt.Fprintf(stdout, "Status      : %s\n", result.Statut)
	fmt.Fprintf(stdout, "Detail      : %s\n", result.Detaille)
	return nil
}

// cmdLogonScriptsExecute applies a script (writes scriptPath to the AD).
func cmdLogonScriptsExecute(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("logon-scripts execute", flag.ContinueOnError)
	userDN := fs.String("user-dn", "", "DN of the user (required)")
	script := fs.String("script", "", "file of the NETLOGON share, for example connexion.bat (required)")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if *userDN == "" {
		return &codeSortie{code: 2, err: errors.New("the --user-dn option is required")}
	}

	params := ad.ScriptParams{
		UserDN: *userDN,
		Script: *script,
	}
	if err := params.Validate(); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	result := ad.ScriptResult{
		UserDN:   params.UserDN,
		Script:   params.Script,
		Statut:   "attente_ad",
		Detaille: "AD connection required to apply the script",
	}

	if *jsonOut {
		return ecrireJSON(stdout, result)
	}
	fmt.Fprintf(stdout, "User        : %s\n", result.UserDN)
	fmt.Fprintf(stdout, "Script      : %s\n", result.Script)
	fmt.Fprintf(stdout, "Status      : %s\n", result.Statut)
	fmt.Fprintf(stdout, "Detail      : %s\n", result.Detaille)
	return nil
}
