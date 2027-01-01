package ui

import (
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-ldap/ldap/v3"

	"github.com/estemobs/EduSync-AD/internal/ad"
	"github.com/estemobs/EduSync-AD/internal/audit"
)

func TestEditChanges(t *testing.T) {
	u := &ad.User{DisplayName: "Léa Martin", Email: "lea@x.fr", Title: "Élève"}
	got := editChanges(u, url.Values{"displayName": {" Léa Martin "}, "mail": {""}, "department": {"Sciences"}, "sAMAccountName": {"root"}})
	if len(got) != 2 {
		t.Fatalf("want the cleared mail and the new department, got %+v", got)
	}
	if got[0].target != "mail" || got[0].After != "" || got[1].target != "department" || got[1].After != "Sciences" {
		t.Errorf("unexpected changes: %+v", got)
	}
}

// A text field sends the value without its line breaks and outer spaces.
func TestEditChangesIgnoresWhatTheFieldDrops(t *testing.T) {
	u := &ad.User{Description: " line 1\r\nline 2 "}
	if got := editChanges(u, url.Values{"description": {" line 1line 2 "}}); len(got) != 0 {
		t.Errorf("untouched description changed: %+v", got)
	}
}

func TestGroupChangesIgnoreUnlistedGroups(t *testing.T) {
	groups := []explorerGroup{{"CN=A,DC=x", "A", true}, {"CN=B,DC=x", "B", false}, {"CN=C,DC=x", "C", true}}
	got := groupChanges(groups, []string{"cn=a,dc=x", "CN=B,DC=x", "CN=Domain Admins,CN=Users,DC=x"})
	if len(got) != 2 || got[0].Label != "explorer.group_add" || got[0].target != "CN=B,DC=x" ||
		got[1].Label != "explorer.group_remove" || got[1].target != "CN=C,DC=x" {
		t.Errorf("unexpected changes: %+v", got)
	}
}

// When only some groups could be changed, the operator sees which ones.
func TestExplorerShowsTheResultOfEachGroup(t *testing.T) {
	s, _ := nouveauServeur(t)
	w := httptest.NewRecorder()
	s.rendreFragment(w, http.StatusOK, "explorer_action.html", PageData{Langue: "en", ExplorerAction: &explorerActionView{
		Kind: "groups", Step: "done", Failed: true, User: &ad.User{SAMAccountName: "lea"},
		Changes: []explorerChange{{Label: "explorer.group_add", After: "Chess"}, {Label: "explorer.group_add", After: "Staff", Failed: true}},
	}})
	body := w.Body.String()
	chess, staff := strings.Index(body, "Chess"), strings.Index(body, "Staff")
	if chess < 0 || staff < chess || !strings.Contains(body[chess:staff], "Success") || !strings.Contains(body[staff:], "Failure") {
		t.Errorf("result of each group missing: %s", body)
	}
}

