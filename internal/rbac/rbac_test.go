package rbac

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

const (
	ouA    = "OU=3emeA,OU=eleves,DC=lycee,DC=local"
	ouB    = "OU=3emeB,OU=eleves,DC=lycee,DC=local"
	groupe = "CN=3emeA,OU=groupes,DC=lycee,DC=local"
)

// grantTest builds a test delegate.
func grantTest(options ...func(*Grant)) Grant {
	grant := Grant{ID: UniqueGrantID(nil), Operateur: "alice", Role: LectureSeule, Actif: true}
	for _, option := range options {
		option(&grant)
	}
	return grant
}

func avecID(id string) func(*Grant)        { return func(g *Grant) { g.ID = id } }
func avecOperateur(op string) func(*Grant) { return func(g *Grant) { g.Operateur = op } }
func avecRole(role Role) func(*Grant)      { return func(g *Grant) { g.Role = role } }
func avecSite(site string) func(*Grant)    { return func(g *Grant) { g.Site = site } }
func avecOUs(ous ...string) func(*Grant)   { return func(g *Grant) { g.OUs = ous } }
func avecGroupes(g ...string) func(*Grant) { return func(grant *Grant) { grant.Groupes = g } }
func inactif() func(*Grant)                { return func(g *Grant) { g.Actif = false } }

// ─── Role matrix ─────────────────────────────────────────────────────────

func TestMatriceDesRoles(t *testing.T) {
	var valeurs []string
	for _, role := range RoleOrder {
		valeurs = append(valeurs, string(role))
	}
	attendu := []string{"super_admin", "admin_site", "admin_classe", "helpdesk", "lecture_seule"}
	if len(valeurs) != len(attendu) {
		t.Fatalf("RoleOrder = %v", valeurs)
	}
	for i := range attendu {
		if valeurs[i] != attendu[i] {
			t.Fatalf("RoleOrder = %v", valeurs)
		}
	}
	if len(RolePermissions) != len(RoleOrder) || len(RoleLabels) != len(RoleOrder) {
		t.Errorf("the matrices should cover all the roles")
	}
	for _, role := range RoleOrder {
		for permission := range RolePermissions[role] {
			if _, ok := Permissions[permission]; !ok {
				t.Errorf("invented permission %q for %s", permission, role)
			}
		}
		lecture := false
		for _, p := range ReadPermissions {
			if RolePermissions[role][p] {
				lecture = true
			}
		}
		if !lecture {
			t.Errorf("%s cannot read", role)
		}
	}
}

func TestSuperAdminPossedeTout(t *testing.T) {
	if len(RolePermissions[SuperAdmin]) != len(Permissions) {
		t.Errorf("super_admin = %d permissions", len(RolePermissions[SuperAdmin]))
	}
}

func TestAdminSiteToutSaufDelegation(t *testing.T) {
	if len(RolePermissions[AdminSite]) != len(Permissions)-1 || RolePermissions[AdminSite]["admin"] {
		t.Errorf("admin_site = %v", RolePermissions[AdminSite])
	}
}

func TestLectureSeuleNeLitQue(t *testing.T) {
	if len(RolePermissions[LectureSeule]) != len(ReadPermissions) {
		t.Errorf("lecture_seule = %v", RolePermissions[LectureSeule])
	}
}

func TestSeulSuperAdminGereLaDelegation(t *testing.T) {
	for _, role := range RoleOrder {
		if RolePermissions[role]["admin"] && role != SuperAdmin {
			t.Errorf("%s manages the delegation", role)
		}
	}
}

func TestRolesScopesSansAdministrationNiSuppression(t *testing.T) {
	for _, role := range ScopedRoles {
		perms := RolePermissions[role]
		if perms["admin"] || perms["delete_user"] || perms["delete_ou"] {
			t.Errorf("%s = %v", role, perms)
		}
	}
}

func TestRoleCreantDesComptesPeutFinirLeCycle(t *testing.T) {
	for _, role := range RoleOrder {
		perms := RolePermissions[role]
		if perms["create_user"] && (!perms["reset_password"] || !perms["disable_account"]) {
			t.Errorf("%s creates accounts but cannot finish the cycle", role)
		}
	}
}

func TestHelpdeskReinitialiseMaisNeCreeJamais(t *testing.T) {
	perms := RolePermissions[Helpdesk]
	for _, requis := range []string{"reset_password", "disable_account", "modify_user"} {
		if !perms[requis] {
			t.Errorf("helpdesk without %s", requis)
		}
	}
	if perms["create_user"] || perms["delete_user"] {
		t.Errorf("helpdesk = %v", perms)
	}
}

