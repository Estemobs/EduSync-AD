package ui

import (
	"bytes"
	"crypto/tls"
	"database/sql"
	"fmt"
	"html"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/go-ldap/ldap/v3"

	"github.com/estemobs/EduSync-AD/internal/audit"
	"github.com/estemobs/EduSync-AD/internal/config"
)

const (
	testBaseDN   = "DC=EDUSYNC,DC=LOCAL"
	testAdminUPN = "Administrator@EDUSYNC.LOCAL"
)

// adBrowser drives the UI like a logged-in browser against the test AD.
type adBrowser struct {
	t      *testing.T
	s      *Server
	cookie *http.Cookie
}

func newADBrowser(t *testing.T) *adBrowser {
	t.Helper()
	if os.Getenv("AD_TEST") == "" {
		t.Skip("AD_TEST not set: start the test AD with `task ad:start` (docs/AD_TEST_ENV.md)")
	}
	s := newTestServer(t)
	w := demander(t, s, "POST", "/login", url.Values{
		"domaine": {"EDUSYNC.LOCAL"}, "controleur": {"127.0.0.1"},
		"utilisateur": {"Administrator"}, "motdepasse": {"TestPass123"}, "verify_cert": {"0"},
	}, nil)
	for _, c := range w.Result().Cookies() {
		if c.Name == cookieSession {
			return &adBrowser{t, s, c}
		}
	}
	t.Fatalf("login: code %d, no session: %.300s", w.Code, w.Body.String())
	return nil
}

func (b *adBrowser) send(req *http.Request) string {
	b.t.Helper()
	req.AddCookie(b.cookie)
	rec := httptest.NewRecorder()
	b.s.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		b.t.Fatalf("%s: code %d: %.400s", req.URL.Path, rec.Code, rec.Body.String())
	}
	return rec.Body.String()
}

func (b *adBrowser) post(path string, form url.Values) string {
	b.t.Helper()
	req := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return b.send(req)
}

