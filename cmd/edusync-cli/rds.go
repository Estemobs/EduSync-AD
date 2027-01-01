package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/estemobs/EduSync-AD/internal/rds"
)

// cmdRDS handles the RDS / Remote Desktop commands (M21).
func cmdRDS(args []string, stdout, _ io.Writer) error {
	if len(args) == 0 {
		return &codeSortie{code: 2, err: errors.New("missing subcommand: config, collection-script, remoteapp-script, fslogix-script or plans")}
	}
	switch args[0] {
	case "config":
		return cmdRDSConfig(args[1:], stdout)
	case "collection-script":
		return cmdRDSCollectionScript(args[1:], stdout)
	case "remoteapp-script":
		return cmdRDSRemoteAppScript(args[1:], stdout)
	case "fslogix-script":
		return cmdRDSFSLogixScript(args[1:], stdout)
	case "plans":
		return cmdRDSPlans(args[1:], stdout)
	default:
		return &codeSortie{code: 2, err: fmt.Errorf("unknown subcommand %q", args[0])}
	}
}

// optionsRDS groups the configuration options common to all the
// RDS subcommands.
type optionsRDS struct {
	broker     *string
	domain     *string
	profil     *string
	updPath    *string
	updTaille  *int
	updInclure *string
	updExclure *string
	fsLieux    *string
	fsTaille   *int
	fsFlipFlop *bool
}

// enregistrerOptionsRDS declares the configuration options on the flag
// set.
func enregistrerOptionsRDS(fs *flag.FlagSet) *optionsRDS {
	return &optionsRDS{
		broker:     fs.String("broker", "", "Connection Broker (FQDN)"),
		domain:     fs.String("domain", "", "domain (prefix of the groups)"),
		profil:     fs.String("profile-mode", "", "none | upd | fslogix"),
		updPath:    fs.String("upd-path", "", "UNC share of the profile disk"),
		updTaille:  fs.Int("upd-size-gb", 0, "UPD size in GB"),
		updInclure: fs.String("upd-include", "", "folders included in the UPD (separated by , or ;)"),
		updExclure: fs.String("upd-exclude", "", "folders excluded from the UPD (separated by , or ;)"),
		fsLieux:    fs.String("fslogix-locations", "", "FSLogix UNC shares (separated by , or ;)"),
		fsTaille:   fs.Int("fslogix-size-mb", 0, "FSLogix profile size in MB"),
		fsFlipFlop: fs.Bool("fslogix-flipflop", true, "profile folder = FSLogix user name"),
	}
}

// appliquer merges the options given with the loaded configuration.
func (o *optionsRDS) appliquer(cfg rds.Config, visites map[string]bool) rds.Config {
	if visites["broker"] {
		cfg.Broker = *o.broker
	}
	if visites["domain"] {
		cfg.Domain = *o.domain
	}
	if visites["profile-mode"] {
		cfg.ProfileMode = *o.profil
	}
	if visites["upd-path"] {
		cfg.UPDPath = *o.updPath
	}
	if visites["upd-size-gb"] {
		cfg.UPDSizeGB = *o.updTaille
	}
	if visites["upd-include"] {
		cfg.UPDIncludePaths = rds.SplitMulti(*o.updInclure)
	}
	if visites["upd-exclude"] {
		cfg.UPDExcludePaths = rds.SplitMulti(*o.updExclure)
	}
	if visites["fslogix-locations"] {
		cfg.FSLogixLocations = rds.SplitMulti(*o.fsLieux)
	}
	if visites["fslogix-size-mb"] {
		cfg.FSLogixSizeMB = *o.fsTaille
	}
	if visites["fslogix-flipflop"] {
		cfg.FSLogixFlipFlop = *o.fsFlipFlop
	}
	return cfg
}

// visitesOptions returns the set of flags actually passed.
func visitesOptions(fs *flag.FlagSet) map[string]bool {
	visites := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { visites[f.Name] = true })
	return visites
}

// chargerConfigRDS loads the shared configuration then applies the options.
func chargerConfigRDS(fs *flag.FlagSet, opts *optionsRDS) rds.Config {
	return opts.appliquer(rds.ChargerConfig(""), visitesOptions(fs))
}

// dirPath returns the path of a configuration file in a folder.
func dirPath(dir string) string { return dir + "/" + rds.FichierConfig }

// ecrireScriptRDS writes the script to disk (with a BOM) or to the output.
func ecrireScriptRDS(dest, script string, stdout io.Writer) error {
	if dest == "" {
		fmt.Fprint(stdout, script)
		return nil
	}
	if err := rds.SauvegarderScript(dest, script); err != nil {
		return &codeSortie{code: 1, err: err}
	}
	fmt.Fprintf(stdout, "Script written: %s\n", dest)
	return nil
}

func cmdRDSConfig(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("rds config", flag.ContinueOnError)
	opts := enregistrerOptionsRDS(fs)
	save := fs.Bool("save", false, "save the configuration")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	dir, err := rds.DossierConfig()
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	cfg := opts.appliquer(rds.ChargerConfig(dirPath(dir)), visitesOptions(fs))
	if *save {
		if err := rds.SauvegarderConfig(dirPath(dir), cfg); err != nil {
			return &codeSortie{code: 1, err: err}
		}
	}
	if *jsonOut {
		return ecrireJSON(stdout, cfg)
	}
	fmt.Fprintf(stdout, "Broker        : %s\n", cfg.Broker)
	fmt.Fprintf(stdout, "Domain        : %s\n", cfg.Domain)
	fmt.Fprintf(stdout, "Profile mode: %s\n", cfg.ProfileMode)
	fmt.Fprintf(stdout, "Errors        : %s\n", strings.Join(cfg.Validate(), " ; "))
	return nil
}