func TestRoleLabelEstLaLegendeFrancaise(t *testing.T) {
	if RoleLabel(AdminClasse) != "Class admin" {
		t.Errorf("label = %q", RoleLabel(AdminClasse))
	}
	if grantTest(avecRole(Helpdesk)).RoleLabel() != "Helpdesk" {
		t.Error("wrong RoleLabel for the delegate")
	}
}

// ─── Operator → role resolution ──────────────────────────────────────────

func TestAucunDelegueGardeLEAccesComplet(t *testing.T) {
	policy := PolicyForGrants("admin", "lycee.local", []Grant{})
	if policy.Role != SuperAdmin || !policy.CanManageDelegation() {
		t.Errorf("policy = %+v", policy)
	}
	if !contient(policy.Source, "no delegate") {
		t.Errorf("source = %q", policy.Source)
	}
}

func TestOperateurAbsentEstLectureSeule(t *testing.T) {
	grants := []Grant{grantTest(avecOperateur("alice"), avecRole(AdminSite))}
	policy := PolicyForGrants("bob", "lycee.local", grants)
	if policy.Role != LectureSeule || policy.Has("create_user") || policy.CanManageDelegation() {
		t.Errorf("policy = %+v", policy)
	}
	if !contient(policy.Source, "not listed") {
		t.Errorf("source = %q", policy.Source)
	}
}

func TestDeleguesInactifsNeRestreignentPersonne(t *testing.T) {
	grants := []Grant{grantTest(avecOperateur("alice"), avecRole(AdminSite), inactif())}
	if PolicyForGrants("alice", "lycee.local", grants).Role != SuperAdmin {
		t.Error("alice should stay super_admin")
	}
	if PolicyForGrants("bob", "lycee.local", grants).Role != SuperAdmin {
		t.Error("bob should stay super_admin")
	}
}

func TestDelegueCorrespondantAppliqueRoleEtPortees(t *testing.T) {
	grants := []Grant{grantTest(avecRole(AdminClasse), avecOUs(ouA))}
	policy := PolicyForGrants("alice", "lycee.local", grants)
	if policy.Role != AdminClasse || len(policy.OUs) != 1 || !policy.IsScoped() || policy.Readonly() {
		t.Errorf("policy = %+v", policy)
	}
	if !contient(policy.Source, "alice") {
		t.Errorf("source = %q", policy.Source)
	}
}

func TestNomOperateurNormalise(t *testing.T) {
	grants := []Grant{grantTest(avecOperateur(`LYCEE\alice`), avecRole(Helpdesk), avecOUs(ouA))}
	for _, nom := range []string{"alice", "ALICE", " alice ", `lycee\alice`, "alice@lycee.local"} {
		if PolicyForGrants(nom, "lycee.local", grants).Role != Helpdesk {
			t.Errorf("name %q not normalised", nom)
		}
	}
}

func TestDelegueDUnAutreSiteNeSAppliquePas(t *testing.T) {
	grants := []Grant{
		grantTest(avecOperateur("alice"), avecRole(AdminSite), avecSite("college-b.local")),
		grantTest(avecOperateur("bob"), avecRole(Helpdesk), avecOUs(ouA)),
	}
	if PolicyForGrants("alice", "lycee.local", grants).Role != LectureSeule {
		t.Error("alice should not apply to another site")
	}
	if PolicyForGrants("alice", "", grants).Role != LectureSeule {
		t.Error("alice without a site should not apply")
	}
	if PolicyForGrants("alice", "COLLEGE-B.LOCAL", grants).Role != AdminSite {
		t.Error("alice should apply to her site")
	}
	if PolicyForGrants("bob", "autre.local", grants).Role != Helpdesk {
		t.Error("bob (empty site) should apply everywhere")
	}
}

func TestMatchingGrantsFiltreRoleSiteActivation(t *testing.T) {
	grants := []Grant{
		grantTest(avecID("g1"), avecOperateur("alice"), avecRole(AdminSite), avecSite("b.local")),
		grantTest(avecID("g2"), avecOperateur("alice"), avecRole(Helpdesk), avecOUs(ouA)),
		grantTest(avecID("g3"), avecOperateur("alice"), avecRole(LectureSeule), inactif()),
	}
	matched := MatchingGrants(grants, "alice", "lycee.local")
	if len(matched) != 1 || matched[0].ID != "g2" {
		t.Errorf("matched = %+v", matched)
	}
	if len(MatchingGrants(grants, "charlie", "lycee.local")) != 0 {
		t.Error("charlie should not match anything")
	}
}

