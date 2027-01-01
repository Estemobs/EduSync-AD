// Package classspaces implements the shared spaces per class (M18):
// share configuration (\\srv\classes\%GROUP%), teacher/student classification,
// generation of the PowerShell scripts that create the SMB share + NTFS
// rights and synchronize AD members ↔ rights, tracking of pending spaces.
//
// The folder, the SMB share and the NTFS rights are really created on the
// Windows file server: this package produces the scripts, as the Python
// version did (core/class_spaces.py). The configuration and the state
// are persisted in class_spaces.json and class_spaces_state.json in the
// configuration folder, in the same format as the Python version.
package classspaces

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/estemobs/EduSync-AD/internal/config"
)

const (
	// PartageRacineDefaut is the default root UNC share.
	PartageRacineDefaut = `\\srv\classes`
	// ModeleDossierDefaut is the default folder name template.
	ModeleDossierDefaut = "%GROUP%"

	// DroitsProfs: NTFS rights of the teachers (icacls: Modify).
	DroitsProfs = "Modify"
	// DroitsEleves: NTFS rights of the students (icacls: Read and execute).
	DroitsEleves = "ReadAndExecute"
	// DroitsAdmins: NTFS rights of the administration accounts (Full control).
	DroitsAdmins = "FullControl"

	// RoleProf marks a member classified as a teacher.
	RoleProf = "prof"
	// RoleEleve marks a member classified as a student.
	RoleEleve = "eleve"

	// FichierConfig is the name of the configuration file.
	FichierConfig = "class_spaces.json"
	// FichierEtat is the name of the synchronization state file.
	FichierEtat = "class_spaces_state.json"
)

// AdminsPrincipaux lists the administration accounts that are never modified.
var AdminsPrincipaux = []string{`BUILTIN\Administrators`, `NT AUTHORITY\SYSTEM`}

// Config describes the configuration of the class spaces. The JSON field
// names match those of the Python version (file parity).
type Config struct {
	PartageRacine   string `json:"share_root"`           // e.g. \\srv\classes
	ModeleDossier   string `json:"folder_template"`      // e.g. %GROUP%
	GroupeProfs     string `json:"teachers_group"`       // DN of the AD group of the teachers (optional)
	OUProfs         string `json:"teachers_ou"`          // DN of the OU of the teachers (optional)
	AutoSurCreation bool   `json:"auto_on_group_create"` // record the space when the group is created
}

// ConfigParDefaut returns the default configuration.
func ConfigParDefaut() Config {
	return Config{
		PartageRacine:   PartageRacineDefaut,
		ModeleDossier:   ModeleDossierDefaut,
		AutoSurCreation: true,
	}
}

