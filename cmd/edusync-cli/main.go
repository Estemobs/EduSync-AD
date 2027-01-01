// Command edusync-cli is the command line interface of EduSync-AD.
//
// Meant for scripts, continuous integration and AI: all the
// commands speak JSON, return an explicit exit code and do not depend
// on any graphical interface. The shared core is the one of the desktop
// application (internal/…), in line with docs/ARCHITECTURE.md.
//
// Status: the real AD connection (LDAP/GSSAPI bind) comes with the connection
// pool of Phase 0 (days 5-6); the "connect" command already validates
// the resolution, the TCP connection and the TLS/LDAPS handshake.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/estemobs/EduSync-AD/internal/audit"
	"github.com/estemobs/EduSync-AD/internal/config"
)

// version is set at build time:
//
//	go build -ldflags "-X main.version=0.1.0" ./cmd/edusync-cli
var version = "dev"

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		var exitCode *codeSortie
		if errors.As(err, &exitCode) {
			os.Exit(exitCode.code)
		}
		os.Exit(1)
	}
}

// codeSortie holds a business error exit code (2 = invalid usage).
type codeSortie struct {
	code int
	err  error
}

func (c *codeSortie) Error() string { return c.err.Error() }
func (c *codeSortie) Unwrap() error { return c.err }

func usage(sortie io.Writer) {
	fmt.Fprint(sortie, `EduSync AD — CLI

Usage:
  edusync-cli <command> [options]

Commands:
  version                 Show the version
  paths                   Show the local paths (config, data, journal)
  config show             Show the configuration as JSON
  audit list              List the action log
  users import-simulate   Simulate a user import from a CSV (JSON)
  password simulate       Generate passwords following a policy (JSON)
  migration plan          Build a migration plan from a CSV (JSON)
  export fields           List the available export fields (JSON)
  departs simulate        Simulate a departure (nothing written to the AD)
  departs pending list    List the scheduled deletions
  departs pending purge   Forget the expired deletions (the accounts are kept)
  profils simulate        Simulate the assignment of a user profile (JSON)
  profils execute         Assign a user profile (JSON)
  logon-hours simulate    Simulate the logon hours (JSON)
  logon-hours execute     Apply the logon hours (JSON)
  logon-scripts simulate  Simulate the assignment of a script (JSON)
  logon-scripts execute   Assign a script (JSON)
  homedirs simulate       Simulate a home folder (JSON)
  homedirs execute        Apply a home folder (JSON)
  photos simulate         Simulate the assignment of a photo (JSON)
  photos execute          Apply a photo (JSON)
  class-spaces plan             Simulate a shared class space
  class-spaces creation-script  Generate the PowerShell creation script
  class-spaces sync-script      Generate the PowerShell sync script
  class-spaces notify           Record a pending space (hook)
  class-spaces config           Show the configuration of the spaces
  ad-cache stats           Show the statistics of the AD cache
  ad-cache ous             List the OUs of the cache
  ad-cache groups          List the groups of the cache
  ad-cache users           List the users of an OU (cache)
  ad-cache search          Search for users in the cache
  ad-cache sync            Synchronise the cache (AD required)
  advanced-io validate-filter  Validate an LDAP filter
  advanced-io source       Build/validate an LDAP import source
  advanced-io import       Import from the AD (AD required)
  advanced-io export       Export to CSV/LDIF/vCard
  advanced-io merge-html   HTML mail merge (one file per object)
  advanced-io gep          GEP import (mapping, parse, conversion)
  advanced-io config       Configure the third-party GEP tool
  advanced-io run-tool     Run the third-party GEP tool
  rds config               Show/save the RDS configuration
  rds collection-script    Script for the RDS session collections
  rds remoteapp-script     Script publishing the RemoteApps
  rds fslogix-script       FSLogix configuration script
  rds plans                Show the saved RDS plans
  exchange config          Show/save the Exchange configuration
  exchange plans           Build the mailbox plans from accounts
  exchange onprem-script   On-premises Exchange script (Remote PowerShell)
  exchange online-script   Exchange Online script (app-only)
  exchange policy-script   Address policy script (on-prem)
  exchange report          CSV report of the addresses
  m365 config              Show/save the Microsoft 365 configuration
  m365 user-plans          Prepare the cloud accounts from AD accounts
  m365 group-plans         Prepare the Entra groups from AD groups
  m365 photo-mapping       Match the ID photos with the cloud accounts
  m365 hybrid              Hybrid identity checklist (PHS/ADFS/PTA)
  migrate --from-python    Import the data of the Python version (validation,
                           encrypted backup, migrations; --dry-run to simulate)
  vault set                Save a password that was set (local vault)
  vault get                Show the saved password of an account again
  vault list               List the accounts present in the vault
  vault count              Number of entries in the vault
  vault clear              Purge the vault (force: --yes)
  backup create            Back up configuration, journal, vault… (M32)
  backup verify            Check the integrity of a backup archive
  backup restore           Restore an archive (--dest or --yes)
  multisite list           List the saved domains/sites
  multisite add            Add a domain profile (encrypted)
  multisite remove         Delete a domain profile
  multisite import-legacy  Import the remembered connection (M9)
  multisite ensure         Load/migrate the sites (never blocking)
  rbac roles               Show the roles and their permissions
  rbac list                List the saved delegates
  rbac add                 Add a delegate (role + OU/group scopes)
  rbac remove              Delete a delegate
  rbac policy              Resolve the policy of an operator
  label templates          List the label templates
  label render             Generate a PDF sheet of labels
  label trombinoscope      Generate a PDF photo directory (A4/A3)
  label send               Send a label by email (SMTP)
  group-templates list     List the group templates
  group-templates show     Show a group template (JSON)
  group-templates validate Validate one or all templates (JSON)
  group-templates duplicate Duplicate a template
  group-templates remove   Delete a template
  group-templates export   Export a template (JSON or XML)
  group-templates import   Import a template (JSON or XML)
  group-templates builtins Restore/write the built-in templates
  group-templates plan     Compute OU + groups + artefacts (nothing written to the AD)
  portal config            Show/save the portal settings (M27)
  portal requests          List the account creation requests
  portal status            Portal status (JSON)
  portal refuse            Refuse an account creation request
  portal approve           Approve a request (creates the account in the AD)
  api config               Show/save the REST API settings (M28)
  api keys list            List the saved API keys
  api keys create          Create an API key (shown only once)
  api keys revoke          Revoke an API key
  api keys remove          Delete an API key
  api keys permissions     List the available permissions
  api routes               List the API routes (JSON)
  api spec                 Write the OpenAPI document (api-spec.json)
  api webhooks list        List the saved webhooks
  api webhooks add         Add a webhook (encrypted secret)
  api webhooks remove      Delete a webhook
  api webhooks deliveries  List the delivery log
  api webhooks test        Send a test event to a webhook
  api webhooks events      List the available events
  api serve                Start the API server (Ctrl-C to stop)
  assistant anomalies      Detect the anomalies of the directory (M29, AD required)
  assistant cleanup        Suggest the end-of-year cleanup (M29, AD required)
  assistant smart-id       Generate a unique identifier (M29)
  assistant security       Security analysis (recommendations + score, M29)
  assistant journal        Analyse the action log (M29)
  compliance mfa           Check the admin two-factor authentication (M30)
  compliance secret        Generate a TOTP secret and backup codes (M30)
  compliance session       Check the single session policy (M30)
  compliance pso           Analyse the password policies (M30)
  compliance sign          Sign a JSON export (M30)
  compliance verify        Check the signature of an export (M30)
  compliance rgpd          Generate the GDPR report (M30)
  connect                 Test the reachability of a controller (TCP + TLS)

Examples:
  edusync-cli paths
  edusync-cli config show
  edusync-cli audit list --limit 20 --json
  edusync-cli connect --server dc1.edusync.local --port 636
  edusync-cli connect --server dc1.local --ca /etc/ssl/adcs-root.pem

Every --json command produces a stable output for scripts and AI tools.
`)
}

