// Package rds generates the RDS / Remote Desktop configuration (M21).
//
// The RDS deployment is driven in Remote PowerShell from a Windows machine
// that has the "RemoteDesktop" module: this package generates the matching
// scripts (session collections, UPD, RemoteApp, FSLogix). No direct
// access from EduSync-AD is possible.
//
// The logic and the format of the files (rds.json, rds_plans.json) follow
// src/edusync_ad/core/rds.py to stay compatible with the Python version.
package rds

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/estemobs/EduSync-AD/internal/config"
)

// FichierConfig is the name of the RDS configuration file.
const FichierConfig = "rds.json"

// FichierPlans is the name of the RDS plans file.
const FichierPlans = "rds_plans.json"

// ModesProfil is the displayable label of each profile mode.
var ModesProfil = map[string]string{
	"none":    "None",
	"upd":     "UPD — profile disk per collection",
	"fslogix": "FSLogix — profile container",
}

// Config describes the settings of the RDS deployment.
type Config struct {
	Broker           string   `json:"broker"`
	Domain           string   `json:"domain"`
	ProfileMode      string   `json:"profile_mode"`
	UPDPath          string   `json:"upd_path"`
	UPDSizeGB        int      `json:"upd_size_gb"`
	UPDIncludePaths  []string `json:"upd_include_paths"`
	UPDExcludePaths  []string `json:"upd_exclude_paths"`
	FSLogixLocations []string `json:"fslogix_locations"`
	FSLogixSizeMB    int      `json:"fslogix_size_mb"`
	FSLogixFlipFlop  bool     `json:"fslogix_flipflop"`
}

// ConfigParDefaut returns an RDS configuration with the default values.
func ConfigParDefaut() Config {
	return Config{
		ProfileMode:      "none",
		UPDPath:          `\\sr01\UPD$`,
		UPDSizeGB:        30,
		FSLogixSizeMB:    30000,
		FSLogixFlipFlop:  true,
		UPDIncludePaths:  []string{},
		UPDExcludePaths:  []string{},
		FSLogixLocations: []string{},
	}
}

// Validate checks the consistency of the configuration.
func (c Config) Validate() []string {
	var erreurs []string
	if strings.TrimSpace(c.Broker) == "" {
		erreurs = append(erreurs, "The Connection Broker is empty.")
	} else if strings.Contains(c.Broker, " ") {
		erreurs = append(erreurs, "The Connection Broker must be an FQDN (without spaces).")
	}
	if _, ok := ModesProfil[c.ProfileMode]; !ok {
		erreurs = append(erreurs, "Unknown profile mode (none / upd / fslogix).")
	}
	if c.ProfileMode == "upd" {
		if strings.TrimSpace(c.UPDPath) == "" {
			erreurs = append(erreurs, "Empty UPD path.")
		} else if !strings.HasPrefix(c.UPDPath, `\\`) {
			erreurs = append(erreurs, `The UPD path must be a UNC share (\\server\share).`)
		}
		if c.UPDSizeGB <= 0 {
			erreurs = append(erreurs, "The UPD size must be greater than 0 GB.")
		}
	}
	if c.ProfileMode == "fslogix" {
		if len(c.FSLogixLocations) == 0 {
			erreurs = append(erreurs, "No FSLogix VHD location (VHDLocations).")
		}
		for _, loc := range c.FSLogixLocations {
			if !strings.HasPrefix(loc, `\\`) {
				erreurs = append(erreurs, "Non-UNC FSLogix location: "+loc)
			}
		}
		if c.FSLogixSizeMB <= 0 {
			erreurs = append(erreurs, "The FSLogix profile size must be greater than 0 MB.")
		}
	}
	return erreurs
}

// DossierConfig returns the configuration folder shared with Python.
func DossierConfig() (string, error) {
	return config.ConfigDir()
}

// ChargerConfig reads the RDS configuration (default if missing or unreadable).
func ChargerConfig(chemin string) Config {
	cfg := ConfigParDefaut()
	if chemin == "" {
		dir, err := DossierConfig()
		if err != nil {
			return cfg
		}
		chemin = filepath.Join(dir, FichierConfig)
	}
	donnees, err := os.ReadFile(chemin)
	if err != nil {
		return cfg
	}
	// Tolerant decoding: the missing fields keep the default value.
	if err := json.Unmarshal(donnees, &cfg); err != nil {
		return ConfigParDefaut()
	}
	return cfg
}

