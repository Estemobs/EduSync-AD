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
	"none":    "Aucun",
	"upd":     "UPD — disque de profil par collection",
	"fslogix": "FSLogix — conteneur de profil",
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
		erreurs = append(erreurs, "Le Connection Broker est vide.")
	} else if strings.Contains(c.Broker, " ") {
		erreurs = append(erreurs, "Le Connection Broker doit être un FQDN (sans espace).")
	}
	if _, ok := ModesProfil[c.ProfileMode]; !ok {
		erreurs = append(erreurs, "Mode de profil inconnu (none / upd / fslogix).")
	}
	if c.ProfileMode == "upd" {
		if strings.TrimSpace(c.UPDPath) == "" {
			erreurs = append(erreurs, "Chemin UPD vide.")
		} else if !strings.HasPrefix(c.UPDPath, `\\`) {
			erreurs = append(erreurs, `Le chemin UPD doit être un partage UNC (\\serveur\partage).`)
		}
		if c.UPDSizeGB <= 0 {
			erreurs = append(erreurs, "La taille UPD doit être supérieure à 0 Go.")
		}
	}
	if c.ProfileMode == "fslogix" {
		if len(c.FSLogixLocations) == 0 {
			erreurs = append(erreurs, "Aucune localisation VHD FSLogix (VHDLocations).")
		}
		for _, loc := range c.FSLogixLocations {
			if !strings.HasPrefix(loc, `\\`) {
				erreurs = append(erreurs, "Localisation FSLogix non-UNC : "+loc)
			}
		}
		if c.FSLogixSizeMB <= 0 {
			erreurs = append(erreurs, "La taille de profil FSLogix doit être supérieure à 0 Mo.")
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
		return fmt.Errorf("rds: création du dossier de configuration: %w", err)
	}
	return ecrireJSON(chemin, cfg)
}

// ecrireJSON serializes to indented JSON (2 spaces, without HTML escaping).
func ecrireJSON(chemin string, valeur any) error {
	f, err := os.Create(chemin)
	if err != nil {
		return fmt.Errorf("rds: écriture %s: %w", chemin, err)
	}
	defer func() { _ = f.Close() }()
	enc := json.NewEncoder(f)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(valeur); err != nil {
		return fmt.Errorf("rds: encodage JSON: %w", err)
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
		groupes = fmt.Sprintf(", %d groupe(s)", len(p.UserGroups))
	}
	return fmt.Sprintf("%s — %d hôte(s)%s", p.Name, len(p.SessionHosts), groupes)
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
		groupes = fmt.Sprintf(" → %d groupe(s)", len(p.UserGroups))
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
		erreurs = append(erreurs, "Nom de collection vide.")
	}
	if len(plan.SessionHosts) == 0 {
		nom := plan.Name
		if nom == "" {
			nom = "?"
		}
		erreurs = append(erreurs, fmt.Sprintf("Collection « %s » : au moins un hébergeur requis.", nom))
	}
	if strings.TrimSpace(cfg.Broker) == "" {
		erreurs = append(erreurs, "Connection Broker vide.")
	}
	return erreurs
}