func cmdRDSCollectionScript(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("rds collection-script", flag.ContinueOnError)
	opts := enregistrerOptionsRDS(fs)
	name := fs.String("name", "", "name of the collection (required)")
	description := fs.String("description", "", "description of the collection")
	hosts := fs.String("hosts", "", "hosts (separated by , or ;)")
	groups := fs.String("groups", "", "allowed groups (separated by , or ;)")
	dest := fs.String("dest", "", "write the script to this file (default: stdout)")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if *name == "" {
		return &codeSortie{code: 2, err: errors.New("the --name option is required")}
	}

	cfg := chargerConfigRDS(fs, opts)
	plan := rds.ConstruirePlanCollection(*name, *description, rds.SplitMulti(*hosts), rds.SplitMulti(*groups), cfg)
	script, err := rds.ScriptCollections([]rds.PlanCollection{plan}, cfg)
	if err != nil {
		return &codeSortie{code: 2, err: err}
	}
	return ecrireScriptRDS(*dest, script, stdout)
}

func cmdRDSRemoteAppScript(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("rds remoteapp-script", flag.ContinueOnError)
	opts := enregistrerOptionsRDS(fs)
	alias := fs.String("alias", "", "RemoteApp alias (derived from the name if missing)")
	displayName := fs.String("display-name", "", "displayed name (required)")
	filePath := fs.String("file-path", "", "path of the executable (required)")
	collection := fs.String("collection", "", "target collection (required)")
	groups := fs.String("groups", "", "allowed groups (separated by , or ;)")
	folder := fs.String("folder", "", "folder used in RD Web Access")
	icone := fs.Int("icon", -1, "icon index")
	required := fs.String("required-command", "", "required command line")
	noWeb := fs.Bool("no-show-in-web", false, "hide in RD Web Access")
	dest := fs.String("dest", "", "write the script to this file (default: stdout)")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if *displayName == "" || *filePath == "" || *collection == "" {
		return &codeSortie{code: 2, err: errors.New("the --display-name, --file-path and --collection options are required")}
	}

	cfg := chargerConfigRDS(fs, opts)
	plan := rds.PlanRemoteApp{
		Alias:           aliasOu(*alias, *displayName),
		DisplayName:     *displayName,
		FilePath:        *filePath,
		Collection:      *collection,
		UserGroups:      normaliserGroupes(rds.SplitMulti(*groups), cfg.Domain),
		ShowInWeb:       !*noWeb,
		FolderName:      *folder,
		RequiredCommand: *required,
	}
	if *icone >= 0 {
		plan.IconIndex = icone
	}
	script, err := rds.ScriptRemoteApp([]rds.PlanRemoteApp{plan}, cfg)
	if err != nil {
		return &codeSortie{code: 2, err: err}
	}
	return ecrireScriptRDS(*dest, script, stdout)
}

func cmdRDSFSLogixScript(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("rds fslogix-script", flag.ContinueOnError)
	opts := enregistrerOptionsRDS(fs)
	dest := fs.String("dest", "", "write the script to this file (default: stdout)")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	cfg := chargerConfigRDS(fs, opts)
	script, err := rds.ScriptFSLogix(cfg)
	if err != nil {
		return &codeSortie{code: 2, err: err}
	}
	return ecrireScriptRDS(*dest, script, stdout)
}

func cmdRDSPlans(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("rds plans", flag.ContinueOnError)
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	dir, err := rds.DossierConfig()
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	chemin := dir + "/" + rds.FichierPlans
	collections, remoteapps := rds.ChargerPlans(chemin)

	type resultat struct {
		Collections []rds.PlanCollection `json:"collections"`
		RemoteApps  []rds.PlanRemoteApp  `json:"remoteapps"`
	}
	if *jsonOut {
		return ecrireJSON(stdout, resultat{Collections: collections, RemoteApps: remoteapps})
	}
	fmt.Fprintf(stdout, "Collections : %d\n", len(collections))
	for _, c := range collections {
		fmt.Fprintf(stdout, "  - %s\n", c.Label())
	}
	fmt.Fprintf(stdout, "RemoteApp   : %d\n", len(remoteapps))
	for _, a := range remoteapps {
		fmt.Fprintf(stdout, "  - %s\n", a.Label())
	}
	return nil
}

// aliasOu returns the alias given, or else an alias derived from the displayed name.
func aliasOu(alias, displayName string) string {
	if strings.TrimSpace(alias) != "" {
		return strings.TrimSpace(alias)
	}
	return rds.CreerAlias(displayName)
}

// normaliserGroupes applies the DOMAINE prefix to the groups without a domain.
func normaliserGroupes(groupes []string, domaine string) []string {
	var resultat []string
	for _, groupe := range groupes {
		normalise := rds.NormaliserRefGroupe(groupe, domaine)
		if normalise != "" && !contientChaine(resultat, normalise) {
			resultat = append(resultat, normalise)
		}
	}
	if resultat == nil {
		resultat = []string{}
	}
	return resultat
}

// contientChaine tells whether a slice of strings holds a value.
func contientChaine(valeurs []string, cible string) bool {
	for _, v := range valeurs {
		if v == cible {
			return true
		}
	}
	return false
}
