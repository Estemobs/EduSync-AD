package grouptemplates

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// fauxAnnuaire keeps the OUs and groups created in memory.
type fauxAnnuaire struct {
	ous             []string
	groupes         []GroupeExistant
	creationsOU     []string
	creationsGroupe []creationGroupe
}

type creationGroupe struct {
	DN     string
	Sam    string
	Portee string
}

func (f *fauxAnnuaire) ListerOUEnfants(_ context.Context, parentDN string) ([]string, error) {
	suffixe := "," + parentDN
	var enfants []string
	for _, ou := range f.ous {
		if strings.HasSuffix(strings.ToLower(ou), strings.ToLower(suffixe)) {
			prefixe := ou[:len(ou)-len(suffixe)]
			if !strings.Contains(prefixe, ",") {
				enfants = append(enfants, ou)
			}
		}
	}
	return enfants, nil
}

func (f *fauxAnnuaire) CreerOU(_ context.Context, parentDN, rdn string) error {
	dn := "ou=" + rdn + "," + parentDN
	f.ous = append(f.ous, dn)
	f.creationsOU = append(f.creationsOU, dn)
	return nil
}

func (f *fauxAnnuaire) ListerGroupes(_ context.Context, conteneur string) ([]GroupeExistant, error) {
	suffixe := "," + conteneur
	var resultat []GroupeExistant
	for _, groupe := range f.groupes {
		if strings.HasSuffix(strings.ToLower(groupe.DN), strings.ToLower(suffixe)) {
			resultat = append(resultat, groupe)
		}
	}
	return resultat, nil
}

func (f *fauxAnnuaire) CreerGroupe(_ context.Context, dn, sam, portee string) error {
	f.groupes = append(f.groupes, GroupeExistant{DN: dn, SAM: sam})
	f.creationsGroupe = append(f.creationsGroupe, creationGroupe{DN: dn, Sam: sam, Portee: portee})
	return nil
}

const (
	domaineTest  = "lycee.local"
	baseDNTest   = "dc=lycee,dc=local"
	elevesDNTest = "ou=Eleves,dc=lycee,dc=local"
)

func chaine(valeur string) *string { return &valeur }

func optionsTest(dossier string) OptionsInstantiation {
	return OptionsInstantiation{
		OUParente:        chaine(elevesDNTest),
		DossierConfig:    dossier,
		DossierArtefacts: "",
	}
}

func TestInstancierFluxComplet(t *testing.T) {
	dossier := t.TempDir()
	annuaire := &fauxAnnuaire{}
	modele := modeleIntegre(t, "classe_eleve")
	opts := optionsTest(dossier)
	opts.DossierArtefacts = filepath.Join(dossier, "artefacts")

	resultat, err := Instancier(context.Background(), annuaire, modele, map[string]string{"classe": "3emeA"}, opts)
	if err != nil {
		t.Fatalf("instantiation: %v", err)
	}

	if !resultat.OUCreee {
		t.Fatal("the OU must be reported as created")
	}
	attenduOU := "ou=Eleves-3emeA," + elevesDNTest
	if resultat.OUDN != attenduOU {
		t.Fatalf("unexpected OU DN: %s", resultat.OUDN)
	}
	if len(resultat.Groupes) != 1 {
		t.Fatalf("expected 1 group, got %d", len(resultat.Groupes))
	}
	groupe := resultat.Groupes[0]
	if groupe.Nom != "3emeA" || groupe.DN != "cn=3emeA,"+attenduOU || groupe.Sam != "3emeA" || !groupe.Cree {
		t.Fatalf("unexpected group: %+v", groupe)
	}
	if len(annuaire.ous) != 1 || annuaire.ous[0] != attenduOU {
		t.Fatalf("OU not created in the directory: %v", annuaire.ous)
	}

	if !contientFragment(resultat.Enregistres, "profil") || !contientFragment(resultat.Enregistres, "home folder") {
		t.Fatalf("scoped configs not saved: %v", resultat.Enregistres)
	}
	profils := ChargerConfigsProfils(dossier)
	if _, ok := profils.OU[attenduOU]; !ok {
		t.Fatalf("profile not saved for %s: %v", attenduOU, profils.OU)
	}
	if _, ok := ChargerConfigsDossierPerso(dossier).OU[attenduOU]; !ok {
		t.Fatalf("home folder not saved for %s", attenduOU)
	}
}