var aliasValide = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// ValiderRemoteApp checks a RemoteApp plan.
func ValiderRemoteApp(plan PlanRemoteApp) []string {
	var erreurs []string
	if strings.TrimSpace(plan.Alias) == "" {
		erreurs = append(erreurs, "Alias RemoteApp vide.")
	} else if !aliasValide.MatchString(plan.Alias) {
		erreurs = append(erreurs, fmt.Sprintf("Alias « %s » invalide (lettres, chiffres, . _ - seulement).", plan.Alias))
	}
	if strings.TrimSpace(plan.DisplayName) == "" {
		erreurs = append(erreurs, "Nom d'affichage vide.")
	}
	if strings.TrimSpace(plan.FilePath) == "" {
		erreurs = append(erreurs, "Chemin de l'exécutable vide.")
	}
	if strings.TrimSpace(plan.Collection) == "" {
		alias := plan.Alias
		if alias == "" {
			alias = "?"
		}
		erreurs = append(erreurs, fmt.Sprintf("RemoteApp « %s » : collection non précisée.", alias))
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
		return fmt.Errorf("rds: création du dossier des plans: %w", err)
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
		return "", errors.New("Aucune collection à générer.")
	}
	for _, plan := range plans {
		if bad := ValiderCollection(plan, cfg); len(bad) > 0 {
			return "", errors.New(strings.Join(bad, "; "))
		}
	}

	lignes := []string{
		"#Requires -RunAsAdministrator",
		"<#",
		" Script généré par EduSync-AD — Collections RDS (M21)",
		" Broker : " + cfg.Broker,
		fmt.Sprintf(" Collections : %d — profils : %s", len(plans), ModesProfil[cfg.ProfileMode]),
		" Module requis : RemoteDesktop (tools de gestion RDS / RSAT-RDS).",
		" S'exécute sur un serveur Windows disposant du module (broker ou admin).",
		"#>",
		"$ErrorActionPreference = 'Stop'",
		"$broker = '" + echapperPS(cfg.Broker) + "'",
		"",
	}

	for _, plan := range plans {
		lignes = append(lignes,
			"# --- collection : "+plan.Name+" ---",
			"$collectionName = '"+echapperPS(plan.Name)+"'",
			"$existing = Get-RDSessionCollection -ConnectionBroker $broker -ErrorAction SilentlyContinue | Where-Object { $_.CollectionName -eq $collectionName }",
			"if (-not $existing) {",
			"    New-RDSessionCollection -CollectionName $collectionName"+
				siNonVide(" -CollectionDescription '"+echapperPS(plan.Description)+"'", plan.Description != "")+
				" -SessionHost "+tableauPS(plan.SessionHosts)+" -ConnectionBroker $broker",
			"} else {",
			"    # collection existante : ajout des hébergeurs manquants",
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
				"# groupes autorisés (la liste REMPLACE 'Domain Users' par défaut :",
				"# inclure 'DOMAINE\\Domain Users' pour le conserver)",
				"Set-RDSessionCollectionConfiguration -CollectionName $collectionName -UserGroup "+tableauPS(plan.UserGroups)+" -ConnectionBroker $broker",
			)
		}
		if cfg.ProfileMode == "upd" {
			lignes = append(lignes, "# disque de profil (UPD) de la collection")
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

	lignes = append(lignes, "Write-Host 'Collections RDS configurées.'")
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
		return "", errors.New("Connection Broker vide.")
	}
	if len(plans) == 0 {
		return "", errors.New("Aucun RemoteApp à générer.")
	}
	for _, plan := range plans {
		if bad := ValiderRemoteApp(plan); len(bad) > 0 {
			return "", errors.New(strings.Join(bad, "; "))
		}
	}

	lignes := []string{
		"#Requires -RunAsAdministrator",
		"<#",
		" Script généré par EduSync-AD — Applications RemoteApp (M21)",
		fmt.Sprintf(" Broker : %s — applications : %d", cfg.Broker, len(plans)),
		" -UserGroups limite l'affichage de l'app dans RD Web Access aux groupes listés.",
		" App existante → mise à jour (Set-RDRemoteApp), sinon création.",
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

	lignes = append(lignes, "Write-Host 'RemoteApp publiés.'")
	return strings.Join(lignes, "\n") + "\n", nil
}

// ScriptFSLogix generates the FSLogix configuration script (registry).
func ScriptFSLogix(cfg Config) (string, error) {
	if cfg.ProfileMode != "fslogix" {
		return "", errors.New("Le mode de profil sélectionné n'est pas FSLogix.")
	}
	if len(cfg.FSLogixLocations) == 0 {
		return "", errors.New("Aucune localisation VHD FSLogix.")
	}
	for _, loc := range cfg.FSLogixLocations {
		if !strings.HasPrefix(loc, `\\`) {
			return "", errors.New("Localisation FSLogix non-UNC : " + loc)
		}
	}
	if cfg.FSLogixSizeMB <= 0 {
		return "", errors.New("La taille de profil FSLogix doit être supérieure à 0 Mo.")
	}

	lignes := []string{
		"#Requires -RunAsAdministrator",
		"<#",
		" Script généré par EduSync-AD — Profils FSLogix (M21)",
		fmt.Sprintf(" Conteneurs : %d partage(s), taille %d Mo", len(cfg.FSLogixLocations), cfg.FSLogixSizeMB),
		" À exécuter sur CHAQUE RD Session Host (agent FSLogix installé,",
		" redémarrage requis après application).",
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
		"Write-Host 'FSLogix configuré (redémarrage des RD Session Host requis).'")
	return strings.Join(lignes, "\n") + "\n", nil
}

// SauvegarderScript writes a PowerShell script (UTF-8 with BOM, required by
// Windows PowerShell 5.1).
func SauvegarderScript(dest, contenu string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return fmt.Errorf("rds: création du dossier du script: %w", err)
	}
	donnees := append([]byte{0xEF, 0xBB, 0xBF}, []byte(contenu)...)
	if err := os.WriteFile(dest, donnees, 0o644); err != nil {
		return fmt.Errorf("rds: écriture du script %s: %w", dest, err)
	}
	return nil
}