// ResolvePath builds the UNC path of a space for a given group.
func (c Config) ResolvePath(nomGroupe string) string {
	racine := strings.TrimRight(c.PartageRacine, `\`)
	dossier := strings.ReplaceAll(c.ModeleDossier, "%GROUP%", nomGroupe)
	return racine + `\` + dossier
}

// Validate checks the consistency of the configuration and returns the list of
// errors (empty if the configuration is valid).
func (c Config) Validate() []string {
	var erreurs []string
	if strings.TrimSpace(c.PartageRacine) == "" {
		erreurs = append(erreurs, "Le partage racine est vide.")
	} else if !strings.HasPrefix(c.PartageRacine, `\\`) {
		erreurs = append(erreurs, `Le partage racine doit être un chemin UNC (\\serveur\partage).`)
	}
	if strings.TrimSpace(c.ModeleDossier) == "" {
		erreurs = append(erreurs, "Le modèle de dossier est vide.")
	} else if !strings.Contains(c.ModeleDossier, "%GROUP%") {
		erreurs = append(erreurs, "Le modèle de dossier doit contenir %GROUP%.")
	}
	return erreurs
}

// Plan describes the space to create/synchronize for a group.
type Plan struct {
	GroupDN   string
	GroupName string
	Path      string
	Profs     []string
	Eleves    []string
}

// ShareName returns the name of the SMB share (last segment of the path).
func (p Plan) ShareName() string {
	return nomPartage(p.Path)
}

// Membres returns the ordered list of members (teachers then students).
func (p Plan) Membres() []string {
	return append(append([]string{}, p.Profs...), p.Eleves...)
}

// nomPartage extracts the last segment of a UNC path.
func nomPartage(chemin string) string {
	tronque := strings.TrimRight(chemin, `\`)
	if i := strings.LastIndex(tronque, `\`); i >= 0 {
		return tronque[i+1:]
	}
	return tronque
}

// ClasserMembre returns the role of a member ("prof" or "eleve") from the
// teachers' group or, failing that, the teachers' OU.
func ClasserMembre(dn string, groupes []string, cfg Config) string {
	if cfg.GroupeProfs != "" {
		for _, g := range groupes {
			if g == cfg.GroupeProfs {
				return RoleProf
			}
		}
	}
	if cfg.OUProfs != "" {
		ou := strings.ToLower(strings.TrimSpace(cfg.OUProfs))
		if strings.HasSuffix(strings.ToLower(strings.TrimSpace(dn)), ","+ou) {
			return RoleProf
		}
	}
	return RoleEleve
}

// Diff describes the gap between the recorded state and the current AD membership.
type Diff struct {
	Ajoutes   []string
	Retires   []string
	Inchanges []string
}

// PlanifierSync computes the gap between two sets of members.
func PlanifierSync(precedents, actuels []string) Diff {
	prev, curr := map[string]bool{}, map[string]bool{}
	for _, m := range precedents {
		prev[m] = true
	}
	for _, m := range actuels {
		curr[m] = true
	}

	ajoutes, retires, inchanges := []string{}, []string{}, []string{}
	for m := range curr {
		if prev[m] {
			inchanges = append(inchanges, m)
		} else {
			ajoutes = append(ajoutes, m)
		}
	}
	for m := range prev {
		if !curr[m] {
			retires = append(retires, m)
		}
	}
	sort.Strings(ajoutes)
	sort.Strings(retires)
	sort.Strings(inchanges)
	return Diff{Ajoutes: ajoutes, Retires: retires, Inchanges: inchanges}
}

// psQuote escapes the apostrophes of a PowerShell value.
func psQuote(valeur string) string {
	return strings.ReplaceAll(valeur, "'", "''")
}

// ScriptCreation generates the PowerShell script for the folder + SMB share +
// NTFS rights of a list of plans. The domain, if given, prefixes the
// identifiers of the ACEs (lycee.local\jdurand).
func ScriptCreation(plans []Plan, domaine string) string {
	prefix := ""
	if domaine != "" {
		prefix = domaine + `\`
	}

	var b strings.Builder
	b.WriteString("#Requires -RunAsAdministrator\n")
	b.WriteString("<#\n")
	b.WriteString(" Script généré par EduSync-AD — Espaces partagés par classe (M18)\n")
	fmt.Fprintf(&b, " Espaces : %d\n", len(plans))
	b.WriteString(" Droits : profs Modification, élèves Lecture, Administrateurs/SYSTEM Total\n")
	b.WriteString("#>\n")
	b.WriteString("$ErrorActionPreference = 'Stop'\n\n")

	for _, plan := range plans {
		path := psQuote(plan.Path)
		partage := psQuote(nomPartage(plan.Path))
		fmt.Fprintf(&b, "$path = '%s'\n", path)
		b.WriteString("if (-not (Test-Path -LiteralPath $path)) {\n")
		b.WriteString("    New-Item -Path $path -ItemType Directory -Force | Out-Null\n")
		b.WriteString("}\n")
		fmt.Fprintf(&b, "if (-not (Get-SmbShare -Name '%s' -ErrorAction SilentlyContinue)) {\n", partage)
		fmt.Fprintf(&b, "    New-SmbShare -Name '%s' -Path $path -FullAccess '%s' | Out-Null\n", partage, AdminsPrincipaux[0])
		b.WriteString("}\n")
		fmt.Fprintf(&b, "icacls $path /grant:r '%s:(OI)(CI)%s' '%s:(OI)(CI)%s' /Q\n",
			AdminsPrincipaux[0], DroitsAdmins, AdminsPrincipaux[1], DroitsAdmins)

		for _, sam := range plan.Profs {
			principal := sam
			if prefix != "" {
				principal = prefix + sam
			}
			fmt.Fprintf(&b, "icacls $path /grant:r '%s:(OI)(CI)%s' /Q\n", psQuote(principal), DroitsProfs)
		}
		for _, sam := range plan.Eleves {
			principal := sam
			if prefix != "" {
				principal = prefix + sam
			}
			fmt.Fprintf(&b, "icacls $path /grant:r '%s:(OI)(CI)%s' /Q\n", psQuote(principal), DroitsEleves)
		}
		b.WriteString("\n")
	}
	b.WriteString("Write-Host 'Espaces de classe créés / droits appliqués.'\n")
	return b.String()
}

// ScriptSync generates the PowerShell script that synchronizes AD members ↔ NTFS
// rights. The script queries AD live (Get-ADGroupMember), classifies
// teachers/students then rebuilds the explicit ACEs of the folder: users removed
// from the group lose their rights, new ones get theirs. Inherited ACEs
// and those of the administration accounts are never touched.
func ScriptSync(plan Plan, domaine, groupeProfs, ouProfs string) string {
	path := psQuote(plan.Path)
	groupID := psQuote(plan.GroupDN)
	if groupID == "" {
		groupID = psQuote(plan.GroupName)
	}
	tg := psQuote(groupeProfs)
	tou := psQuote(strings.ToLower(ouProfs))

	var b strings.Builder
	b.WriteString("#Requires -RunAsAdministrator\n")
	b.WriteString("<#\n")
	b.WriteString(" Script généré par EduSync-AD — Synchronisation AD ↔ droits NTFS (M18)\n")
	fmt.Fprintf(&b, " Groupe : %s\n", plan.GroupName)
	fmt.Fprintf(&b, " Espace : %s\n", plan.Path)
	b.WriteString(" Membres AD : profs Modification, élèves Lecture ;\n")
	b.WriteString(" les utilisateurs retirés du groupe perdent leurs droits explicites.\n")
	b.WriteString("#>\n")
	b.WriteString("$ErrorActionPreference = 'Stop'\n")
	b.WriteString("Import-Module ActiveDirectory\n")
	fmt.Fprintf(&b, "$path = '%s'\n", path)
	b.WriteString("if (-not (Test-Path -LiteralPath $path)) {\n")
	b.WriteString("    New-Item -Path $path -ItemType Directory -Force | Out-Null\n")
	b.WriteString("}\n\n")

	b.WriteString("# 1. Membres actuels du groupe AD\n")
	fmt.Fprintf(&b, "$group = '%s'\n", groupID)
	b.WriteString("$members = @(Get-ADGroupMember -Identity $group -Recursive | Where-Object { $_.objectClass -eq 'user' })\n\n")

	b.WriteString("# 2. Classement profs / élèves → droits attendus par SID\n")
	b.WriteString("$desired = @{}\n")
	if tg != "" {
		fmt.Fprintf(&b, "$teachersGroup = '%s'\n", tg)
	} else {
		b.WriteString("$teachersGroup = $null\n")
	}
	if tou != "" {
		fmt.Fprintf(&b, "$teachersOU = '%s'\n", tou)
	} else {
		b.WriteString("$teachersOU = $null\n")
	}
	b.WriteString("$teacherSids = @()\n")
	b.WriteString("if ($teachersGroup) {\n")
	b.WriteString("    $teacherSids = @(Get-ADGroupMember -Identity $teachersGroup -Recursive | Select-Object -ExpandProperty SID | ForEach-Object { $_.Value })\n")
	b.WriteString("}\n")
	b.WriteString("foreach ($m in $members) {\n")
	b.WriteString("    $isTeacher = $teacherSids -contains $m.SID.Value\n")
	b.WriteString("    if (-not $isTeacher -and $teachersOU) {\n")
	b.WriteString("        $isTeacher = $m.DistinguishedName -like ('*' + $teachersOU)\n")
	b.WriteString("    }\n")
	b.WriteString("    $rights = if ($isTeacher) { 'Modify' } else { 'ReadAndExecute' }\n")
	b.WriteString("    $desired[$m.SID.Value] = $rights\n")
	b.WriteString("}\n\n")

	b.WriteString("# 3. Comptes protégés (SID ou nom) : jamais modifiés\n")
	b.WriteString("$protectedSids = @('S-1-5-18', 'S-1-5-32-544')\n")
	b.WriteString("if ($teachersGroup) { $protectedSids += (Get-ADGroup -Identity $teachersGroup).SID.Value }\n\n")

	b.WriteString("# 4. Reconstruction des ACE explicites (hérités intacts)\n")
	b.WriteString("$acl = Get-Acl -LiteralPath $path\n")
	b.WriteString("foreach ($rule in @($acl.Access)) {\n")
	b.WriteString("    if ($rule.IsInherited) { continue }\n")
	b.WriteString("    $sid = $null\n")
	b.WriteString("    try {\n")
	b.WriteString("        $sid = $rule.IdentityReference.Translate([System.Security.Principal.SecurityIdentifier]).Value\n")
	b.WriteString("    } catch { continue }\n")
	b.WriteString("    if ($protectedSids -contains $sid) { continue }\n")
	b.WriteString("    if ($rule.IdentityReference.Value -match 'Admin|SYSTEM|CREATOR OWNER') { continue }\n")
	b.WriteString("    $acl.RemoveAccessRule($rule) | Out-Null\n")
	b.WriteString("}\n")
	b.WriteString("foreach ($sid in $desired.Keys) {\n")
	b.WriteString("    $ace = New-Object System.Security.AccessControl.FileSystemAccessRule(\n")
	b.WriteString("        ([System.Security.Principal.SecurityIdentifier]::new($sid)),\n")
	b.WriteString("        $desired[$sid], 'ContainerInherit,ObjectInherit', 'None', 'Allow')\n")
	b.WriteString("    $acl.AddAccessRule($ace) | Out-Null\n")
	b.WriteString("}\n")
	b.WriteString("Set-Acl -LiteralPath $path -AclObject $acl\n")
	b.WriteString("Write-Host \"Droits synchronisés : $path ($($desired.Count) membre(s))\"\n")
	return b.String()
}

// EtatEspace describes the synchronization state of a space.
type EtatEspace struct {
	Path          string   `json:"path"`
	GroupName     string   `json:"group_name"`
	Pending       bool     `json:"pending"`
	Members       []string `json:"members"`
	FolderCreated bool     `json:"folder_created"`
}

// DossierConfig returns the configuration folder shared with Python.
func DossierConfig() (string, error) {
	return config.ConfigDir()
}

// ChargerConfig reads the configuration from a folder. Missing or
// corrupted file: default configuration.
func ChargerConfig(dir string) Config {
	donnees, err := os.ReadFile(filepath.Join(dir, FichierConfig))
	if err != nil {
		return ConfigParDefaut()
	}
	cfg := ConfigParDefaut()
	if err := json.Unmarshal(donnees, &cfg); err != nil {
		return ConfigParDefaut()
	}
	return cfg
}

// EnregistrerConfig writes the configuration to a folder.
func EnregistrerConfig(dir string, cfg Config) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("classspaces: création dossier config: %w", err)
	}
	return ecrireJSON(filepath.Join(dir, FichierConfig), cfg)
}

// ChargerEtat reads the synchronization state of the spaces.
func ChargerEtat(dir string) map[string]EtatEspace {
	etat := map[string]EtatEspace{}
	donnees, err := os.ReadFile(filepath.Join(dir, FichierEtat))
	if err != nil {
		return etat
	}
	if err := json.Unmarshal(donnees, &etat); err != nil {
		return map[string]EtatEspace{}
	}
	return etat
}

// EnregistrerEtat writes the synchronization state of the spaces.
func EnregistrerEtat(dir string, etat map[string]EtatEspace) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("classspaces: création dossier config: %w", err)
	}
	return ecrireJSON(filepath.Join(dir, FichierEtat), etat)
}

// ecrireJSON encodes to indented JSON (2 spaces), without HTML escaping, like
// the Python version (indent=2, ensure_ascii=False).
func ecrireJSON(dest string, valeur any) error {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(valeur); err != nil {
		return fmt.Errorf("classspaces: encodage JSON: %w", err)
	}
	// json.Encoder adds a final newline: identical to Python.
	if err := os.WriteFile(dest, []byte(b.String()), 0o600); err != nil {
		return fmt.Errorf("classspaces: écriture %s: %w", dest, err)
	}
	return nil
}

// NotifierCreationGroupe records a space as pending when a class group is
// created, and creates the folder if the path is reachable (Windows).
// It returns the planned path and true if the option is on, ("", false) otherwise.
func NotifierCreationGroupe(dir, groupDN, groupName string) (string, bool) {
	cfg := ChargerConfig(dir)
	if !cfg.AutoSurCreation {
		return "", false
	}
	nom := groupName
	if nom == "" {
		nom = config.DNName(groupDN)
	}
	path := cfg.ResolvePath(nom)

	etat := ChargerEtat(dir)
	entree := etat[groupDN]
	entree.Path = path
	entree.GroupName = nom
	entree.Pending = true
	if entree.Members == nil {
		entree.Members = []string{}
	}
	if runtime.GOOS == "windows" {
		if err := os.MkdirAll(path, 0o755); err == nil {
			entree.FolderCreated = true
		}
	}
	etat[groupDN] = entree
	_ = EnregistrerEtat(dir, etat)
	return path, true
}

// MarquerSynchronise records the synchronization state of a space.
func MarquerSynchronise(dir, groupDN string, membres []string) error {
	etat := ChargerEtat(dir)
	entree := etat[groupDN]
	entree.Members = append([]string{}, membres...)
	sort.Strings(entree.Members)
	entree.Pending = false
	etat[groupDN] = entree
	return EnregistrerEtat(dir, etat)
}