func run(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		usage(stdout)
		return &codeSortie{code: 2, err: errors.New("missing command")}
	}

	switch args[0] {
	case "help", "-h", "--help":
		usage(stdout)
		return nil
	case "version":
		fmt.Fprintf(stdout, "edusync-cli %s\n", version)
		return nil
	case "paths":
		return cmdPaths(args[1:], stdout, stderr)
	case "config":
		return cmdConfig(args[1:], stdout, stderr)
	case "audit":
		return cmdAudit(args[1:], stdout, stderr)
	case "users":
		return cmdUsers(args[1:], stdout, stderr)
	case "password":
		return cmdPassword(args[1:], stdout, stderr)
	case "migration":
		return cmdMigration(args[1:], stdout, stderr)
	case "export":
		return cmdExport(args[1:], stdout, stderr)
	case "departs":
		return cmdDepart(args[1:], stdout, stderr)
	case "profils":
		return cmdProfils(args[1:], stdout, stderr)
	case "logon-hours":
		return cmdLogonHours(args[1:], stdout, stderr)
	case "logon-scripts":
		return cmdLogonScripts(args[1:], stdout, stderr)
	case "homedirs":
		return cmdHomeDirs(args[1:], stdout, stderr)
	case "photos":
		return cmdPhotos(args[1:], stdout, stderr)
	case "class-spaces":
		return cmdClassSpaces(args[1:], stdout, stderr)
	case "ad-cache":
		return cmdADCache(args[1:], stdout, stderr)
	case "advanced-io":
		return cmdAdvancedIO(args[1:], stdout, stderr)
	case "rds":
		return cmdRDS(args[1:], stdout, stderr)
	case "exchange":
		return cmdExchange(args[1:], stdout, stderr)
	case "m365":
		return cmdM365(args[1:], stdout, stderr)
	case "migrate":
		return cmdMigrate(args[1:], stdout, stderr)
	case "vault":
		return cmdVault(args[1:], stdout, stderr)
	case "backup":
		return cmdBackup(args[1:], stdout, stderr)
	case "multisite":
		return cmdMultisite(args[1:], stdout, stderr)
	case "rbac":
		return cmdRBAC(args[1:], stdout, stderr)
	case "label":
		return cmdLabel(args[1:], stdout, stderr)
	case "group-templates":
		return cmdGroupTemplates(args[1:], stdout, stderr)
	case "portal":
		return cmdPortal(args[1:], stdout, stderr)
	case "api":
		return cmdAPI(args[1:], stdout, stderr)
	case "assistant":
		return cmdAssistant(args[1:], stdout, stderr)
	case "compliance":
		return cmdCompliance(args[1:], stdout, stderr)
	case "connect":
		return cmdConnect(args[1:], stdout, stderr)
	default:
		return &codeSortie{code: 2, err: fmt.Errorf("unknown command %q (see 'edusync-cli help')", args[0])}
	}
}

