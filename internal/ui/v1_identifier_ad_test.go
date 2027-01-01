package ui

import (
	"fmt"
	"net/url"
	"testing"
	"time"

	"github.com/go-ldap/ldap/v3"
)

// An account created by version 1.x, which dropped the letter œ, must not be
// created a second time under its new spelling.
func TestImportFindsV1IdentifierOnRealAD(t *testing.T) {
	b := newADBrowser(t)
	admin, err := dialAD(t, testAdminUPN, "TestPass123")
	if err != nil {
		t.Fatalf("admin bind: %v", err)
	}
	n := time.Now().UnixNano() % 1_000_000
	importRow := func(surname string) string {
		b.upload("/app/users/import", "prenom;nom;ou;classe\nLea;"+surname+";OU=Eleves,"+testBaseDN+";\n", nil)
		sim := b.session().DerniereSimulation
		if len(sim) != 1 {
			t.Fatalf("simulation: %+v", sim)
		}
		if sim[0].DoublonAD {
			return "duplicate"
		}
		return sim[0].Identifiant
	}
	if got := importRow(fmt.Sprintf("Œuvr%d", n)); got == "duplicate" {
		t.Fatal("no account exists yet")
	}
	sam := importRow(fmt.Sprintf("Uvr%d", n))
	b.post("/app/users/execute", url.Values{"forcer_mdp": {"0"}, champSelection: {"1"}, champLignes: {"0"}})
	t.Cleanup(func() {
		res, err := admin.Search(ldap.NewSearchRequest(testBaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 0, 0, false,
			"(sAMAccountName="+ldap.EscapeFilter(sam)+")", []string{"dn"}, nil))
		if err == nil && len(res.Entries) == 1 {
			_ = admin.Del(ldap.NewDelRequest(res.Entries[0].DN, nil))
		}
	})
	if got := importRow(fmt.Sprintf("Œuvr%d", n)); got != "duplicate" {
		t.Errorf("the 1.x account %s is not seen: %s", sam, got)
	}
}