func TestInstancierPorteesGroupes(t *testing.T) {
	annuaire := &fauxAnnuaire{}
	resultat, err := Instancier(context.Background(), annuaire,
		modeleIntegre(t, "personnel_admin"), map[string]string{}, optionsTest(t.TempDir()))
	if err != nil {
		t.Fatalf("instantiation: %v", err)
	}
	portees := map[string]string{}
	for _, creation := range annuaire.creationsGroupe {
		portees[creation.Sam] = creation.Portee
	}
	if portees["Administrateurs"] != "universal" || portees["Personnel-Admin"] != "global" {
		t.Fatalf("unexpected written scopes: %v", portees)
	}
	if resultat.OUDN != "ou=Personnel-Admin,"+elevesDNTest {
		t.Fatalf("unexpected OU DN: %s", resultat.OUDN)
	}
}

func TestInstancierIdempotence(t *testing.T) {
	annuaire := &fauxAnnuaire{}
	opts := optionsTest(t.TempDir())
	modele := modeleIntegre(t, "classe_eleve")
	valeurs := map[string]string{"classe": "3emeA"}

	premier, err := Instancier(context.Background(), annuaire, modele, valeurs, opts)
	if err != nil {
		t.Fatalf("first instantiation: %v", err)
	}
	second, err := Instancier(context.Background(), annuaire, modele, valeurs, opts)
	if err != nil {
		t.Fatalf("second instantiation: %v", err)
	}
	if !premier.OUCreee || second.OUCreee {
		t.Fatal("the second instantiation must not create the OU again")
	}
	if !premier.Groupes[0].Cree || second.Groupes[0].Cree {
		t.Fatal("the second instantiation must not create the group again")
	}
	if len(annuaire.ous) != 1 {
		t.Fatalf("expected a single OU: %v", annuaire.ous)
	}
	if len(annuaire.creationsGroupe) != 1 {
		t.Fatalf("expected a single created group: %v", annuaire.creationsGroupe)
	}
}

func TestInstancierSansOUGroupesDansParent(t *testing.T) {
	annuaire := &fauxAnnuaire{}
	modele := modeleIntegre(t, "personnel_admin").Clone()
	modele.MotifOU = ""

	resultat, err := Instancier(context.Background(), annuaire, modele, map[string]string{}, optionsTest(t.TempDir()))
	if err != nil {
		t.Fatalf("instantiation: %v", err)
	}
	if resultat.OUDN != "" || resultat.OUCreee {
		t.Fatalf("expected no dedicated OU: %+v", resultat)
	}
	for _, groupe := range resultat.Groupes {
		if !strings.HasSuffix(groupe.DN, ","+elevesDNTest) {
			t.Fatalf("group outside the parent OU: %s", groupe.DN)
		}
	}
}

func TestInstancierDossierPersoGlobal(t *testing.T) {
	dossier := t.TempDir()
	annuaire := &fauxAnnuaire{}
	modele := modeleIntegre(t, "service_technique")

	if _, err := Instancier(context.Background(), annuaire, modele, map[string]string{}, optionsTest(dossier)); err != nil {
		t.Fatalf("instantiation: %v", err)
	}
	if ChargerConfigsDossierPerso(dossier).General != nil {
		t.Fatal("the global config must not be written by default")
	}

	opts := optionsTest(dossier)
	opts.DossierPersoGlobal = true
	resultat, err := Instancier(context.Background(), annuaire, modele, map[string]string{}, opts)
	if err != nil {
		t.Fatalf("instantiation: %v", err)
	}
	if !contientFragment(resultat.Enregistres, "global") {
		t.Fatalf("global save missing: %v", resultat.Enregistres)
	}
	if general := ChargerConfigsDossierPerso(dossier).General; general == nil || general.RacinePartage != RacinePartagePersoDefaut {
		t.Fatal("the global configuration of the home folders was not written")
	}
}