// cmdPaths exposes the locations used by the application, which is essential
// to back up, migrate or diagnose a computer.
func cmdPaths(args []string, stdout, _ io.Writer) error {
	fs := flag.NewFlagSet("paths", flag.ContinueOnError)
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	cheminConfig, err := config.DefaultPath()
	if err != nil {
		return err
	}
	cheminDonnees, err := config.DataDir()
	if err != nil {
		return err
	}
	cheminCache, err := config.CacheDir()
	if err != nil {
		return err
	}
	journal, err := audit.DefaultPath()
	if err != nil {
		return err
	}

	valeurs := struct {
		Configuration string `json:"configuration"`
		Donnees       string `json:"donnees"`
		Cache         string `json:"cache"`
		Journal       string `json:"journal"`
		Version       string `json:"version"`
	}{
		Configuration: cheminConfig,
		Donnees:       cheminDonnees,
		Cache:         cheminCache,
		Journal:       journal,
		Version:       version,
	}

	if *jsonOut {
		return ecrireJSON(stdout, valeurs)
	}
	fmt.Fprintf(stdout, "configuration : %s\n", valeurs.Configuration)
	fmt.Fprintf(stdout, "data          : %s\n", valeurs.Donnees)
	fmt.Fprintf(stdout, "cache         : %s\n", valeurs.Cache)
	fmt.Fprintf(stdout, "journal       : %s\n", valeurs.Journal)
	return nil
}

// cmdConfig displays the effective configuration.
func cmdConfig(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return &codeSortie{code: 2, err: errors.New("missing subcommand: show")}
	}
	if args[0] != "show" {
		return &codeSortie{code: 2, err: fmt.Errorf("unknown subcommand %q", args[0])}
	}

	fs := flag.NewFlagSet("config show", flag.ContinueOnError)
	chemin := fs.String("f", "", "path of an alternative config.json")
	if err := fs.Parse(args[1:]); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	cfg, err := config.Load(*chemin)
	if err != nil {
		fmt.Fprintf(stderr, "warning: %v (default values used)\n", err)
	}
	return ecrireJSON(stdout, cfg)
}

// cmdAudit lists the action log with filters (same criteria as the UI).
func cmdAudit(args []string, stdout, _ io.Writer) error {
	if len(args) == 0 {
		return &codeSortie{code: 2, err: errors.New("missing subcommand: list")}
	}
	if args[0] != "list" {
		return &codeSortie{code: 2, err: fmt.Errorf("unknown subcommand %q", args[0])}
	}

	fs := flag.NewFlagSet("audit list", flag.ContinueOnError)
	limite := fs.Int("limit", 50, "maximum number of entries")
	typeAction := fs.String("type", "", "filter by action type")
	resultat := fs.String("resultat", "", "filter by result")
	domaine := fs.String("domaine", "", "filter by domain")
	operateur := fs.String("operateur", "", "filter by operator")
	recherche := fs.String("search", "", "search in the account or the detail")
	jsonOut := fs.Bool("json", false, "JSON output")
	chemin := fs.String("f", "", "path of an alternative journal.db")
	if err := fs.Parse(args[1:]); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	l, err := audit.Open(*chemin)
	if err != nil {
		return err
	}
	defer l.Close() //nolint:errcheck

	entries, err := l.List(audit.Filter{
		Limit:      *limite,
		ActionType: *typeAction,
		Resultat:   *resultat,
		Domaine:    *domaine,
		Operateur:  *operateur,
		Recherche:  *recherche,
	})
	if err != nil {
		return err
	}

	if *jsonOut {
		if entries == nil {
			entries = []audit.Entry{}
		}
		return ecrireJSON(stdout, entries)
	}
	if len(entries) == 0 {
		fmt.Fprintln(stdout, "(empty log)")
		return nil
	}
	for _, e := range entries {
		fmt.Fprintf(stdout, "%s  %-18s %-20s %-8s %-15s %s\n",
			e.Timestamp, e.ActionType, e.Compte, e.Resultat, e.Utilisateur, e.Detail)
	}
	return nil
}

// ecrireJSON serializes with a stable indentation (tool compatibility).
func ecrireJSON(w io.Writer, valeur any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(valeur); err != nil {
		return fmt.Errorf("JSON serialization: %w", err)
	}
	return nil
}