// SauvegarderConfig writes the RDS configuration (indented UTF-8 JSON).
func SauvegarderConfig(chemin string, cfg Config) error {
	if chemin == "" {
		dir, err := DossierConfig()
		if err != nil {
			return err
		}
		chemin = filepath.Join(dir, FichierConfig)
	}
	if err := os.MkdirAll(filepath.Dir(chemin), 0o755); err != nil {
		return fmt.Errorf("rds: creating the configuration folder: %w", err)
	}
	return ecrireJSON(chemin, cfg)
}

// ecrireJSON serializes to indented JSON (2 spaces, without HTML escaping).
func ecrireJSON(chemin string, valeur any) error {
	f, err := os.Create(chemin)
	if err != nil {
		return fmt.Errorf("rds: writing %s: %w", chemin, err)
	}
	defer func() { _ = f.Close() }()
	enc := json.NewEncoder(f)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(valeur); err != nil {
		return fmt.Errorf("rds: JSON encoding: %w", err)
	}
	return nil
}

// ─── Utilitaires ──────────────────────────────────────────────────────────

var separateurMulti = regexp.MustCompile(`[;,]`)

// SplitMulti splits "a ; b, c" into a cleaned and deduplicated list.
func SplitMulti(texte string) []string {
	parties := []string{}
	for _, brut := range separateurMulti.Split(texte, -1) {
		item := strings.TrimSpace(brut)
		if item != "" && !contient(parties, item) {
			parties = append(parties, item)
		}
	}
	return parties
}

