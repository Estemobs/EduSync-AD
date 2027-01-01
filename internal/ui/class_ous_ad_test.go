package ui

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-ldap/ldap/v3"
)

// TestImportCreatesClassOUOnRealAD imports an account whose class has no OU
// yet, without then with the creation of the OU, and follows its password in
// the vault.
func TestImportCreatesClassOUOnRealAD(t *testing.T) {
	b := newADBrowser(t)
	admin, err := dialAD(t, testAdminUPN, "TestPass123")
	if err != nil {
		t.Fatalf("admin bind: %v", err)
	}
	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000)
	class := "Class" + suffix
	classDN := "OU=" + class + ",OU=Eleves," + testBaseDN
	exists := func(dn string) bool {
		_, err := admin.Search(ldap.NewSearchRequest(dn, ldap.ScopeBaseObject, ldap.NeverDerefAliases, 0, 0, false, "(objectClass=*)", []string{"cn"}, nil))
		return err == nil
	}
	stored := func(sam string) string {
		v, err := b.s.ouvrirCoffreUI()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = v.Close() }()
		password, _ := v.Get(sam)
		return password
	}
	run := func(extra url.Values) (sam, password, page string) {
		b.upload("/app/users/import", "prenom;nom;ou;classe\nLea;Ou"+suffix+";;"+class+"\n", nil)
		sim := b.session().DerniereSimulation
		if len(sim) != 1 || sim[0].Erreur != "" || !sim[0].ClassOUMissing || sim[0].OUCible != classDN {
			t.Fatalf("simulation: %+v", sim)
		}
		form := url.Values{champSelection: {"1"}, champLignes: {"0"}}
		for k, v := range extra {
			form[k] = v
		}
		return sim[0].Identifiant, sim[0].MotDePasse, b.post("/app/users/execute", form)
	}

	sam, _, _ := run(nil)
	if exists(classDN) || stored(sam) != "" {
		t.Fatal("the OU must only be created when the option is ticked, and a failed account has no stored password")
	}

	sam, password, page := run(url.Values{"create_ous": {"1"}})
	dn := ""
	res, err := admin.Search(ldap.NewSearchRequest(classDN, ldap.ScopeSingleLevel, ldap.NeverDerefAliases, 0, 0, false, "(sAMAccountName="+ldap.EscapeFilter(sam)+")", []string{"cn"}, nil))
	if err == nil && len(res.Entries) == 1 {
		dn = res.Entries[0].DN
	}
	t.Cleanup(func() {
		children, _ := admin.Search(ldap.NewSearchRequest(classDN, ldap.ScopeSingleLevel, ldap.NeverDerefAliases, 0, 0, false, "(objectClass=*)", []string{"cn"}, nil))
		if children != nil {
			for _, e := range children.Entries {
				_ = admin.Del(ldap.NewDelRequest(e.DN, nil))
			}
		}
		_ = admin.Del(ldap.NewDelRequest("CN="+class+",OU=Groupes,"+testBaseDN, nil))
		_ = admin.Del(ldap.NewDelRequest(classDN, nil))
	})
	if dn == "" {
		t.Fatalf("account not created in the new OU (%v): %.900s", err, page)
	}
	if !strings.Contains(page, "OU created") {
		t.Errorf("the result does not say that the OU was created: %.900s", page)
	}
	if got := stored(sam); got != password {
		t.Errorf("vault after the creation = %q, want the password of the account", got)
	}

	b.upload("/app/password/simulate", "identifiant\n"+sam+"\n", map[string]string{"mode": "csv"})
	out := b.post("/app/password/execute", url.Values{champSelection: {"1"}, champLignes: {"0"}})
	if got, want := stored(sam), passwordFor(t, out, sam); got != want || got == password {
		t.Error("the vault does not hold the new password after a reset")
	}
}
