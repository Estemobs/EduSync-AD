package ui

import (
	"fmt"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-ldap/ldap/v3"
)

// TestADCacheFollowsTheDirectoryOnRealAD checks that a quick sync also sees
// moved and deleted objects, which the directory does not report as changed.
func TestADCacheFollowsTheDirectoryOnRealAD(t *testing.T) {
	b := newADBrowser(t)
	admin, err := dialAD(t, testAdminUPN, "TestPass123")
	if err != nil {
		t.Fatalf("admin bind: %v", err)
	}
	root := fmt.Sprintf("cache%d", time.Now().UnixNano()%1_000_000)
	addOU := func(dn string) {
		t.Helper()
		add := ldap.NewAddRequest(dn, nil)
		add.Attribute("objectClass", []string{"organizationalUnit"})
		if err := admin.Add(add); err != nil {
			t.Fatalf("create %s: %v", dn, err)
		}
		t.Cleanup(func() { _ = admin.Del(ldap.NewDelRequest(dn, nil)) })
	}
	addUser := func(cn, sam, ou string) string {
		t.Helper()
		dn := "CN=" + cn + "," + ou
		add := ldap.NewAddRequest(dn, nil)
		add.Attribute("objectClass", []string{"user"})
		add.Attribute("sAMAccountName", []string{sam})
		if err := admin.Add(add); err != nil {
			t.Fatalf("create %s: %v", dn, err)
		}
		t.Cleanup(func() { _ = admin.Del(ldap.NewDelRequest(dn, nil)) })
		return dn
	}
	rootDN := "OU=" + root + "," + testBaseDN
	oldOU, newOU := `OU=Lycée\, A,`+rootDN, "OU=new,"+rootDN
	addOU(rootDN)
	addOU(oldOU)
	addOU(newOU)
	moved := addUser(root+"m", root+"m", rootDN)
	deleted := addUser(root+"d", root+"d", rootDN)
	addUser(root+"k", root+"k", oldOU)

	search := func(q string) string { return b.post("/app/ad-cache/search", url.Values{"query": {q}}) }
	b.post("/app/ad-cache/sync", url.Values{"complet": {"1"}})
	if page := search(root); strings.Count(page, "<tr class=\"border-t") != 3 {
		t.Fatalf("full sync: want 3 accounts: %s", page)
	}
	if page := b.post("/app/ad-cache/ous", url.Values{"parent": {rootDN}}); strings.Count(page, "<li") != 2 {
		t.Errorf("want the 2 child OUs: %s", page)
	}

	if err := admin.ModifyDN(ldap.NewModifyDNRequest(moved, "CN="+root+"m", true, newOU)); err != nil {
		t.Fatalf("move: %v", err)
	}
	t.Cleanup(func() { _ = admin.Del(ldap.NewDelRequest("CN="+root+"m,"+newOU, nil)) })
	if err := admin.Del(ldap.NewDelRequest(deleted, nil)); err != nil {
		t.Fatalf("delete: %v", err)
	}
	b.post("/app/ad-cache/sync", url.Values{})
	if page := search(root + "m"); strings.Count(page, "<tr class=\"border-t") != 1 || !strings.Contains(page, "OU=new") {
		t.Errorf("moved account: want it once, in its new OU: %s", page)
	}
	if page := search(root + "d"); strings.Contains(page, root+"d") {
		t.Errorf("deleted account still in the cache: %s", page)
	}
}

// TestDirectoryReadersOnRealAD opens the modules that only read the directory.
func TestDirectoryReadersOnRealAD(t *testing.T) {
	b := newADBrowser(t)
	for name, form := range map[string]url.Values{
		"ou":     {"mode": {"ou"}, "ou_dn": {"CN=Users," + testBaseDN}},
		"filter": {"mode": {"filtre"}, "base_dn": {testBaseDN}, "filtre": {"(sAMAccountName=Administrator)"}},
	} {
		if page := b.post("/app/advanced-io/import", form); !strings.Contains(page, "CN=Administrator") {
			t.Errorf("advanced import by %s: %.500s", name, page)
		}
	}
	for _, path := range []string{"/app/assistant/anomalies", "/app/assistant/cleanup", "/app/compliance/rgpd"} {
		req := httptest.NewRequest("POST", path, nil)
		page := b.send(req)
		t.Logf("%s: %.700s", path, page)
		if strings.Contains(page, "text-rose-700") {
			t.Errorf("%s: %.500s", path, page)
		}
	}
}