// NormaliserRefGroupe returns the "DOMAIN\Group" format RDS expects.
func NormaliserRefGroupe(groupe, domaine string) string {
	groupe = strings.TrimSpace(groupe)
	if groupe == "" {
		return ""
	}
	if strings.Contains(groupe, `\`) {
		return groupe
	}
	domaine = strings.TrimRight(strings.TrimSpace(domaine), `\`)
	if domaine == "" {
		return groupe
	}
	return domaine + `\` + groupe
}

var aliasInvalide = regexp.MustCompile(`[^a-z0-9._-]+`)
var aliasTirets = regexp.MustCompile(`-{2,}`)

// CreerAlias builds a RemoteApp alias: lowercase, [a-z0-9._-].
func CreerAlias(texte string) string {
	alias := aliasInvalide.ReplaceAllString(strings.ToLower(strings.TrimSpace(texte)), "-")
	alias = aliasTirets.ReplaceAllString(alias, "-")
	return strings.Trim(alias, "-._")
}

// contient tells whether a slice holds a value.
func contient(valeurs []string, cible string) bool {
	for _, v := range valeurs {
		if v == cible {
			return true
		}
	}
	return false
}

// ─── Plans ────────────────────────────────────────────────────────────────

// PlanCollection describes an RDS session collection to create/configure.
type PlanCollection struct {
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	SessionHosts []string `json:"session_hosts"`
	UserGroups   []string `json:"user_groups"`
}

// UnmarshalJSON applies the default values of the missing fields, as
// Python does (empty lists rather than nil).
func (p *PlanCollection) UnmarshalJSON(donnees []byte) error {
	type planAlias PlanCollection
	defaut := planAlias{SessionHosts: []string{}, UserGroups: []string{}}
	if err := json.Unmarshal(donnees, &defaut); err != nil {
		return err
	}
	if defaut.SessionHosts == nil {
		defaut.SessionHosts = []string{}
	}
	if defaut.UserGroups == nil {
		defaut.UserGroups = []string{}
	}
	*p = PlanCollection(defaut)
	return nil
}

// Label returns a readable label of the collection plan.
func (p PlanCollection) Label() string {
	groupes := ""
	if len(p.UserGroups) > 0 {
		groupes = fmt.Sprintf(", %d group(s)", len(p.UserGroups))
	}
	return fmt.Sprintf("%s — %d host(s)%s", p.Name, len(p.SessionHosts), groupes)
}

// PlanRemoteApp describes a RemoteApp application to publish.
type PlanRemoteApp struct {
	Alias           string   `json:"alias"`
	DisplayName     string   `json:"display_name"`
	FilePath        string   `json:"file_path"`
	Collection      string   `json:"collection"`
	UserGroups      []string `json:"user_groups"`
	ShowInWeb       bool     `json:"show_in_web"`
	FolderName      string   `json:"folder_name"`
	IconIndex       *int     `json:"icon_index"`
	RequiredCommand string   `json:"required_command_line"`
}

// UnmarshalJSON applies Python's default values: `show_in_web`
// is true and the lists are empty when the keys are missing.
func (p *PlanRemoteApp) UnmarshalJSON(donnees []byte) error {
	type planAlias PlanRemoteApp
	defaut := planAlias{ShowInWeb: true, UserGroups: []string{}}
	if err := json.Unmarshal(donnees, &defaut); err != nil {
		return err
	}
	if defaut.UserGroups == nil {
		defaut.UserGroups = []string{}
	}
	*p = PlanRemoteApp(defaut)
	return nil
}

// Label returns a readable label of the RemoteApp plan.
func (p PlanRemoteApp) Label() string {
	groupes := ""
	if len(p.UserGroups) > 0 {
		groupes = fmt.Sprintf(" → %d group(s)", len(p.UserGroups))
	}
	return fmt.Sprintf("%s (%s) → %s%s", p.Alias, p.DisplayName, p.Collection, groupes)
}

// ConstruirePlanCollection aggregates hosts and groups (deduplicated, normalized).
func ConstruirePlanCollection(name, description string, sessionHosts, userGroups []string, cfg Config) PlanCollection {
	var hotes []string
	for _, entree := range sessionHosts {
		for _, hote := range SplitMulti(entree) {
			hote = strings.TrimRight(strings.TrimSpace(hote), ".")
			if hote != "" && !contient(hotes, hote) {
				hotes = append(hotes, hote)
			}
		}
	}
	var groupes []string
	for _, entree := range userGroups {
		for _, groupe := range SplitMulti(entree) {
			normalise := NormaliserRefGroupe(groupe, cfg.Domain)
			if normalise != "" && !contient(groupes, normalise) {
				groupes = append(groupes, normalise)
			}
		}
	}
	if hotes == nil {
		hotes = []string{}
	}
	if groupes == nil {
		groupes = []string{}
	}
	return PlanCollection{
		Name:         strings.TrimSpace(name),
		Description:  strings.TrimSpace(description),
		SessionHosts: hotes,
		UserGroups:   groupes,
	}
}

// ValiderCollection checks a collection plan.
func ValiderCollection(plan PlanCollection, cfg Config) []string {
	var erreurs []string
	if strings.TrimSpace(plan.Name) == "" {
		erreurs = append(erreurs, "Empty collection name.")
	}
	if len(plan.SessionHosts) == 0 {
		nom := plan.Name
		if nom == "" {
			nom = "?"
		}
		erreurs = append(erreurs, fmt.Sprintf("Collection \"%s\": at least one host required.", nom))
	}
	if strings.TrimSpace(cfg.Broker) == "" {
		erreurs = append(erreurs, "Empty Connection Broker.")
	}
	return erreurs
}

var aliasValide = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// ValiderRemoteApp checks a RemoteApp plan.
func ValiderRemoteApp(plan PlanRemoteApp) []string {
	var erreurs []string
	if strings.TrimSpace(plan.Alias) == "" {
		erreurs = append(erreurs, "Empty RemoteApp alias.")
	} else if !aliasValide.MatchString(plan.Alias) {
		erreurs = append(erreurs, fmt.Sprintf("Invalid alias \"%s\" (letters, digits, . _ - only).", plan.Alias))
	}
	if strings.TrimSpace(plan.DisplayName) == "" {
		erreurs = append(erreurs, "Empty display name.")
	}
	if strings.TrimSpace(plan.FilePath) == "" {
		erreurs = append(erreurs, "Empty executable path.")
	}
	if strings.TrimSpace(plan.Collection) == "" {
		alias := plan.Alias
		if alias == "" {
			alias = "?"
		}
		erreurs = append(erreurs, fmt.Sprintf("RemoteApp \"%s\": collection not given.", alias))
	}
	return erreurs
}

// plansFichier holds the structure of the rds_plans.json file.
type plansFichier struct {
	Collections []PlanCollection `json:"collections"`
	RemoteApps  []PlanRemoteApp  `json:"remoteapps"`
}

// ChargerPlans reads the RDS plans (empty lists if missing or unreadable).
func ChargerPlans(chemin string) ([]PlanCollection, []PlanRemoteApp) {
	if chemin == "" {
		dir, err := DossierConfig()
		if err != nil {
			return nil, nil
		}
		chemin = filepath.Join(dir, FichierPlans)
	}
	donnees, err := os.ReadFile(chemin)
	if err != nil {
		return nil, nil
	}
	var contenu plansFichier
	if err := json.Unmarshal(donnees, &contenu); err != nil {
		return nil, nil
	}
	return contenu.Collections, contenu.RemoteApps
}

// EnregistrerPlans writes the RDS plans (indented UTF-8 JSON).
func EnregistrerPlans(chemin string, collections []PlanCollection, remoteapps []PlanRemoteApp) error {
	if chemin == "" {
		dir, err := DossierConfig()
		if err != nil {
			return err
		}
		chemin = filepath.Join(dir, FichierPlans)
	}
	if err := os.MkdirAll(filepath.Dir(chemin), 0o755); err != nil {
		return fmt.Errorf("rds: creating the plans folder: %w", err)
	}
	if collections == nil {
		collections = []PlanCollection{}
	}
	if remoteapps == nil {
		remoteapps = []PlanRemoteApp{}
	}
	return ecrireJSON(chemin, plansFichier{Collections: collections, RemoteApps: remoteapps})
}

// ─── Scripts PowerShell ───────────────────────────────────────────────────

// echapperPS escapes a value for a single-quoted PowerShell string.
func echapperPS(valeur string) string {
	return strings.ReplaceAll(valeur, "'", "''")
}

// tableauPS builds a PowerShell array @('a', 'b').
func tableauPS(valeurs []string) string {
	items := make([]string, 0, len(valeurs))
	for _, v := range valeurs {
		items = append(items, "'"+echapperPS(v)+"'")
	}
	return "@(" + strings.Join(items, ", ") + ")"
}

// ScriptCollections generates the script that creates/configures the collections
// (and the UPD if the profile mode is "upd").
func ScriptCollections(plans []PlanCollection, cfg Config) (string, error) {
	if erreurs := cfg.Validate(); len(erreurs) > 0 {
		return "", errors.New(strings.Join(erreurs, "; "))
	}
	if len(plans) == 0 {
		return "", errors.New("No collection to generate.")
	}
	for _, plan := range plans {
		if bad := ValiderCollection(plan, cfg); len(bad) > 0 {
			return "", errors.New(strings.Join(bad, "; "))
		}
	}

	lignes := []string{
		"#Requires -RunAsAdministrator",
		"<#",
		" Script generated by EduSync-AD — RDS collections (M21)",
		" Broker: " + cfg.Broker,
		fmt.Sprintf(" Collections: %d — profiles: %s", len(plans), ModesProfil[cfg.ProfileMode]),
		" Required module: RemoteDesktop (RDS management tools / RSAT-RDS).",
		" Runs on a Windows server that has the module (broker or admin).",
		"#>",
		"$ErrorActionPreference = 'Stop'",
		"$broker = '" + echapperPS(cfg.Broker) + "'",
		"",
	}

	for _, plan := range plans {
		lignes = append(lignes,
			"# --- collection: "+plan.Name+" ---",
			"$collectionName = '"+echapperPS(plan.Name)+"'",
			"$existing = Get-RDSessionCollection -ConnectionBroker $broker -ErrorAction SilentlyContinue | Where-Object { $_.CollectionName -eq $collectionName }",
			"if (-not $existing) {",
			"    New-RDSessionCollection -CollectionName $collectionName"+
				siNonVide(" -CollectionDescription '"+echapperPS(plan.Description)+"'", plan.Description != "")+
				" -SessionHost "+tableauPS(plan.SessionHosts)+" -ConnectionBroker $broker",
			"} else {",
			"    # existing collection: addition of the missing hosts",
			"    $hosts = @(Get-RDSessionHost -CollectionName $collectionName -ConnectionBroker $broker -ErrorAction SilentlyContinue | ForEach-Object { $_.SessionHost })",
			"    foreach ($h in "+tableauPS(plan.SessionHosts)+") {",
			"        if ($hosts -notcontains $h) {",
			"            New-RDSessionHost -CollectionName $collectionName -SessionHost $h -ConnectionBroker $broker",
			"        }",
			"    }",
			"}",
		)
		if len(plan.UserGroups) > 0 {
			lignes = append(lignes,
				"# allowed groups (the list REPLACES 'Domain Users' by default:",
				"# include 'DOMAIN\\Domain Users' to keep it)",
				"Set-RDSessionCollectionConfiguration -CollectionName $collectionName -UserGroup "+tableauPS(plan.UserGroups)+" -ConnectionBroker $broker",
			)
		}
		if cfg.ProfileMode == "upd" {
			lignes = append(lignes, "# profile disk (UPD) of the collection")
			upd := []string{
				"Set-RDSessionCollectionConfiguration -CollectionName $collectionName `",
				"    -EnableUserProfileDisk `",
				fmt.Sprintf("    -MaxUserProfileDiskSizeGB %d `", cfg.UPDSizeGB),
				"    -DiskPath '" + echapperPS(cfg.UPDPath) + "' `",
			}
			if len(cfg.UPDIncludePaths) > 0 {
				upd = append(upd, "    -IncludeFolderPath "+tableauPS(cfg.UPDIncludePaths)+" `")
			}
			if len(cfg.UPDExcludePaths) > 0 {
				upd = append(upd, "    -ExcludeFolderPath "+tableauPS(cfg.UPDExcludePaths)+" `")
			}
			upd = append(upd, "    -ConnectionBroker $broker")
			lignes = append(lignes, upd...)
		}
		lignes = append(lignes, "")
	}

	lignes = append(lignes, "Write-Host 'RDS collections configured.'")
	return strings.Join(lignes, "\n") + "\n", nil
}

