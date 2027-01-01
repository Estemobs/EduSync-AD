package ui

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/estemobs/EduSync-AD/internal/api"
	"github.com/estemobs/EduSync-AD/internal/portal"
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
		// The server guarantees no order: a parent DN is always shorter.
		slices.SortFunc(dns, func(a, b string) int { return len(a) - len(b) })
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
		"valeurs": {"classe=" + class}, "artifacts": {files}, "home_global": {"1"}, "scope": {"1"},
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

	// Accounts created in the OU, whatever the way, get the profile and the
	// home folder of the template.
	ou := find()[0]
	pool, err := b.s.getPool(b.session())
	if err != nil {
		t.Fatal(err)
	}
	const password = "Test-Pass-123!"
	suffix := class[len("Lycée, 6e"):]
	service := api.NewAnnuaireAD(pool)
	service.ConfigDir = b.s.dossierConfig()
	if _, err := service.CreerUtilisateur(t.Context(), api.CreationUtilisateur{
		SAM: "tpla" + suffix, CN: "API " + class, OU: ou, MotDePasse: password, Prenom: "A", Nom: "B",
	}); err != nil {
		t.Fatal(err)
	}
	front := &portal.PoolAnnuaire{Pool: pool, ConfigDir: b.s.dossierConfig()}
	if err := front.CreerCompte(portal.CompteCreation{
		Identifiant: "tplp" + suffix, UPN: "tplp" + suffix + "@EDUSYNC.LOCAL", Nom: "Portal " + class, Prenom: "A", Famille: "B", OU: ou,
	}, password); err != nil {
		t.Fatal(err)
	}
	b.upload("/app/users/import", "prenom;nom;ou;classe\nUi;"+class+";\""+ou+"\";\n", nil)
	if sim := b.session().DerniereSimulation; len(sim) != 1 || sim[0].Erreur != "" {
		t.Fatalf("import simulation: %+v", sim)
	}
	page := b.post("/app/users/execute", url.Values{"forcer_mdp": {"0"}, "skip_ad": {"0"}, champSelection: {"1"}, champLignes: {"0"}})
	if !strings.Contains(page, "home folder") {
		t.Errorf("the settings applied are not shown: %.1500s", page)
	}
	res, err := admin.Search(ldap.NewSearchRequest(ou, ldap.ScopeSingleLevel, ldap.NeverDerefAliases, 0, 0, false,
		"(objectClass=user)", []string{"sAMAccountName", "profilePath", "homeDirectory", "homeDrive"}, nil))
	if err != nil || len(res.Entries) != 3 {
		t.Fatalf("accounts of the OU: %d, %v", len(res.Entries), err)
	}
	for _, e := range res.Entries {
		sam := e.GetAttributeValue("sAMAccountName")
		if p, h, d := e.GetAttributeValue("profilePath"), e.GetAttributeValue("homeDirectory"), e.GetAttributeValue("homeDrive"); p != `\\srv\profils\`+sam || h != `\\srv\homes\`+sam || d != "H:" {
			t.Errorf("%s: profile %q, home %q on %q", sam, p, h, d)
		}
	}
}

// TestAssurerGroupeOnRealAD checks that a missing class group is created on
// first use, and that an existing one is left alone.
func TestAssurerGroupeOnRealAD(t *testing.T) {
	b := newADBrowser(t)
	pool, err := b.s.getPool(b.session())
	if err != nil {
		t.Fatal(err)
	}
	dn := fmt.Sprintf("CN=ClassGroup%d,OU=Eleves,%s", time.Now().UnixNano()%1_000_000, testBaseDN)
	admin, err := dialAD(t, testAdminUPN, "TestPass123")
	if err != nil {
		t.Fatalf("admin bind: %v", err)
	}
	t.Cleanup(func() { _ = admin.Del(ldap.NewDelRequest(dn, nil)) })

	for _, run := range []string{"missing group", "existing group"} {
		if err := assurerGroupe(t.Context(), pool, dn, map[string]bool{}); err != nil {
			t.Fatalf("%s: %v", run, err)
		}
		if _, err := pool.GroupGet(t.Context(), dn); err != nil {
			t.Fatalf("%s: reading it back: %v", run, err)
		}
	}
}
