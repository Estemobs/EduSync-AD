package ui

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-ldap/ldap/v3"

	"github.com/estemobs/EduSync-AD/internal/audit"
	"github.com/estemobs/EduSync-AD/internal/models"
)

func TestClassOU(t *testing.T) {
	const base = "DC=school,DC=example"
	for parent, want := range map[string]string{
		"":                         "OU=7A,OU=Eleves," + base,
		"OU=Classes":               "OU=7A,OU=Classes," + base,
		"OU=Year 7,OU=Sch," + base: "OU=7A,OU=Year 7,OU=Sch," + base,
	} {
		if got := classOU("7A", parent, base); got != want {
			t.Errorf("classOU(7A, %q) = %q, want %q", parent, got, want)
		}
	}
}

func TestClassGroupDN(t *testing.T) {
	const base, target = "DC=school,DC=example", "OU=7A,OU=Students,DC=school,DC=example"
	const shared, elsewhere = "OU=Groupes," + base, "CN=7A,OU=Groups,OU=School," + base
	for name, c := range map[string]struct {
		existing []string
		found    string
		want     string
	}{
		"nothing exists":        {nil, "", "CN=7A," + target},
		"shared OU":             {[]string{shared}, "", "CN=7A," + shared},
		"group beside accounts": {[]string{shared, "CN=7A," + target}, elsewhere, "CN=7A," + target},
		"group elsewhere":       {[]string{shared}, elsewhere, elsewhere},
	} {
		exists := func(dn string) bool { return slices.Contains(c.existing, dn) }
		find := func(string) string { return c.found }
		if got := classGroupDN("7A", target, base, exists, find); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// Administration groups must never be picked up from a class name.
func TestFindClassGroupOnRealAD(t *testing.T) {
	b := newADBrowser(t)
	pool, err := b.s.getPool(b.session())
	if err != nil {
		t.Fatal(err)
	}
	find := findClassGroup(context.Background(), pool, testBaseDN)
	for _, name := range []string{"Domain Admins", "Administrators", "DnsAdmins", "Domain Users", "*", "No such group"} {
		if dn := find(name); dn != "" {
			t.Errorf("%s: %s must not be returned", name, dn)
		}
	}
	if dn := find("classe_6e_a"); !strings.HasPrefix(dn, "CN=Classe_6e_A,") {
		t.Errorf("class group not found: %q", dn)
	}
}

func TestApplyRowEdits(t *testing.T) {
	simulated := models.GeneratedUser{Identifiant: "a.b", AdresseMail: "a.b@x", MotDePasse: "Secret1!", OUCible: "OU=A", Groupe: "CN=G"}
	got := applyRowEdits(url.Values{
		"lignes[1].identifiant": {" new.name "}, "lignes[1].mdp": {" Spaces 1 "}, "lignes[1].groupe": {""},
		"lignes[0].mail": {"other@x"},
	}, 1, simulated)
	want := simulated
	want.Identifiant, want.MotDePasse, want.Groupe = "new.name", " Spaces 1 ", ""
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// The editable fields must belong to the form that creates the accounts:
// they are outside of it in the page.
func TestSimulationFieldsAreSubmitted(t *testing.T) {
	page, err := os.ReadFile("../../web/templates/users_simulate.html")
	if err != nil {
		t.Fatal(err)
	}
	fields := regexp.MustCompile(`<input[^>]*name="lignes\[[^>]*`).FindAllString(string(page), -1)
	if len(fields) != 5 {
		t.Fatalf("%d editable fields, want 5", len(fields))
	}
	for _, f := range fields {
		if !regexp.MustCompile(`form="execute-form"`).MatchString(f) {
			t.Errorf("not submitted: %s", f)
		}
	}
}

// A class without an "ou" column, edited fields, the forced password change
// and the log of a failed creation, against the test AD.
func TestImportByClassOnRealAD(t *testing.T) {
	b := newADBrowser(t)
	admin, err := dialAD(t, testAdminUPN, "TestPass123")
	if err != nil {
		t.Fatalf("admin bind: %v", err)
	}
	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000)
	class, sam, password := "T"+suffix, "edited"+suffix, "Edited-Pass-"+suffix
	ou, group := "OU="+class+",OU=Eleves,"+testBaseDN, "CN="+class+",OU=Groupes,"+testBaseDN
	userDN := ""
	t.Cleanup(func() {
		for _, dn := range []string{userDN, group, ou} {
			if dn != "" {
				_ = admin.Del(ldap.NewDelRequest(dn, nil))
			}
		}
	})
	add := ldap.NewAddRequest(ou, nil)
	add.Attribute("objectClass", []string{"organizationalUnit"})
	if err := admin.Add(add); err != nil {
		t.Fatalf("class OU: %v", err)
	}

	b.upload("/app/users/import", "first_name;last_name;class\nAnna;Ok"+suffix+";"+class+"\nBen;Ko"+suffix+";Missing"+suffix+"\n", nil)
	sim := b.session().DerniereSimulation
	if len(sim) != 2 || sim[0].OUCible != ou || sim[0].Groupe != group {
		t.Fatalf("simulation: %+v", sim)
	}
	b.post("/app/users/execute", url.Values{
		"forcer_mdp": {"1"}, champSelection: {"1"}, champLignes: {"0", "1"},
		"lignes[0].identifiant": {sam}, "lignes[0].mdp": {password}, "lignes[1].groupe": {""},
	})

	res, err := admin.Search(ldap.NewSearchRequest(testBaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 0, 0, false,
		"(sAMAccountName="+sam+")", []string{"pwdLastSet", "memberOf"}, nil))
	if err != nil || len(res.Entries) != 1 {
		t.Fatalf("the edited username was not used: %v", err)
	}
	user := res.Entries[0]
	userDN = user.DN
	if v := user.GetAttributeValue("pwdLastSet"); v != "0" {
		t.Errorf("password change not forced: pwdLastSet = %s", v)
	}
	if v := user.GetAttributeValue("memberOf"); !strings.EqualFold(v, group) {
		t.Errorf("group = %q, want %q", v, group)
	}
	// Clear the forced change, which refuses every bind, to check the password.
	mod := ldap.NewModifyRequest(userDN, nil)
	mod.Replace("pwdLastSet", []string{"-1"})
	if err := admin.Modify(mod); err != nil {
		t.Fatal(err)
	}
	if _, err := dialAD(t, sam+"@EDUSYNC.LOCAL", password); err != nil {
		t.Errorf("the edited password does not work: %v", err)
	}

	results := map[string]int{}
	entries, err := b.s.journal.List(audit.Filter{ActionType: "creation_utilisateur"})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		results[e.Resultat]++
	}
	if results["succes"] != 1 || results["echec"] != 1 {
		t.Errorf("log: %v, want one success and one failure", results)
	}
}