// siNonVide returns suffixe if condition is true, otherwise "".
func siNonVide(suffixe string, condition bool) string {
	if condition {
		return suffixe
	}
	return ""
}

// ScriptRemoteApp generates the script that publishes the RemoteApps.
func ScriptRemoteApp(plans []PlanRemoteApp, cfg Config) (string, error) {
	if strings.TrimSpace(cfg.Broker) == "" {
		return "", errors.New("Empty Connection Broker.")
	}
	if len(plans) == 0 {
		return "", errors.New("No RemoteApp to generate.")
	}
	for _, plan := range plans {
		if bad := ValiderRemoteApp(plan); len(bad) > 0 {
			return "", errors.New(strings.Join(bad, "; "))
		}
	}

	lignes := []string{
		"#Requires -RunAsAdministrator",
		"<#",
		" Script generated by EduSync-AD — RemoteApp applications (M21)",
		fmt.Sprintf(" Broker: %s — applications: %d", cfg.Broker, len(plans)),
		" -UserGroups limits the display of the app in RD Web Access to the listed groups.",
		" Existing app → update (Set-RDRemoteApp), otherwise creation.",
		"#>",
		"$ErrorActionPreference = 'Stop'",
		"$broker = '" + echapperPS(cfg.Broker) + "'",
		"",
	}

	for _, plan := range plans {
		suffixe := ""
		if plan.FolderName != "" {
			suffixe += " -FolderName '" + echapperPS(plan.FolderName) + "' "
		}
		if plan.IconIndex != nil {
			suffixe += fmt.Sprintf(" -IconIndex %d ", *plan.IconIndex)
		}
		if len(plan.UserGroups) > 0 {
			suffixe += " -UserGroups " + tableauPS(plan.UserGroups) + " "
		}
		showInWeb := "$false"
		if plan.ShowInWeb {
			showInWeb = "$true"
		}

		appLigne := "    New-RDRemoteApp -CollectionName $collectionName -Alias $alias " +
			"-DisplayName '" + echapperPS(plan.DisplayName) + "' -FilePath '" + echapperPS(plan.FilePath) + "' " +
			"-ShowInWebAccess " + showInWeb + " " +
			suffixe +
			siNonVide("-CommandLineSetting AllowOnlySpecifiedCommandLine -RequiredCommandLine '"+echapperPS(plan.RequiredCommand)+"' ", plan.RequiredCommand != "") +
			"-ConnectionBroker $broker"
		setLigne := "    Set-RDRemoteApp -CollectionName $collectionName -Alias $alias " +
			"-DisplayName '" + echapperPS(plan.DisplayName) + "' -FilePath '" + echapperPS(plan.FilePath) + "' " +
			"-ShowInWebAccess " + showInWeb + " " +
			suffixe +
			"-ConnectionBroker $broker"

		lignes = append(lignes,
			"# --- "+plan.Alias+" ("+plan.DisplayName+") ---",
			"$collectionName = '"+echapperPS(plan.Collection)+"'",
			"$alias = '"+echapperPS(plan.Alias)+"'",
			"$existing = Get-RDRemoteApp -CollectionName $collectionName -ConnectionBroker $broker -ErrorAction SilentlyContinue | Where-Object { $_.Alias -eq $alias }",
			"if (-not $existing) {",
			appLigne,
			"} else {",
			setLigne,
			"}",
			"",
		)
	}

	lignes = append(lignes, "Write-Host 'RemoteApps published.'")
	return strings.Join(lignes, "\n") + "\n", nil
}

