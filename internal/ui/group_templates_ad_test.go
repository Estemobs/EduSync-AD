package ui

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-ldap/ldap/v3"
)

// TestGroupTemplateOnRealAD applies the built-in class template: the preview
// writes nothing, the first run creates the OU and its group, and a second run
// finds them instead of failing.
func TestGroupTemplateOnRealAD(t *testing.T) {
	b := newADBrowser(t)
	admin, err := dialAD(t, testAdminUPN, "TestPass123")
	if err != nil {
		t.Fatalf("admin bind: %v", err)
	}
	class := fmt.Sprintf("Lycée, 6e%d", time.Now().UnixNano()%1_000_000)
	find := func() []string {
		t.Helper()
		res, err := admin.Search(ldap.NewSearchRequest(testBaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 0, 0, false,
			"(name=*"+ldap.EscapeFilter(class)+")", []string{"name"}, nil))
		if err != nil {
			t.Fatal(err)
		}
		var dns []string
		for _, e := range res.Entries {
			dns = append(dns, e.DN)
		}
		return dns
	}
	t.Cleanup(func() {
		dns := find()
		for i := len(dns) - 1; i >= 0; i-- {
			_ = admin.Del(ldap.NewDelRequest(dns[i], nil))
		}
	})
	files := filepath.Join(t.TempDir(), "files")
	form := url.Values{
		"modele": {"classe_eleve"}, "parent_dn": {"OU=Eleves," + testBaseDN},
		"valeurs": {"classe=" + class}, "artifacts": {files}, "home_global": {"1"},
	}

	b.post("/app/group-templates/apercu", form)
	if dns := find(); len(dns) != 0 {
		t.Errorf("the preview created %q", dns)
	}
	if _, err := os.Stat(files); err == nil {
		t.Error("the preview wrote files")
	}

	form.Del("home_global")
	for run := 1; run <= 2; run++ {
		page := b.post("/app/group-templates/instancier", form)
		if dns := find(); len(dns) != 2 {
			t.Fatalf("run %d: want the OU and its group, got %q: %.1500s", run, dns, page)
		}
	}
	if _, err := os.Stat(filepath.Join(files, "espaces_classes.ps1")); err != nil {
		t.Errorf("shared folder script: %v", err)
	}
}
