package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/estemobs/EduSync-AD/internal/vault"
)

// cmdVault handles the local password vault.
func cmdVault(args []string, stdout, _ io.Writer) error {
	if len(args) == 0 {
		return &codeSortie{code: 2, err: errors.New("missing subcommand: set, get, has, delete, list, count or clear")}
	}
	switch args[0] {
	case "set":
		return cmdVaultSet(args[1:], stdout)
	case "get":
		return cmdVaultGet(args[1:], stdout)
	case "has":
		return cmdVaultHas(args[1:], stdout)
	case "delete":
		return cmdVaultDelete(args[1:], stdout)
	case "list":
		return cmdVaultList(args[1:], stdout)
	case "count":
		return cmdVaultCount(args[1:], stdout)
	case "clear":
		return cmdVaultClear(args[1:], stdout)
	default:
		return &codeSortie{code: 2, err: fmt.Errorf("unknown subcommand %q", args[0])}
	}
}

// ouvrirCoffre opens the shared vault (or an explicit path).
func ouvrirCoffre(chemin, cle string) (*vault.Vault, error) {
	v, err := vault.New(chemin, cle)
	if err != nil {
		return nil, &codeSortie{code: 1, err: err}
	}
	return v, nil
}

// cheminVault returns the path of the vault: explicit option or else the default.
func cheminVault(explicite string) (string, error) {
	if explicite != "" {
		return explicite, nil
	}
	return vault.CheminParDefaut()
}

func cmdVaultSet(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("vault set", flag.ContinueOnError)
	sam := fs.String("sam", "", "identifier of the account (required)")
	motDePasse := fs.String("password", "", "password (prefer --password-stdin)")
	stdin := fs.Bool("password-stdin", false, "read the password from the standard input")
	chemin := fs.String("vault", "", "path of the vault (default: shared)")
	cle := fs.String("key", "", "path of the key (default: shared secret.key)")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if strings.TrimSpace(*sam) == "" {
		return &codeSortie{code: 2, err: errors.New("the --sam option is required")}
	}
	valeur := *motDePasse
	if *stdin {
		donnees, err := io.ReadAll(os.Stdin)
		if err != nil {
			return &codeSortie{code: 1, err: fmt.Errorf("reading the standard input: %w", err)}
		}
		valeur = strings.TrimRight(string(donnees), "\r\n")
	}
	if valeur == "" {
		return &codeSortie{code: 2, err: errors.New("empty password")}
	}
	cheminCoffre, err := cheminVault(*chemin)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	v, err := ouvrirCoffre(cheminCoffre, *cle)
	if err != nil {
		return err
	}
	defer func() { _ = v.Close() }()
	if err := v.Store(*sam, valeur); err != nil {
		return &codeSortie{code: 1, err: err}
	}
	fmt.Fprintf(stdout, "Password saved for %s.\n", strings.ToLower(*sam))
	return nil
}

func cmdVaultGet(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("vault get", flag.ContinueOnError)
	sam := fs.String("sam", "", "identifier of the account (required)")
	chemin := fs.String("vault", "", "path of the vault")
	cle := fs.String("key", "", "path of the key")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if strings.TrimSpace(*sam) == "" {
		return &codeSortie{code: 2, err: errors.New("the --sam option is required")}
	}
	cheminCoffre, err := cheminVault(*chemin)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	v, err := ouvrirCoffre(cheminCoffre, *cle)
	if err != nil {
		return err
	}
	defer func() { _ = v.Close() }()
	motDePasse, ok := v.Get(*sam)
	if *jsonOut {
		return ecrireJSON(stdout, map[string]any{"sam": strings.ToLower(*sam), "trouve": ok, "mot_de_passe": motDePasse})
	}
	if !ok {
		return &codeSortie{code: 1, err: fmt.Errorf("no password saved for %s", *sam)}
	}
	fmt.Fprintln(stdout, motDePasse)
	return nil
}

func cmdVaultHas(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("vault has", flag.ContinueOnError)
	sam := fs.String("sam", "", "identifier of the account (required)")
	chemin := fs.String("vault", "", "path of the vault")
	cle := fs.String("key", "", "path of the key")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if strings.TrimSpace(*sam) == "" {
		return &codeSortie{code: 2, err: errors.New("the --sam option is required")}
	}
	cheminCoffre, err := cheminVault(*chemin)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	v, err := ouvrirCoffre(cheminCoffre, *cle)
	if err != nil {
		return err
	}
	defer func() { _ = v.Close() }()
	present := v.Has(*sam)
	if *jsonOut {
		return ecrireJSON(stdout, map[string]any{"sam": strings.ToLower(*sam), "present": present})
	}
	fmt.Fprintf(stdout, "%v\n", present)
	if !present {
		return &codeSortie{code: 1, err: errors.New("not in the vault")}
	}
	return nil
}

func cmdVaultDelete(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("vault delete", flag.ContinueOnError)
	sam := fs.String("sam", "", "identifier of the account (required)")
	chemin := fs.String("vault", "", "path of the vault")
	cle := fs.String("key", "", "path of the key")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if strings.TrimSpace(*sam) == "" {
		return &codeSortie{code: 2, err: errors.New("the --sam option is required")}
	}
	cheminCoffre, err := cheminVault(*chemin)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	v, err := ouvrirCoffre(cheminCoffre, *cle)
	if err != nil {
		return err
	}
	defer func() { _ = v.Close() }()
	if err := v.Delete(*sam); err != nil {
		return &codeSortie{code: 1, err: err}
	}
	fmt.Fprintf(stdout, "Entry deleted for %s.\n", strings.ToLower(*sam))
	return nil
}

func cmdVaultList(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("vault list", flag.ContinueOnError)
	chemin := fs.String("vault", "", "path of the vault")
	cle := fs.String("key", "", "path of the key")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	cheminCoffre, err := cheminVault(*chemin)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	v, err := ouvrirCoffre(cheminCoffre, *cle)
	if err != nil {
		return err
	}
	defer func() { _ = v.Close() }()
	sams, err := v.Liste()
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	if *jsonOut {
		return ecrireJSON(stdout, sams)
	}
	for _, sam := range sams {
		fmt.Fprintln(stdout, sam)
	}
	return nil
}

func cmdVaultCount(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("vault count", flag.ContinueOnError)
	chemin := fs.String("vault", "", "path of the vault")
	cle := fs.String("key", "", "path of the key")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	cheminCoffre, err := cheminVault(*chemin)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	v, err := ouvrirCoffre(cheminCoffre, *cle)
	if err != nil {
		return err
	}
	defer func() { _ = v.Close() }()
	nombre, err := v.Count()
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	if *jsonOut {
		return ecrireJSON(stdout, map[string]any{"nombre": nombre})
	}
	fmt.Fprintf(stdout, "%d\n", nombre)
	return nil
}

func cmdVaultClear(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("vault clear", flag.ContinueOnError)
	chemin := fs.String("vault", "", "path of the vault")
	cle := fs.String("key", "", "path of the key")
	confirme := fs.Bool("yes", false, "confirm the complete purge")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if !*confirme {
		return &codeSortie{code: 2, err: errors.New("purge refused: add --yes to confirm")}
	}
	cheminCoffre, err := cheminVault(*chemin)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	v, err := ouvrirCoffre(cheminCoffre, *cle)
	if err != nil {
		return err
	}
	defer func() { _ = v.Close() }()
	supprimes, err := v.ClearAll()
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	if *jsonOut {
		return ecrireJSON(stdout, map[string]any{"supprimes": supprimes})
	}
	fmt.Fprintf(stdout, "Vault purged: %d entries deleted.\n", supprimes)
	return nil
}