func TestExplorerRefusedActions(t *testing.T) {
	sess := &session{Utilisateur: `EDUSYNC\prof`}
	for _, c := range []struct {
		name string
		user ad.User
		kind string
		want string
	}{
		{"own account", ad.User{SAMAccountName: "Prof", Enabled: true}, "delete", "explorer.err_self"},
		{"own account, edit", ad.User{SAMAccountName: "prof", Enabled: true}, "edit", ""},
		{"system account", ad.User{SAMAccountName: "krbtgt", Critical: true}, "password", "explorer.err_critical"},
		{"already enabled", ad.User{SAMAccountName: "lea", Enabled: true}, "enable", "explorer.err_no_change"},
		{"normal", ad.User{SAMAccountName: "lea", Enabled: true}, "delete", ""},
	} {
		if got := refusedKind(sess, &c.user, c.kind); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	lea := &ad.User{SAMAccountName: "LEA", UserPrincipalName: "lea.martin@x.fr"}
	for operator, want := range map[string]bool{"lea@x.local": true, "Lea.Martin@x.fr": true, "lea.martin": true, "leo": false, "lea.martin@other.fr": false} {
		if isOperator(operator, lea) != want {
			t.Errorf("isOperator(%q) is not %v", operator, want)
		}
	}
}

func TestExplorerActionsNeedASession(t *testing.T) {
	s := newTestServer(t)
	for _, step := range []string{"form", "simulate", "execute"} {
		w := demander(t, s, "POST", "/app/explorer/action/"+step, url.Values{"kind": {"delete"}, "dn": {"CN=x"}}, nil)
		if w.Code != http.StatusSeeOther {
			t.Errorf("%s without a session: code %d", step, w.Code)
		}
	}
}

// explorerFail posts a request that must be refused.
func (b *adBrowser) explorerFail(step string, form url.Values) string {
	b.t.Helper()
	w := demander(b.t, b.s, "POST", "/app/explorer/action/"+step, form, map[string]string{"Cookie": b.cookie.String()})
	if w.Code != http.StatusUnprocessableEntity {
		b.t.Errorf("%s %v: code %d, want a refusal", step, form, w.Code)
	}
	return w.Body.String()
}

// explorerRun simulates then confirms an action.
func (b *adBrowser) explorerRun(form, confirm url.Values) string {
	b.t.Helper()
	b.post("/app/explorer/action/simulate", form)
	if confirm == nil {
		confirm = url.Values{}
	}
	confirm.Set("token", b.session().ExplorerPlan.token)
	return b.post("/app/explorer/action/execute", confirm)
}

// TestExplorerActionsOnRealAD runs every action and reads the result with a
// connection of its own.
func TestExplorerActionsOnRealAD(t *testing.T) {
	b := newADBrowser(t)
	admin, err := dialAD(t, testAdminUPN, "TestPass123")
	if err != nil {
		t.Fatal(err)
	}
	lab := newExplorerLab(t, admin)
	dn := lab.user
	form := func(kind string, more url.Values) url.Values {
		v := url.Values{"kind": {kind}, "dn": {dn}}
		for k, x := range more {
			v[k] = x
		}
		return v
	}

	details := b.post("/app/explorer/details", url.Values{"dn": {dn}})
	for _, kind := range []string{"edit", "move", "password", "groups", "disable", "delete"} {
		if !strings.Contains(details, `data-kind="`+kind+`"`) {
			t.Errorf("details: no %s button", kind)
		}
	}
	for _, kind := range []string{"edit", "move", "password", "groups"} {
		if page := b.post("/app/explorer/action/form", form(kind, nil)); !strings.Contains(page, "submitAction('simulate'") {
			t.Errorf("%s: no form: %.300s", kind, page)
		}
	}

	// A simulation writes nothing.
	b.post("/app/explorer/action/simulate", form("edit", url.Values{"department": {"Sciences"}}))
	if got := lab.attr(dn, "department"); got != "" {
		t.Fatalf("the simulation wrote %q", got)
	}
	token := b.session().ExplorerPlan.token
	// The account changes between the simulation and the confirmation.
	lab.set(dn, "department", "Lettres")
	b.explorerFail("execute", url.Values{"token": {token}})
	if got := lab.attr(dn, "department"); got != "Lettres" {
		t.Errorf("a stale simulation was executed: %q", got)
	}
	b.explorerRun(form("edit", url.Values{"department": {""}, "title": {"Élève <déléguée>"}}), nil)
	if d, ti := lab.attr(dn, "department"), lab.attr(dn, "title"); d != "" || ti != "Élève <déléguée>" {
		t.Errorf("edit: department %q, title %q", d, ti)
	}
	b.explorerFail("execute", url.Values{"token": {token}}) // a token works once

	// Groups: the built-in ones cannot be added.
	b.explorerRun(form("groups", url.Values{"groups": {lab.group}}), nil)
	if got := lab.attr(dn, "memberOf"); !strings.EqualFold(got, lab.group) {
		t.Errorf("group not added: %q", got)
	}
	for _, protected := range []string{"Domain Admins", "DnsAdmins"} {
		b.explorerFail("simulate", form("groups", url.Values{"groups": {lab.group, "CN=" + protected + ",CN=Users," + testBaseDN}}))
	}
	b.explorerRun(form("groups", nil), nil)
	if got := lab.attr(dn, "memberOf"); got != "" {
		t.Errorf("group not removed: %q", got)
	}

	// Password: the account signs in with it, and the log does not hold it.
	page := b.explorerRun(form("password", nil), nil)
	m := regexp.MustCompile(`<span class="font-medium">([^<]+)</span>`).FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("no password in the result: %.900s", page)
	}
	password := html.UnescapeString(m[1])
	if _, err := dialAD(t, lab.sam+"@EDUSYNC.LOCAL", password); err != nil {
		t.Errorf("sign-in with the new password: %v", err)
	}
	b.explorerFail("simulate", form("password", url.Values{"password": {"abc"}}))

	// Disabling then enabling keeps the other options of the account.
	lab.set(dn, "userAccountControl", "66048") // password never expires
	b.explorerRun(form("disable", nil), nil)
	if got := lab.attr(dn, "userAccountControl"); got != "66050" {
		t.Errorf("disable: userAccountControl %s", got)
	}
	b.explorerRun(form("enable", nil), nil)
	if got := lab.attr(dn, "userAccountControl"); got != "66048" {
		t.Errorf("enable: userAccountControl %s", got)
	}

	b.explorerRun(form("move", url.Values{"ou": {lab.target}}), nil)
	dn = `CN=Martin\, Léa,` + lab.target
	if got := lab.attr(dn, "sAMAccountName"); got != lab.sam {
		t.Fatalf("not moved: %q", got)
	}

	// Deletion needs the username; a typo keeps the simulation.
	b.post("/app/explorer/action/simulate", form("delete", nil))
	token = b.session().ExplorerPlan.token
	b.explorerFail("execute", url.Values{"token": {token}, "confirm": {"other"}})
	if lab.attr(dn, "sAMAccountName") == "" {
		t.Fatal("deleted without the confirmation")
	}
	b.post("/app/explorer/action/execute", url.Values{"token": {token}, "confirm": {lab.sam}})
	if lab.attr(dn, "sAMAccountName") != "" {
		t.Error("account not deleted")
	}
	b.explorerFail("simulate", url.Values{"kind": {"delete"}, "dn": {"CN=Administrator,CN=Users," + testBaseDN}})

	entries, err := b.s.journal.List(audit.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	var log []string
	for _, e := range entries {
		if strings.Contains(e.Detail, password) {
			t.Errorf("the password is in the log: %s", e.Detail)
		}
		if e.Compte == lab.sam && e.Resultat == "succes" {
			log = append(log, e.ActionType)
		}
	}
	for _, action := range []string{"modification_attribut", "ajout_groupe", "retrait_groupe", "reinitialisation_mdp", "desactivation_compte", "activation_compte", "deplacement_compte", "suppression_compte"} {
		if !slices.Contains(log, action) {
			t.Errorf("%s is not in the log: %v", action, log)
		}
	}
}

// explorerLab is a test OU with one account, one group and a target OU.
type explorerLab struct {
	t                        *testing.T
	conn                     *ldap.Conn
	sam, user, group, target string
}

func newExplorerLab(t *testing.T, conn *ldap.Conn) *explorerLab {
	t.Helper()
	sam := fmt.Sprintf("act%d", time.Now().UnixNano()%1_000_000)
	root := "OU=" + sam + "," + testBaseDN
	l := &explorerLab{t, conn, sam, "CN=Martin\\, Léa," + root, "CN=grp-" + sam + "," + root, "OU=target," + root}
	add := func(dn string, attrs map[string]string) {
		t.Helper()
		req := ldap.NewAddRequest(dn, nil)
		for k, v := range attrs {
			req.Attribute(k, []string{v})
		}
		if err := conn.Add(req); err != nil {
			t.Fatalf("create %s: %v", dn, err)
		}
		t.Cleanup(func() { _ = conn.Del(ldap.NewDelRequest(dn, nil)) })
	}
	add(root, map[string]string{"objectClass": "organizationalUnit"})
	add(l.target, map[string]string{"objectClass": "organizationalUnit"})
	add(l.group, map[string]string{"objectClass": "group", "sAMAccountName": "grp-" + sam})
	add(l.user, map[string]string{"objectClass": "user", "sAMAccountName": sam, "displayName": "Léa Martin",
		"userPrincipalName": sam + "@EDUSYNC.LOCAL", "userAccountControl": "544"})
	return l
}

// attr reads an attribute, "" when it or the account is missing.
func (l *explorerLab) attr(dn, name string) string {
	l.t.Helper()
	res, err := l.conn.Search(ldap.NewSearchRequest(dn, ldap.ScopeBaseObject, ldap.NeverDerefAliases, 0, 0, false, "(objectClass=*)", []string{name}, nil))
	if ldap.IsErrorWithCode(err, ldap.LDAPResultNoSuchObject) {
		return ""
	}
	if err != nil {
		l.t.Fatalf("read %s: %v", dn, err)
	}
	return res.Entries[0].GetAttributeValue(name)
}

func (l *explorerLab) set(dn, name, value string) {
	l.t.Helper()
	req := ldap.NewModifyRequest(dn, nil)
	req.Replace(name, []string{value})
	if err := l.conn.Modify(req); err != nil {
		l.t.Fatalf("set %s: %v", name, err)
	}
}
