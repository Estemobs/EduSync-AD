package classspaces

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	groupeDN = "CN=6emeA,OU=Classes,DC=lycee,DC=local"
	grpProfs = "CN=Profs,DC=lycee,DC=local"
	ouProfs  = "OU=Profs,DC=lycee,DC=local"
	eleve    = "CN=Alice Martin,OU=Classes,DC=lycee,DC=local"
	prof     = "CN=Jean Durand,OU=Profs,DC=lycee,DC=local"
)

func TestConfigResolvePath(t *testing.T) {
	cfg := ConfigParDefaut()
	if got := cfg.ResolvePath("6emeA"); got != `\\srv\classes\6emeA` {
		t.Errorf("ResolvePath = %q, expected %q", got, `\\srv\classes\6emeA`)
	}

	cfg = Config{PartageRacine: `\\fs01\partages\\`, ModeleDossier: `Classes\%GROUP%`}
	if got := cfg.ResolvePath("6emeB"); got != `\\fs01\partages\Classes\6emeB` {
		t.Errorf("custom ResolvePath = %q", got)
	}
}

func TestConfigValidate(t *testing.T) {
	if errs := ConfigParDefaut().Validate(); len(errs) != 0 {
		t.Errorf("invalid default config: %v", errs)
	}
	if errs := (Config{PartageRacine: " "}).Validate(); len(errs) == 0 {
		t.Error("an empty share root should be an error")
	}
	if errs := (Config{PartageRacine: "D:/classes", ModeleDossier: "%GROUP%"}).Validate(); !containsMot(errs, "UNC") {
		t.Errorf("a non-UNC path should be an error: %v", errs)
	}
	if errs := (Config{PartageRacine: `\\srv\c`, ModeleDossier: "classes"}).Validate(); !containsMot(errs, "%GROUP%") {
		t.Errorf("a template without %%GROUP%% should be an error: %v", errs)
	}
}

func containsMot(liste []string, mot string) bool {
	for _, s := range liste {
		if strings.Contains(s, mot) {
			return true
		}
	}
	return false
}

// TestConfigJSONParity checks that the JSON keys match the Python version.
func TestConfigJSONParity(t *testing.T) {
	donnees, err := json.Marshal(ConfigParDefaut())
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, cle := range []string{"share_root", "folder_template", "teachers_group", "teachers_ou", "auto_on_group_create"} {
		if !strings.Contains(string(donnees), `"`+cle+`"`) {
			t.Errorf("JSON key %q missing: %s", cle, donnees)
		}
	}
}

func TestClasserMembre(t *testing.T) {
	cfg := Config{GroupeProfs: grpProfs}
	if got := ClasserMembre(prof, []string{grpProfs}, cfg); got != RoleProf {
		t.Errorf("member of the teachers group = %q, expected prof", got)
	}

	cfg = Config{OUProfs: ouProfs}
	if got := ClasserMembre(prof, nil, cfg); got != RoleProf {
		t.Errorf("member of the teachers OU = %q, expected prof", got)
	}

	// Case-insensitive on the OU.
	cfg = Config{OUProfs: strings.ToUpper(ouProfs)}
	if got := ClasserMembre(strings.ToLower(prof), nil, cfg); got != RoleProf {
		t.Errorf("case-insensitive OU = %q, expected prof", got)
	}

	cfg = Config{GroupeProfs: grpProfs, OUProfs: ouProfs}
	if got := ClasserMembre(eleve, nil, cfg); got != RoleEleve {
		t.Errorf("student = %q, expected eleve", got)
	}

	// No rule → eleve.
	if got := ClasserMembre(eleve, nil, ConfigParDefaut()); got != RoleEleve {
		t.Errorf("without a rule = %q, expected eleve", got)
	}
}

func TestPlanShareNameEtMembres(t *testing.T) {
	plan := Plan{
		GroupDN:   groupeDN,
		GroupName: "6emeA",
		Path:      `\\srv\classes\6emeA`,
		Profs:     []string{"jdurand"},
		Eleves:    []string{"amartin"},
	}
	if got := plan.ShareName(); got != "6emeA" {
		t.Errorf("ShareName = %q, expected 6emeA", got)
	}
	membres := plan.Membres()
	if len(membres) != 2 || membres[0] != "jdurand" || membres[1] != "amartin" {
		t.Errorf("Membres = %v, expected [jdurand amartin]", membres)
	}
}

func TestPlanifierSync(t *testing.T) {
	diff := PlanifierSync([]string{"a", "b", "c"}, []string{"b", "c", "d"})
	if strings.Join(diff.Ajoutes, ",") != "d" {
		t.Errorf("Ajoutes = %v", diff.Ajoutes)
	}
	if strings.Join(diff.Retires, ",") != "a" {
		t.Errorf("Retires = %v", diff.Retires)
	}
	if strings.Join(diff.Inchanges, ",") != "b,c" {
		t.Errorf("Inchanges = %v", diff.Inchanges)
	}

	diff = PlanifierSync([]string{}, []string{"x", "y"})
	if strings.Join(diff.Ajoutes, ",") != "x,y" || len(diff.Retires) != 0 {
		t.Errorf("first sync = %+v", diff)
	}
}

func planTest() Plan {
	return Plan{
		GroupDN:   groupeDN,
		GroupName: "6emeA",
		Path:      `\\srv\classes\6emeA`,
		Profs:     []string{"jdurand"},
		Eleves:    []string{"amartin", "bbernard"},
	}
}