// ScriptFSLogix generates the FSLogix configuration script (registry).
func ScriptFSLogix(cfg Config) (string, error) {
	if cfg.ProfileMode != "fslogix" {
		return "", errors.New("The selected profile mode is not FSLogix.")
	}
	if len(cfg.FSLogixLocations) == 0 {
		return "", errors.New("No FSLogix VHD location.")
	}
	for _, loc := range cfg.FSLogixLocations {
		if !strings.HasPrefix(loc, `\\`) {
			return "", errors.New("Non-UNC FSLogix location: " + loc)
		}
	}
	if cfg.FSLogixSizeMB <= 0 {
		return "", errors.New("The FSLogix profile size must be greater than 0 MB.")
	}

	lignes := []string{
		"#Requires -RunAsAdministrator",
		"<#",
		" Script generated by EduSync-AD — FSLogix profiles (M21)",
		fmt.Sprintf(" Containers: %d share(s), size %d MB", len(cfg.FSLogixLocations), cfg.FSLogixSizeMB),
		" To be run on EVERY RD Session Host (FSLogix agent installed,",
		" restart required after application).",
		"#>",
		"$ErrorActionPreference = 'Stop'",
		`$path = 'HKLM:\SOFTWARE\FSLogix\Profiles'`,
		"if (-not (Test-Path $path)) { New-Item -Path $path -Force | Out-Null }",
		"Set-ItemProperty -Path $path -Name 'Enabled' -Value 1 -Type DWord",
		"Set-ItemProperty -Path $path -Name 'VHDLocations' -Value " + tableauPS(cfg.FSLogixLocations) + " -Type MultiString",
		fmt.Sprintf("Set-ItemProperty -Path $path -Name 'SizeInMB' -Value %d -Type DWord", cfg.FSLogixSizeMB),
		"Set-ItemProperty -Path $path -Name 'DeleteLocalProfileWhenVHDShouldApply' -Value 1 -Type DWord",
	}
	if cfg.FSLogixFlipFlop {
		lignes = append(lignes,
			"Set-ItemProperty -Path $path -Name 'FlipFlopProfileDir' -Value 1 -Type DWord")
	}
	lignes = append(lignes,
		"Write-Host 'FSLogix configured (the RD Session Hosts must be restarted).'")
	return strings.Join(lignes, "\n") + "\n", nil
}

// SauvegarderScript writes a PowerShell script (UTF-8 with BOM, required by
// Windows PowerShell 5.1).
func SauvegarderScript(dest, contenu string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return fmt.Errorf("rds: creating the script folder: %w", err)
	}
	donnees := append([]byte{0xEF, 0xBB, 0xBF}, []byte(contenu)...)
	if err := os.WriteFile(dest, donnees, 0o644); err != nil {
		return fmt.Errorf("rds: writing the script %s: %w", dest, err)
	}
	return nil
}