func TestInstancierArtefacts(t *testing.T) {
	dossier := t.TempDir()
	artefacts := filepath.Join(dossier, "arts")
	annuaire := &fauxAnnuaire{}
	opts := optionsTest(dossier)
	opts.DossierArtefacts = artefacts

	resultat, err := Instancier(context.Background(), annuaire,
		modeleIntegre(t, "classe_eleve"), map[string]string{"classe": "3emeA"}, opts)
	if err != nil {
		t.Fatalf("instantiation: %v", err)
	}

	entrees, err := os.ReadDir(artefacts)
	if err != nil {
		t.Fatalf("reading the artefacts: %v", err)
	}
	var noms []string
	for _, entree := range entrees {
		noms = append(noms, entree.Name())
	}
	sort.Strings(noms)
	attendus := []string{"espaces_classes.ps1", "instantiation-3emeA.json", "mapping-lecteur-h.bat"}
	if strings.Join(noms, ",") != strings.Join(attendus, ",") {
		t.Fatalf("unexpected artefacts: %v", noms)
	}

	brut, err := os.ReadFile(filepath.Join(artefacts, "mapping-lecteur-h.bat"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(string(brut), "\ufeff") {
		t.Fatal("a .bat must never start with a BOM")
	}
	if !strings.HasPrefix(string(brut), "@echo off") {
		t.Fatalf("unexpected .bat content: %q", string(brut))
	}

	partage := lireSansBOM(t, filepath.Join(artefacts, "espaces_classes.ps1"))
	if !strings.Contains(partage, "New-SmbShare -Name '3emeA'") {
		t.Fatalf("SMB share missing:\n%s", partage)
	}
	if !strings.Contains(partage, `\\srv\classes\3emeA`) {
		t.Fatalf("space path missing:\n%s", partage)
	}

	if resultat.CheminRapport == "" {
		t.Fatal("the report path must be set")
	}
	if _, err := os.Stat(resultat.CheminRapport); err != nil {
		t.Fatalf("report missing: %v", err)
	}
}

func TestInstancierRapport(t *testing.T) {
	dossier := t.TempDir()
	artefacts := filepath.Join(dossier, "arts2")
	annuaire := &fauxAnnuaire{}
	modele := modeleIntegre(t, "classe_eleve")
	modele.Licences = []string{"SkuA3-student"}
	opts := optionsTest(dossier)
	opts.DossierArtefacts = artefacts

	_, err := Instancier(context.Background(), annuaire, modele, map[string]string{"classe": "6emeB"}, opts)
	if err != nil {
		t.Fatalf("instantiation: %v", err)
	}

	contenu, err := os.ReadFile(filepath.Join(artefacts, "instantiation-6emeB.json"))
	if err != nil {
		t.Fatal(err)
	}
	var rapport map[string]any
	if err := json.Unmarshal(contenu, &rapport); err != nil {
		t.Fatalf("unreadable report: %v", err)
	}

	valeurs, _ := carteAny(rapport["valeurs"])
	if valeurs["classe"] != "6emeB" {
		t.Fatalf("unexpected values: %v", valeurs)
	}
	if rapport["ou_parente"] != elevesDNTest {
		t.Fatalf("unexpected parent OU: %v", rapport["ou_parente"])
	}
	groupes, _ := rapport["groupes"].([]any)
	premier, _ := carteAny(groupes[0])
	if premier["scope"] != "global" {
		t.Fatalf("unexpected group scope: %v", premier["scope"])
	}
	heures, _ := carteAny(rapport["heures_connexion"])
	if heures["preset"] != "Heures cours" || heures["resume"] == "" {
		t.Fatalf("unexpected logon hours: %v", heures)
	}
	politique, _ := carteAny(rapport["politique_mdp"])
	if politique["longueur"] != float64(12) {
		t.Fatalf("unexpected password policy: %v", politique)
	}
	licences, _ := rapport["licences_o365"].([]any)
	if len(licences) != 1 || licences[0] != "SkuA3-student" {
		t.Fatalf("unexpected licences: %v", licences)
	}
	dossierPerso, _ := carteAny(rapport["dossier_personnel"])
	if dossierPerso["drive_letter"] != "H:" {
		t.Fatalf("unexpected home folder: %v", dossierPerso)
	}
	if rapport["horodatage"] == "" {
		t.Fatal("timestamp missing")
	}
}

func TestInstancierSansArtefacts(t *testing.T) {
	resultat, err := Instancier(context.Background(), &fauxAnnuaire{},
		modeleIntegre(t, "classe_eleve"), map[string]string{"classe": "X"}, optionsTest(t.TempDir()))
	if err != nil {
		t.Fatalf("instantiation: %v", err)
	}
	if len(resultat.Artefacts) != 0 || resultat.CheminRapport != "" {
		t.Fatalf("expected no artefact: %+v", resultat)
	}
}

func TestInstancierResume(t *testing.T) {
	resultat, err := Instancier(context.Background(), &fauxAnnuaire{},
		modeleIntegre(t, "classe_eleve"), map[string]string{"classe": "3emeA"}, optionsTest(t.TempDir()))
	if err != nil {
		t.Fatalf("instantiation: %v", err)
	}
	resume := resultat.Resume()
	for _, fragment := range []string{"Student class", "ou=Eleves-3emeA", "created", "1 created"} {
		if !strings.Contains(resume, fragment) {
			t.Fatalf("fragment %q missing from the summary:\n%s", fragment, resume)
		}
	}
}

func TestInstancierEchecsAvantEcriture(t *testing.T) {
	annuaire := &fauxAnnuaire{}

	// Valeurs manquantes.
	_, err := Instancier(context.Background(), annuaire,
		modeleIntegre(t, "classe_eleve"), map[string]string{}, optionsTest(t.TempDir()))
	if err == nil || !strings.Contains(err.Error(), "classe") {
		t.Fatalf("a missing value should be an error: %v", err)
	}
	if len(annuaire.ous) != 0 || len(annuaire.groupes) != 0 {
		t.Fatal("nothing must be written to the AD before the validation")
	}

	// Script invalide.
	modele := modeleIntegre(t, "classe_eleve").Clone()
	script := *modele.ScriptLogon
	script.Contenu = ""
	modele.ScriptLogon = &script
	_, err = Instancier(context.Background(), annuaire, modele,
		map[string]string{"classe": "X"}, optionsTest(t.TempDir()))
	if err == nil || !strings.Contains(err.Error(), "script content") {
		t.Fatalf("an invalid script should be an error: %v", err)
	}
	if len(annuaire.ous) != 0 {
		t.Fatal("nothing must be written to the AD before the script is validated")
	}

	// Missing parent OU.
	opts := optionsTest(t.TempDir())
	opts.OUParente = chaine("")
	_, err = Instancier(context.Background(), annuaire,
		modeleIntegre(t, "classe_eleve"), map[string]string{"classe": "X"}, opts)
	if err == nil || !strings.Contains(err.Error(), "No parent OU") {
		t.Fatalf("a missing parent OU should be an error: %v", err)
	}
}

func TestResultatToDictSerialisable(t *testing.T) {
	resultat := &ResultatInstantiation{IDModele: "x", NomModele: "X"}
	donnees := resultat.ToDict()
	if donnees["id"] != "x" {
		t.Fatalf("unexpected id: %v", donnees["id"])
	}
	if groupes, _ := donnees["groupes"].([]any); len(groupes) != 0 {
		t.Fatalf("expected an empty list of groups: %v", groupes)
	}
	if _, err := json.Marshal(donnees); err != nil {
		t.Fatalf("result cannot be serialised: %v", err)
	}
	if !strings.Contains(resultat.Resume(), "Template \"X\" instantiated.") {
		t.Fatalf("unexpected summary: %s", resultat.Resume())
	}
}

// lireSansBOM reads a file and removes the UTF-8 BOM if there is one.
func lireSansBOM(t *testing.T, chemin string) string {
	t.Helper()
	contenu, err := os.ReadFile(chemin)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimPrefix(string(contenu), "\ufeff")
}