func (b *adBrowser) upload(path, csvData string, fields map[string]string) string {
	b.t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range fields {
		_ = mw.WriteField(k, v)
	}
	fw, _ := mw.CreateFormFile("csv_file", "data.csv")
	_, _ = fw.Write([]byte(csvData))
	_ = mw.Close()
	req := httptest.NewRequest("POST", path, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return b.send(req)
}

func (b *adBrowser) session() *session {
	b.s.mu.Lock()
	defer b.s.mu.Unlock()
	return b.s.sessions[b.cookie.Value]
}

// dialAD opens a connection that does not go through the application, so the
// checks do not rely on the code under test.
func dialAD(t *testing.T, user, password string) (*ldap.Conn, error) {
	t.Helper()
	conn, err := ldap.DialURL("ldaps://127.0.0.1:636", ldap.DialWithTLSConfig(&tls.Config{InsecureSkipVerify: true})) // local test container
	if err != nil {
		t.Fatalf("dial test AD: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn, conn.Bind(user, password)
}

// passwordFor reads the new password of sam from the result page.
func passwordFor(t *testing.T, page, sam string) string {
	t.Helper()
	re := regexp.MustCompile(`font-mono">` + regexp.QuoteMeta(sam) + `</td>\s*<td class="px-4 py-2 font-mono">([^<]*)</td>`)
	m := re.FindStringSubmatch(page)
	if m == nil || m[1] == "" {
		t.Fatalf("no new password shown for %s: %.600s", sam, page)
	}
	return html.UnescapeString(m[1])
}

// TestAccountLifecycleOnRealAD follows one account through the core modules:
// arrival, explorer, export, password reset, migration, departure, return.
func TestAccountLifecycleOnRealAD(t *testing.T) {
	b := newADBrowser(t)
	admin, err := dialAD(t, testAdminUPN, "TestPass123")
	if err != nil {
		t.Fatalf("admin bind: %v", err)
	}
	find := func(sam string) *ldap.Entry {
		t.Helper()
		res, err := admin.Search(ldap.NewSearchRequest(testBaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 0, 0, false,
			"(sAMAccountName="+ldap.EscapeFilter(sam)+")", []string{"userAccountControl", "pwdLastSet", "memberOf"}, nil))
		if err != nil || len(res.Entries) != 1 {
			t.Fatalf("find %s: %d entries, err %v", sam, len(res.Entries), err)
		}
		return res.Entries[0]
	}
	canLogIn := func(sam, password string) bool {
		t.Helper()
		_, err := dialAD(t, sam+"@EDUSYNC.LOCAL", password)
		return err == nil
	}

	// M1 arrival
	surname := fmt.Sprintf("Lifecycle%d", time.Now().UnixNano()%1_000_000)
	b.upload("/app/users/import", "prenom;nom;ou;classe\nÉlodie;"+surname+";OU=Eleves,"+testBaseDN+";\n", nil)
	sim := b.session().DerniereSimulation
	if len(sim) != 1 || sim[0].Erreur != "" {
		t.Fatalf("import simulation: %+v", sim)
	}
	sam := sim[0].Identifiant
	b.post("/app/users/execute", url.Values{"forcer_mdp": {"0"}, champSelection: {"1"}, champLignes: {"0"}})
	created := b.post("/app/export/handout", url.Values{"source": {handoutUsers}, "format": {"csv"}})
	if !strings.Contains(created, ";"+sam+";Eleves;") {
		t.Errorf("handout of the created account: %q", created)
	}
	dn := find(sam).DN
	t.Cleanup(func() {
		res, err := admin.Search(ldap.NewSearchRequest(testBaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 0, 0, false,
			"(sAMAccountName="+ldap.EscapeFilter(sam)+")", []string{"cn"}, nil))
		if err == nil && len(res.Entries) == 1 {
			_ = admin.Del(ldap.NewDelRequest(res.Entries[0].DN, nil))
		}
	})
	if !strings.HasSuffix(strings.ToLower(dn), strings.ToLower(",OU=Eleves,"+testBaseDN)) {
		t.Errorf("created in the wrong OU: %s", dn)
	}

	// M5 explorer, M6 export
	if out := b.post("/app/explorer/search", url.Values{"q": {surname}, "object_types": {"user"}}); !strings.Contains(out, surname) {
		t.Errorf("explorer does not find %s: %.300s", surname, out)
	}
	if out := b.post("/app/explorer/tree", url.Values{}); !strings.Contains(out, "Eleves") {
		t.Errorf("tree does not show OU Eleves: %.300s", out)
	}
	if out := b.post("/app/export/csv", url.Values{"ou": {"OU=Eleves," + testBaseDN}, "en_tete": {"1"}}); !strings.Contains(out, sam) {
		t.Errorf("export does not contain %s", sam)
	}

	// M4 password reset: the simulation must not write
	before := find(sam).GetAttributeValue("pwdLastSet")
	b.upload("/app/password/simulate", "identifiant\n"+sam+"\n", map[string]string{"mode": "csv"})
	if after := find(sam).GetAttributeValue("pwdLastSet"); after != before {
		t.Error("password simulation changed the password")
	}
	if pw := b.session().DerniereSimPassword; len(pw) != 1 || pw[0].Error != "" {
		t.Fatalf("password simulation: %+v", pw)
	}
	out := b.post("/app/password/execute", url.Values{champSelection: {"1"}, champLignes: {"0"}})
	if find(sam).GetAttributeValue("pwdLastSet") == before {
		t.Fatalf("password not reset: %.600s", out)
	}
	password := passwordFor(t, out, sam)
	if !canLogIn(sam, password) {
		t.Errorf("the password shown to the operator does not work")
	}
	if out := b.post("/app/export/handout", url.Values{"source": {handoutPassword}, "format": {"csv"}}); !strings.Contains(out, sam) || !strings.Contains(out, password[:4]) {
		t.Errorf("handout of the reset account: %q", out)
	}

	// M2 migration: plan and simulation must not move the account
	b.upload("/app/migration/plan", "identifiant;ou_source;ou_cible\n"+sam+";OU=Eleves,"+testBaseDN+";OU=Archive,"+testBaseDN+"\n", nil)
	b.post("/app/migration/simulate", url.Values{champSelection: {"1"}, champLignes: {"0"}})
	if got := find(sam).DN; got != dn {
		t.Fatalf("migration simulation moved the account to %s", got)
	}
	out = b.post("/app/migration/execute", url.Values{champSelection: {"1"}, champLignes: {"0"}})
	dn = find(sam).DN
	if !strings.Contains(strings.ToLower(dn), ",ou=archive,") {
		t.Fatalf("account not migrated: %s: %.600s", dn, out)
	}

	// M3 departure and return
	const disabled = "514"
	leave := url.Values{"user_dn": {dn}, "mode": {"immediat"}, "motif": {"test"}}
	b.post("/app/departs/simulate", leave)
	if uac := find(sam).GetAttributeValue("userAccountControl"); uac == disabled {
		t.Fatal("departure simulation disabled the account")
	}
	b.post("/app/departs/execute", leave)
	if uac := find(sam).GetAttributeValue("userAccountControl"); uac != disabled {
		t.Errorf("departure: userAccountControl = %s, want %s", uac, disabled)
	}
	if canLogIn(sam, password) {
		t.Error("a departed account can still log in")
	}
	b.post("/app/departs/execute", url.Values{"user_dn": {dn}, "mode": {"restaurer"}})
	if !canLogIn(sam, password) {
		t.Error("a restored account cannot log in")
	}

	// M3 archive and planned deletion
	group := "CN=Lifecycle" + sam + ",OU=Archive," + testBaseDN
	add := ldap.NewAddRequest(group, nil)
	add.Attribute("objectClass", []string{"top", "group"})
	add.Attribute("sAMAccountName", []string{"g-" + sam})
	add.Attribute("member", []string{dn})
	if err := admin.Add(add); err != nil {
		t.Fatalf("group: %v", err)
	}
	t.Cleanup(func() { _ = admin.Del(ldap.NewDelRequest(group, nil)) })
	// Already disabled, but still in a group: the departure must finish the job.
	member := func(op func(*ldap.ModifyRequest)) {
		t.Helper()
		mod := ldap.NewModifyRequest(group, nil)
		op(mod)
		if err := admin.Modify(mod); err != nil {
			t.Fatal(err)
		}
	}
	disable := ldap.NewModifyRequest(dn, nil)
	disable.Replace("userAccountControl", []string{disabled})
	if err := admin.Modify(disable); err != nil {
		t.Fatal(err)
	}
	b.post("/app/departs/execute", leave)
	if groups := find(sam).GetAttributeValues("memberOf"); len(groups) != 0 {
		t.Errorf("disabled account still in %v", groups)
	}
	b.post("/app/departs/execute", url.Values{"user_dn": {dn}, "mode": {"restaurer"}})
	member(func(m *ldap.ModifyRequest) { m.Add("member", []string{dn}) })

	archive := url.Values{"user_dn": {dn}, "mode": {"differe"}, "delai_jours": {"30"}}
	if w := demander(t, b.s, "POST", "/app/departs/execute", archive, map[string]string{"Cookie": b.cookie.String()}); strings.Contains(w.Body.String(), "succes") || !canLogIn(sam, password) {
		t.Fatal("archiving without an archive OU must be refused before any change")
	}
	cfg, err := config.Load(b.s.opts.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg.OUArchive = "OU=Lifecycle" + sam + "," + testBaseDN
	ou := ldap.NewAddRequest(cfg.OUArchive, nil)
	ou.Attribute("objectClass", []string{"top", "organizationalUnit"})
	if err := admin.Add(ou); err != nil {
		t.Fatalf("archive OU: %v", err)
	}
	// Runs before the cleanup of the account: empty the OU first.
	t.Cleanup(func() {
		if res, err := admin.Search(ldap.NewSearchRequest(cfg.OUArchive, ldap.ScopeSingleLevel, ldap.NeverDerefAliases, 0, 0, false, "(objectClass=user)", []string{"cn"}, nil)); err == nil {
			for _, e := range res.Entries {
				_ = admin.Del(ldap.NewDelRequest(e.DN, nil))
			}
		}
		_ = admin.Del(ldap.NewDelRequest(cfg.OUArchive, nil))
	})
	if err := config.Save(cfg, b.s.opts.ConfigPath); err != nil {
		t.Fatal(err)
	}
	b.post("/app/departs/simulate", archive)
	if !canLogIn(sam, password) || find(sam).DN != dn {
		t.Fatal("archiving simulation changed the account")
	}
	out = b.post("/app/departs/execute", archive)
	archived := find(sam)
	if !strings.Contains(archived.DN, ",OU=Lifecycle"+sam+",") || archived.GetAttributeValue("userAccountControl") != disabled {
		t.Fatalf("account not archived: %s: %.900s", archived.DN, out)
	}
	if n := len(archived.GetAttributeValues("memberOf")); n != 0 {
		t.Errorf("archived account still in %d group(s)", n)
	}
	pending := func() []audit.PendingDeletion {
		t.Helper()
		list, err := b.s.journal.ListPendingDeletions()
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	if p := pending(); len(p) != 1 || p[0].UserDN != archived.DN {
		t.Fatalf("planned deletions: %+v", p)
	}
	ids := func() url.Values { return url.Values{"ids": {fmt.Sprint(pending()[0].ID)}} }

	// Not due yet, then due but enabled again: both must be refused.
	b.post("/app/departs/pending/execute", ids())
	find(sam)
	makeDue := func() {
		t.Helper()
		db, err := sql.Open("sqlite", b.s.opts.AuditPath)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close() //nolint:errcheck
		if _, err := db.Exec(`UPDATE pending_deletions SET moved_at = '2020-01-01T00:00:00Z'`); err != nil {
			t.Fatal(err)
		}
	}
	makeDue()
	setUAC := func(value string) {
		t.Helper()
		mod := ldap.NewModifyRequest(archived.DN, nil)
		mod.Replace("userAccountControl", []string{value})
		if err := admin.Modify(mod); err != nil {
			t.Fatal(err)
		}
	}
	setUAC("512")
	b.post("/app/departs/pending/execute", ids())
	find(sam)
	setUAC(disabled)

	// Reactivating cancels the planned deletion.
	b.post("/app/departs/execute", url.Values{"user_dn": {archived.DN}, "mode": {"restaurer"}})
	if p := pending(); len(p) != 0 {
		t.Fatalf("reactivated account still planned for deletion: %+v", p)
	}

	b.post("/app/departs/execute", url.Values{"user_dn": {archived.DN}, "mode": {"differe"}, "delai_jours": {"30"}})
	makeDue()
	if out := b.post("/app/departs/pending/simulate", ids()); !strings.Contains(out, "/app/departs/pending/execute") {
		t.Errorf("due account not offered for deletion: %.900s", out)
	}
	find(sam)
	b.post("/app/departs/pending/execute", ids())
	res, err := admin.Search(ldap.NewSearchRequest(testBaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 0, 0, false,
		"(sAMAccountName="+ldap.EscapeFilter(sam)+")", []string{"cn"}, nil))
	if err != nil || len(res.Entries) != 0 {
		t.Errorf("account not deleted: %d entries, err %v", len(res.Entries), err)
	}
	if p := pending(); len(p) != 0 {
		t.Errorf("deleted account still listed: %+v", p)
	}

	// M7 action log
	log := b.post("/app/audit/filter", url.Values{"recherche": {sam}})
	for _, action := range []string{"creation", "reinitialisation_mdp", "migration", "depart", "suppression_compte", "annulation_suppression"} {
		if !strings.Contains(log, action) {
			t.Errorf("action log misses %q for %s", action, sam)
		}
	}
}