func TestCumulGardeLeRoleLePlusLargeEtLUnionDesPortees(t *testing.T) {
	grants := []Grant{
		grantTest(avecID("g1"), avecOperateur("alice"), avecRole(Helpdesk), avecOUs(ouA), avecGroupes(groupe)),
		grantTest(avecID("g2"), avecOperateur("alice"), avecRole(AdminClasse), avecOUs(ouB)),
	}
	policy := PolicyForGrants("alice", "lycee.local", grants)
	if policy.Role != AdminClasse {
		t.Errorf("role = %s", policy.Role)
	}
	if len(policy.OUs) != 2 || len(policy.Groupes) != 1 {
		t.Errorf("scopes = %+v", policy)
	}
}

// ─── Scopes ──────────────────────────────────────────────────────────────

func TestNormalizeDN(t *testing.T) {
	attendu := "ou=3emea,ou=eleves,dc=lycee,dc=local"
	if got := NormalizeDN(" OU = 3emeA , OU = eleves , DC=lycee , DC=local "); got != attendu {
		t.Errorf("NormalizeDN = %q", got)
	}
	if NormalizeDN("") != "" {
		t.Error("NormalizeDN(\"\") should be empty")
	}
}

func TestDNInScopesCouvreLeSousArbre(t *testing.T) {
	if !DNInScopes(ouA, []string{ouA}) {
		t.Error("the root DN should be in the scopes")
	}
	if !DNInScopes("cn=thomas.martin,"+ouA, []string{ouA}) {
		t.Error("a child should be in the scopes")
	}
	if !DNInScopes("ou=3emeA-2,"+ouA, []string{ouA}) {
		t.Error("a sub-OU should be in the scopes")
	}
	if !DNInScopes("cn=3emeA,ou=groupes,dc=lycee,dc=local", []string{"OU=groupes,DC=lycee,DC=local"}) {
		t.Error("a group should be in its scope")
	}
}

func TestDNInScopesInsensibleCasseEtEspaces(t *testing.T) {
	if !DNInScopes("cn=thomas martin, "+ouA, []string{ouA}) {
		t.Error("spaces not tolerated")
	}
	if !DNInScopes("cn=ThomasMartin,ou=3emea,ou=eleves,dc=lycee,dc=local",
		[]string{"OU = 3emeA , OU = eleves , DC=lycee, DC=local"}) {
		t.Error("case not tolerated")
	}
}

func TestDNInScopesRejetteFreresEtVides(t *testing.T) {
	if DNInScopes(ouB, []string{ouA}) {
		t.Error("OU_B should not be in OU_A")
	}
	if DNInScopes("cn=thomas.martin,"+ouB, []string{ouA}) {
		t.Error("a child of OU_B should not be in OU_A")
	}
	if DNInScopes("", []string{ouA}) || DNInScopes(ouA, nil) || DNInScopes(ouA, []string{""}) {
		t.Error("the empty values should be rejected")
	}
}

func TestRoleScopeNEcritQueDansSesPortees(t *testing.T) {
	policy := &Policy{Operator: "alice", Role: AdminClasse, OUs: []string{ouA}, Groupes: []string{groupe}}
	if !policy.May("create_ou", "ou=4emeB,"+ouA) {
		t.Error("in scope: should be allowed")
	}
	if !policy.May("create_group", groupe) {
		t.Error("delegated group: should be allowed")
	}
	if policy.May("create_ou", ouB) || policy.May("create_ou", "cn=thomas.martin,"+ouB) {
		t.Error("out of scope: should be refused")
	}
	if policy.May("move_user", "cn=thomas.martin,"+ouA, ouB) {
		t.Error("all the targets must be covered")
	}
}

func TestLecturesJamaisScoped(t *testing.T) {
	policy := &Policy{Operator: "alice", Role: AdminClasse, OUs: []string{ouA}}
	if !policy.May("read_user", ouB) || !policy.May("export_data", ouB) || !policy.May("read_audit") {
		t.Error("reads should never be limited")
	}
}

func TestRoleScopeSansPorteeNecritPas(t *testing.T) {
	policy := &Policy{Operator: "alice", Role: Helpdesk}
	if policy.May("reset_password", "cn=Existing User,"+ouA) || policy.May("disable_account", ouA) {
		t.Error("a scoped role without a scope should not write")
	}
}

