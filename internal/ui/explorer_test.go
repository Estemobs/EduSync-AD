package ui

import (
	"bytes"
	"fmt"
	"io/fs"
	"mime/multipart"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/go-ldap/ldap/v3"

	"github.com/estemobs/EduSync-AD/web"
)

// search sends the form the way the page does: a FormData, so multipart.
func (b *adBrowser) search(query string, types ...string) string {
	b.t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	_ = form.WriteField("q", query)
	for _, t := range types {
		_ = form.WriteField("object_types", t)
	}
	_ = form.Close()
	req := httptest.NewRequest("POST", "/app/explorer/search", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	return b.send(req)
}

// A page calling a route that was never declared only shows a 404 at run time.
func TestPagesOnlyUseDeclaredRoutes(t *testing.T) {
	s, _ := nouveauServeur(t)
	url := regexp.MustCompile(`/app/[a-zA-Z0-9_/-]+`)
	checked := 0
	err := fs.WalkDir(web.FS, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || (!strings.HasSuffix(path, ".html") && !strings.HasSuffix(path, "app.js")) {
			return err
		}
		content, err := fs.ReadFile(web.FS, path)
		if err != nil {
			return err
		}
		for _, target := range url.FindAllString(string(content), -1) {
			checked++
			_, get := s.mux.Handler(httptest.NewRequest("GET", target, nil))
			_, post := s.mux.Handler(httptest.NewRequest("POST", target, nil))
			if get == "" && post == "" {
				t.Errorf("%s uses %s, which is not declared", path, target)
			}
		}
		return nil
	})
	if err != nil || checked < 50 {
		t.Fatalf("%d addresses checked, err %v", checked, err)
	}
}

func TestExplorerSearchOnRealAD(t *testing.T) {
	b := newADBrowser(t)
	admin, err := dialAD(t, testAdminUPN, "TestPass123")
	if err != nil {
		t.Fatalf("admin bind: %v", err)
	}
	name := fmt.Sprintf("Explorer%d", time.Now().UnixNano()%1_000_000)
	ou := "OU=" + name + "," + testBaseDN
	group := "CN=" + name + "-group," + ou
	t.Cleanup(func() {
		_ = admin.Del(ldap.NewDelRequest(group, nil))
		_ = admin.Del(ldap.NewDelRequest(ou, nil))
	})
	if out := b.search(name); strings.Contains(out, "<tr class") {
		t.Fatalf("results for a name that does not exist: %.600s", out)
	}
	if out := b.post("/app/explorer/tree", url.Values{}); strings.Contains(out, name) {
		t.Fatal("OU already in the tree")
	}
	add := ldap.NewAddRequest(ou, nil)
	add.Attribute("objectClass", []string{"organizationalUnit"})
	if err := admin.Add(add); err != nil {
		t.Fatal(err)
	}
	add = ldap.NewAddRequest(group, nil)
	add.Attribute("objectClass", []string{"group"})
	add.Attribute("sAMAccountName", []string{name + "-group"})
	if err := admin.Add(add); err != nil {
		t.Fatal(err)
	}

	// "Refresh" shows what was created elsewhere, in the tree and the search.
	if out := b.post("/app/explorer/tree", url.Values{"refresh": {"1"}, "include_groups": {"1"}}); !strings.Contains(out, name) {
		t.Error("refreshed tree without the new OU")
	}
	ouCell, groupCell := ">"+name+"</td>", ">"+name+"-group</td>"
	if out := b.search(name); !strings.Contains(out, ouCell) || !strings.Contains(out, groupCell) {
		t.Errorf("OU or group missing, or without a name: %.1500s", out)
	}
	for _, dn := range []string{ou, group} {
		if out := b.post("/app/explorer/details", url.Values{"dn": {dn}}); !strings.Contains(out, name) {
			t.Errorf("details of %s: %.600s", dn, out)
		}
	}
	if out := b.search(name, "group"); strings.Contains(out, ouCell) || !strings.Contains(out, groupCell) {
		t.Errorf("type filter ignored: %.1500s", out)
	}
}

// A click on an OU of the tree shows what is directly in it, and only that.
func TestExplorerOUContentOnRealAD(t *testing.T) {
	b := newADBrowser(t)
	admin, err := dialAD(t, testAdminUPN, "TestPass123")
	if err != nil {
		t.Fatalf("admin bind: %v", err)
	}
	name := fmt.Sprintf("Content%d", time.Now().UnixNano()%1_000_000)
	ou := "OU=" + name + "," + testBaseDN
	sub := "OU=" + name + "-sub," + ou
	user := "CN=" + name + "-user," + ou // disabled: it has no password
	deep := "CN=" + name + "-deep," + sub
	for _, o := range []struct{ dn, class, sam string }{
		{ou, "organizationalUnit", ""}, {sub, "organizationalUnit", ""},
		{user, "user", name + "-user"}, {deep, "group", name + "-deep"},
	} {
		add := ldap.NewAddRequest(o.dn, nil)
		add.Attribute("objectClass", []string{o.class})
		if o.sam != "" {
			add.Attribute("sAMAccountName", []string{o.sam})
		}
		if o.class == "user" {
			add.Attribute("userAccountControl", []string{"514"})
		}
		if err := admin.Add(add); err != nil {
			t.Fatalf("%s: %v", o.dn, err)
		}
		t.Cleanup(func() { _ = admin.Del(ldap.NewDelRequest(o.dn, nil)) })
	}

	out := b.post("/app/explorer/search", url.Values{"base_dn": {ou}, "direct": {"1"}, "include_disabled": {"1"}})
	for _, want := range []string{name + "</h2>", ">" + name + "-sub</td>", ">" + name + "-user</td>"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q missing: %.1500s", want, out)
		}
	}
	if strings.Contains(out, name+"-deep") {
		t.Error("the content of a sub-OU is shown too")
	}
	out = b.post("/app/explorer/search", url.Values{"base_dn": {ou}, "include_disabled": {"1"}})
	if !strings.Contains(out, name+"-deep") {
		t.Error("a search in the OU must still cover its sub-OUs, not the cached content")
	}
}