func TestScriptCreation(t *testing.T) {
	script := ScriptCreation([]Plan{planTest()}, "lycee.local")
	for _, attendu := range []string{
		"New-Item",
		"New-SmbShare",
		"-Name '6emeA'",
		`\\srv\classes\6emeA`,
		`lycee.local\jdurand:(OI)(CI)Modify`,
		`lycee.local\amartin:(OI)(CI)ReadAndExecute`,
		`BUILTIN\Administrators:(OI)(CI)FullControl`,
		`NT AUTHORITY\SYSTEM:(OI)(CI)FullControl`,
	} {
		if !strings.Contains(script, attendu) {
			t.Errorf("the creation script does not contain %q\n%s", attendu, script)
		}
	}
	if !strings.HasPrefix(script, "#Requires -RunAsAdministrator") {
		t.Error("the script must start with #Requires -RunAsAdministrator")
	}
}

func TestScriptCreationMultiPlans(t *testing.T) {
	plans := []Plan{
		planTest(),
		{GroupDN: groupeDN, GroupName: "5emeB", Path: `\\srv\classes\5emeB`},
	}
	script := ScriptCreation(plans, "lycee.local")
	if n := strings.Count(script, "New-SmbShare"); n != 2 {
		t.Errorf("New-SmbShare = %d occurrences, expected 2", n)
	}
	if !strings.Contains(script, "5emeB") {
		t.Error("the second space must appear")
	}
}

func TestScriptSync(t *testing.T) {
	script := ScriptSync(planTest(), "lycee.local", "", "")
	for _, attendu := range []string{
		"Import-Module ActiveDirectory",
		"Get-ADGroupMember",
		groupeDN,
		"Modify",
		"ReadAndExecute",
		"Get-Acl",
		"Set-Acl",
		"RemoveAccessRule",
		"AddAccessRule",
		"S-1-5-32-544",
		"S-1-5-18",
		"IsInherited",
		"$teachersGroup = $null",
		"$teachersOU = $null",
	} {
		if !strings.Contains(script, attendu) {
			t.Errorf("the sync script does not contain %q", attendu)
		}
	}
}

func TestScriptSyncReglesProfs(t *testing.T) {
	script := ScriptSync(planTest(), "lycee.local", grpProfs, ouProfs)
	if !strings.Contains(script, grpProfs) {
		t.Error("the teachers group must be injected")
	}
	if !strings.Contains(script, strings.ToLower(ouProfs)) {
		t.Error("the teachers OU must be injected in lowercase")
	}
}

func TestPersistanceConfig(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{PartageRacine: `\\fs\cls`, ModeleDossier: "%GROUP%", AutoSurCreation: false}
	if err := EnregistrerConfig(dir, cfg); err != nil {
		t.Fatalf("EnregistrerConfig: %v", err)
	}
	if got := ChargerConfig(dir); got != cfg {
		t.Errorf("config read again = %+v, expected %+v", got, cfg)
	}

	// Missing file.
	if got := ChargerConfig(t.TempDir()); got != ConfigParDefaut() {
		t.Errorf("missing file = %+v, expected the default", got)
	}

	// Corrupted file.
	mauvais := t.TempDir()
	if err := os.WriteFile(filepath.Join(mauvais, FichierConfig), []byte("{oops"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ChargerConfig(mauvais); got != ConfigParDefaut() {
		t.Errorf("corrupt file = %+v, expected the default", got)
	}
}

func TestPersistanceEtat(t *testing.T) {
	dir := t.TempDir()
	if err := MarquerSynchronise(dir, groupeDN, []string{"b", "a"}); err != nil {
		t.Fatalf("MarquerSynchronise: %v", err)
	}
	etat := ChargerEtat(dir)
	entree, ok := etat[groupeDN]
	if !ok {
		t.Fatal("entry missing from the state")
	}
	if strings.Join(entree.Members, ",") != "a,b" {
		t.Errorf("members = %v, expected [a b]", entree.Members)
	}
	if entree.Pending {
		t.Error("the synchronised space must no longer be pending")
	}
}

func TestNotifierCreationGroupe(t *testing.T) {
	dir := t.TempDir()

	// Option off.
	if err := EnregistrerConfig(dir, Config{PartageRacine: `\\srv\classes`, ModeleDossier: "%GROUP%", AutoSurCreation: false}); err != nil {
		t.Fatal(err)
	}
	if _, ok := NotifierCreationGroupe(dir, groupeDN, "6emeA"); ok {
		t.Error("option disabled: expected no creation")
	}
	if len(ChargerEtat(dir)) != 0 {
		t.Error("option disabled: expected no state")
	}

	// Option on.
	if err := EnregistrerConfig(dir, ConfigParDefaut()); err != nil {
		t.Fatal(err)
	}
	path, ok := NotifierCreationGroupe(dir, groupeDN, "6emeA")
	if !ok || path != `\\srv\classes\6emeA` {
		t.Errorf("path = %q (ok=%v)", path, ok)
	}
	etat := ChargerEtat(dir)
	entree := etat[groupeDN]
	if !entree.Pending || entree.Path != path || entree.GroupName != "6emeA" {
		t.Errorf("state = %+v", entree)
	}

	// Idempotent.
	NotifierCreationGroupe(dir, groupeDN, "6emeA")
	if len(ChargerEtat(dir)) != 1 {
		t.Errorf("the call must stay idempotent, state = %d entries", len(ChargerEtat(dir)))
	}
}

func TestNotifierNomDepuisDN(t *testing.T) {
	dir := t.TempDir()
	if err := EnregistrerConfig(dir, ConfigParDefaut()); err != nil {
		t.Fatal(err)
	}
	path, ok := NotifierCreationGroupe(dir, "CN=5emeB,OU=Classes,DC=lycee,DC=local", "")
	if !ok || path != `\\srv\classes\5emeB` {
		t.Errorf("path = %q, expected %q", path, `\\srv\classes\5emeB`)
	}
}