func TestRoleNonScopeIgnoreLesPortees(t *testing.T) {
	policy := &Policy{Operator: "alice", Role: AdminSite}
	if !policy.May("delete_ou", ouB) || !policy.May("move_user", "cn=x,"+ouB, ouA) {
		t.Error("a role that is not scoped should not be limited")
	}
}

// ─── Decisions ───────────────────────────────────────────────────────────

func TestCheckLeveUnMessageExploitable(t *testing.T) {
	policy := &Policy{Operator: "bob", Role: LectureSeule}
	err := policy.Check("delete_user", ouA)
	if !errors.Is(err, ErrInsufficientRights) {
		t.Fatalf("error = %v", err)
	}
	message := err.Error()
	for _, attendu := range []string{"Permanently delete an account", "Read only", "bob"} {
		if !contient(message, attendu) {
			t.Errorf("message %q without %q", message, attendu)
		}
	}
}

func TestCheckRefuseUnePermissionNonDeclaree(t *testing.T) {
	policy := &Policy{Operator: "admin", Role: SuperAdmin}
	err := policy.Check("une_permission_inventee")
	if !errors.Is(err, ErrInsufficientRights) || !contient(err.Error(), "security lock") {
		t.Errorf("error = %v", err)
	}
}

func TestCheckRefuseUneCibleHorsPortee(t *testing.T) {
	policy := &Policy{Operator: "alice", Role: AdminClasse, OUs: []string{ouA}}
	err := policy.Check("create_ou", ouB)
	if !errors.Is(err, ErrInsufficientRights) || !contient(err.Error(), "outside the OUs") {
		t.Errorf("error = %v", err)
	}
	if !contient(err.Error(), ouA) {
		t.Errorf("message %q without the scope", err.Error())
	}
}

func TestCheckPasseQuandAutorise(t *testing.T) {
	policy := &Policy{Operator: "alice", Role: AdminClasse, OUs: []string{ouA}}
	if err := policy.Check("create_ou", "ou=4emeB,"+ouA); err != nil {
		t.Errorf("in scope: %v", err)
	}
	if err := policy.Check("read_user", ouB); err != nil {
		t.Errorf("read: %v", err)
	}
}

func TestHasAnyEtDescribe(t *testing.T) {
	policy := &Policy{Operator: "alice", Role: Helpdesk, OUs: []string{ouA}, Groupes: []string{groupe}}
	if !policy.HasAny("delete_user", "reset_password") {
		t.Error("HasAny should be true")
	}
	if policy.HasAny("delete_user", "create_user") {
		t.Error("HasAny should be false")
	}
	described := policy.Describe()
	if !contient(described, "Helpdesk") || !contient(described, "1 OU, 1 group(s)") {
		t.Errorf("describe = %q", described)
	}
	if !(&Policy{Operator: "bob", Role: LectureSeule}).Readonly() {
		t.Error("lecture_seule should be readonly")
	}
}

// ─── Persistence (delegations.json) ──────────────────────────────────────

func TestDelegationsAllerRetourEnClair(t *testing.T) {
	chemin := filepath.Join(t.TempDir(), "delegations.json")
	grants := []Grant{
		grantTest(avecID(UniqueGrantID(nil)), avecRole(AdminClasse), avecOUs(ouA), avecGroupes(groupe)),
		grantTest(avecID(UniqueGrantID(nil)), avecOperateur("bob"), avecRole(Helpdesk), avecSite("b.local")),
	}
	if err := SauvegarderGrants(grants, chemin); err != nil {
		t.Fatalf("SauvegarderGrants: %v", err)
	}

	brut, err := os.ReadFile(chemin)
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Version int     `json:"version"`
		Grants  []Grant `json:"grants"`
	}
	if err := json.Unmarshal(brut, &payload); err != nil {
		t.Fatalf("JSON: %v", err)
	}
	if payload.Version != 1 || payload.Grants[0].Operateur != "alice" {
		t.Errorf("payload = %+v", payload)
	}

	relus, err := ChargerGrants(chemin)
	if err != nil {
		t.Fatalf("ChargerGrants: %v", err)
	}
	if len(relus) != len(grants) {
		t.Fatalf("relus = %+v", relus)
	}
	for i := range grants {
		if relus[i].ID != grants[i].ID || relus[i].Role != grants[i].Role ||
			relus[i].Actif != grants[i].Actif || relus[i].Site != grants[i].Site {
			t.Errorf("delegate %d = %+v, expected %+v", i, relus[i], grants[i])
		}
		if len(relus[i].OUs) != len(grants[i].OUs) || len(relus[i].Groupes) != len(grants[i].Groupes) {
			t.Errorf("scopes %d = %+v", i, relus[i])
		}
	}
}

