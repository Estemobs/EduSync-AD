package main

import (
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/estemobs/EduSync-AD/internal/ad"
	"github.com/estemobs/EduSync-AD/internal/audit"
)

// resultatDepart is the structured report of a departure operation.
type resultatDepart struct {
	UserDN         string `json:"user_dn"`
	SAMAccountName string `json:"sam_account_name,omitempty"`
	DisplayName    string `json:"display_name,omitempty"`
	Mode           string `json:"mode"`
	DelaiJours     int    `json:"delai_jours"`
	Statut         string `json:"statut"`
	Detail         string `json:"detail"`
}

// cmdDepart simulates or executes a departure (disable / enable again).
// Without a real AD connection, only the validation of the parameters is possible.
func cmdDepart(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return &codeSortie{code: 2, err: errors.New("missing subcommand: simulate or pending")}
	}

	switch args[0] {
	case "simulate":
		return cmdDepartSimulate(args[1:], stdout, stderr)
	case "pending":
		return cmdDepartPending(args[1:], stdout, stderr)
	default:
		return &codeSortie{code: 2, err: fmt.Errorf("unknown subcommand %q (expected: simulate | pending)", args[0])}
	}
}

// cmdDepartSimulate validates the parameters of a departure without touching the AD.
func cmdDepartSimulate(args []string, stdout, _ io.Writer) error {
	fs := flag.NewFlagSet("departs simulate", flag.ContinueOnError)
	userDN := fs.String("user-dn", "", "DN of the user (required)")
	mode := fs.String("mode", "immediat", "mode: immediat, differe or restaurer")
	delai := fs.Int("delai-jours", 0, "delay before the purge, in days (default 30 if deferred)")
	motif := fs.String("motif", "", "reason for the departure")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if *userDN == "" {
		return &codeSortie{code: 2, err: errors.New("the --user-dn option is required")}
	}

	params := ad.DepartParams{
		UserDN:     *userDN,
		Mode:       ad.DepartMode(*mode),
		DelaiJours: *delai,
		Motif:      *motif,
	}
	if err := params.Validate(); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	// Without an AD pool, the existence of the account cannot be checked.
	// Report that the simulation needs an AD connection.
	res := resultatDepart{
		UserDN:     params.UserDN,
		Mode:       string(params.Mode),
		DelaiJours: params.DelaiJours,
		Statut:     "attente_ad",
		Detail:     "AD connection required to check that the account exists (use the UI or the pool)",
	}

	if *jsonOut {
		var out []resultatDepart
		out = append(out, res)
		return ecrireJSON(stdout, out)
	}
	fmt.Fprintf(stdout, "User        : %s\n", res.UserDN)
	fmt.Fprintf(stdout, "Mode        : %s\n", res.Mode)
	fmt.Fprintf(stdout, "Delay       : %d days\n", res.DelaiJours)
	fmt.Fprintf(stdout, "Status      : %s\n", res.Statut)
	fmt.Fprintf(stdout, "Detail      : %s\n", res.Detail)
	return nil
}

// cmdDepartPending handles the planned deletions of the audit log.
func cmdDepartPending(args []string, stdout, _ io.Writer) error {
	if len(args) == 0 {
		return &codeSortie{code: 2, err: errors.New("missing subcommand: list or purge")}
	}

	switch args[0] {
	case "list":
		return cmdDepartPendingList(args[1:], stdout)
	case "purge":
		return cmdDepartPendingPurge(args[1:], stdout)
	default:
		return &codeSortie{code: 2, err: fmt.Errorf("unknown subcommand %q (expected: list | purge)", args[0])}
	}
}

// cmdDepartPendingList lists the pending planned deletions.
func cmdDepartPendingList(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("departs pending list", flag.ContinueOnError)
	chemin := fs.String("f", "", "path of an alternative journal.db")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	l, err := audit.Open(*chemin)
	if err != nil {
		return err
	}
	defer l.Close() //nolint:errcheck

	pending, err := l.ListPendingDeletions()
	if err != nil {
		return err
	}

	if *jsonOut {
		if pending == nil {
			pending = []audit.PendingDeletion{}
		}
		return ecrireJSON(stdout, pending)
	}
	if len(pending) == 0 {
		fmt.Fprintln(stdout, "(no planned deletion)")
		return nil
	}
	for _, p := range pending {
		fmt.Fprintf(stdout, "%s  %-25s %-20s %-12s delai=%dj\n",
			p.MovedAt, p.UserDN, p.SAMAccountName, p.SessionID, p.DelaiJours)
	}
	return nil
}

// cmdDepartPendingPurge removes the expired planned deletions from the local
// list. The accounts themselves are deleted from the application.
func cmdDepartPendingPurge(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("departs pending purge", flag.ContinueOnError)
	chemin := fs.String("f", "", "path of an alternative journal.db")
	delai := fs.Int("delai-jours", 30, "delay after which the deletions are purged")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	l, err := audit.Open(*chemin)
	if err != nil {
		return err
	}
	defer l.Close() //nolint:errcheck

	n, err := l.PurgeExpiredDeletions(*delai)
	if err != nil {
		return err
	}

	if *jsonOut {
		type resultatPurge struct {
			Purgées    int64 `json:"purgees"`
			DelaiJours int   `json:"delai_jours"`
		}
		return ecrireJSON(stdout, resultatPurge{Purgées: n, DelaiJours: *delai})
	}
	fmt.Fprintf(stdout, "%d planned deletion(s) purged (delay > %d days)\n", n, *delai)
	return nil
}