func TestFichierAbsentOuCorrompuDonneAucunDelegue(t *testing.T) {
	dir := t.TempDir()
	if grants, err := ChargerGrants(filepath.Join(dir, "absent.json")); err != nil || len(grants) != 0 {
		t.Errorf("missing: %v %v", grants, err)
	}
	casse := filepath.Join(dir, "delegations.json")
	if err := os.WriteFile(casse, []byte("{ pas du json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if grants, _ := ChargerGrants(casse); len(grants) != 0 {
		t.Errorf("broken json: %+v", grants)
	}
	if err := os.WriteFile(casse, []byte(`{"grants": "pas une liste"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if grants, _ := ChargerGrants(casse); len(grants) != 0 {
		t.Errorf("grants is not a list: %+v", grants)
	}
}

func TestRoleInconnuRepliLectureSeule(t *testing.T) {
	chemin := filepath.Join(t.TempDir(), "delegations.json")
	if err := os.WriteFile(chemin,
		[]byte(`{"version":1,"grants":[{"id":"g1","operateur":"alice","role":"roi"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	grants, err := ChargerGrants(chemin)
	if err != nil {
		t.Fatal(err)
	}
	if len(grants) != 1 || grants[0].Role != LectureSeule || !grants[0].Actif {
		t.Errorf("grants = %+v", grants)
	}
}

func TestBuildPolicyLitLeFichier(t *testing.T) {
	chemin := filepath.Join(t.TempDir(), "delegations.json")
	if err := SauvegarderGrants([]Grant{grantTest(avecRole(AdminSite))}, chemin); err != nil {
		t.Fatal(err)
	}
	policy, err := BuildPolicy("alice", "lycee.local", chemin)
	if err != nil {
		t.Fatal(err)
	}
	if policy.Role != AdminSite {
		t.Errorf("alice = %s", policy.Role)
	}
	bob, err := BuildPolicy("bob", "lycee.local", chemin)
	if err != nil {
		t.Fatal(err)
	}
	if bob.Role != LectureSeule {
		t.Errorf("bob = %s", bob.Role)
	}
}

func TestFindGrantEtIDsUniques(t *testing.T) {
	grants := []Grant{grantTest(avecID("g1")), grantTest(avecID("g2"))}
	if g := FindGrant(grants, "g2"); g == nil || g.Operateur != "alice" {
		t.Errorf("FindGrant = %+v", g)
	}
	if FindGrant(grants, "") != nil || FindGrant(grants, "inconnu") != nil {
		t.Error("FindGrant should return nil")
	}
	for i := 0; i < 50; i++ {
		id := UniqueGrantID(grants)
		if id == "g1" || id == "g2" {
			t.Errorf("identifier already taken: %q", id)
		}
	}
	if UniqueGrantID(nil) == "" {
		t.Error("empty identifier")
	}
}

func TestValidateExpliqueCeQuiManque(t *testing.T) {
	erreurs := grantTest(avecOperateur("   ")).Validate()
	if len(erreurs) != 1 || erreurs[0] != "The account of the operator is required." {
		t.Errorf("errors = %v", erreurs)
	}
	if !contientListe(grantTest(avecRole(AdminClasse)).Validate(), "at least one scope") {
		t.Error("the scoped role without a scope should be refused")
	}
	if !contientListe(grantTest(avecOUs("pas-un-dn")).Validate(), "DN expected") {
		t.Error("a scope without \"=\" should be refused")
	}
	if len(grantTest(avecRole(AdminSite), avecOUs(ouA)).Validate()) != 0 {
		t.Error("a valid delegate should be accepted")
	}
}

// contient tells whether foin holds aiguille.
func contient(foin, aiguille string) bool {
	for i := 0; i+len(aiguille) <= len(foin); i++ {
		if foin[i:i+len(aiguille)] == aiguille {
			return true
		}
	}
	return false
}

// contientListe tells whether one of the strings holds cible.
func contientListe(valeurs []string, cible string) bool {
	for _, v := range valeurs {
		if contient(v, cible) {
			return true
		}
	}
	return false
}
