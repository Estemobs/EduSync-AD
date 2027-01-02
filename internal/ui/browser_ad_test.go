package ui

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/go-ldap/ldap/v3"
)

// End-to-end tests: a real browser (Chrome or Chromium) uses the pages as an
// operator does, with their JavaScript, on the test AD.

// findBrowser returns the path of a Chromium browser. EDUSYNC_BROWSER comes first.
func findBrowser(t *testing.T) string {
	t.Helper()
	if path := os.Getenv("EDUSYNC_BROWSER"); path != "" {
		return path
	}
	for _, name := range []string{"google-chrome", "chromium", "chromium-browser", "brave"} {
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}
	if os.Getenv("CI") != "" {
		t.Fatal("no browser on the CI machine: the end-to-end tests would be skipped without notice")
	}
	t.Skip("no Chromium browser found: install one or set EDUSYNC_BROWSER")
	return ""
}

// webPage is a browser tab on a running interface.
type webPage struct {
	t    *testing.T
	ctx  context.Context
	base string

	mu       sync.Mutex
	problems []string // JavaScript errors and refused requests
}

func openWebPage(t *testing.T) *webPage {
	t.Helper()
	if os.Getenv("AD_TEST") == "" {
		t.Skip("AD_TEST not set: start the test AD with `task ad:start` (docs/AD_TEST_ENV.md)")
	}
	browser := findBrowser(t)
	s, _ := nouveauServeur(t)
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)

	options := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(browser), chromedp.WindowSize(1280, 900), chromedp.NoSandbox)
	alloc, stopBrowser := chromedp.NewExecAllocator(context.Background(), options...)
	t.Cleanup(stopBrowser)
	tab, closeTab := chromedp.NewContext(alloc)
	t.Cleanup(closeTab)

	p := &webPage{t: t, ctx: tab, base: srv.URL}
	err := chromedp.Listen(tab, func(event any) {
		problem := ""
		switch e := event.(type) {
		case *runtime.EventExceptionThrown:
			problem = "JavaScript: " + e.ExceptionDetails.Text
			if e.ExceptionDetails.Exception != nil {
				problem += " " + e.ExceptionDetails.Exception.Description
			}
		case *network.EventResponseReceived:
			if e.Response.Status >= 400 {
				problem = fmt.Sprintf("HTTP %d: %s", e.Response.Status, e.Response.URL)
			}
		}
		if problem != "" {
			p.mu.Lock()
			p.problems = append(p.problems, problem)
			p.mu.Unlock()
		}
	})
	if err != nil {
		t.Fatalf("starting %s: %v", browser, err)
	}
	return p
}

// run executes browser actions. An action waits for its element: a missing one
// fails after 20 seconds, with the text of the page.
func (p *webPage) run(what string, actions ...chromedp.Action[chromedp.Void]) {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(p.ctx, 20*time.Second)
	defer cancel()
	if err := chromedp.Do(ctx, actions...); err != nil {
		late, cancel := context.WithTimeout(p.ctx, 5*time.Second)
		defer cancel()
		text, _ := chromedp.Run(late, chromedp.Evaluate[string]("document.body.innerText"))
		p.t.Fatalf("%s: %v\npage: %.800s", what, err, text)
	}
}

// takeProblems returns the problems seen since the last call.
func (p *webPage) takeProblems() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	found := p.problems
	p.problems = nil
	return found
}

func (p *webPage) open(path string) chromedp.Action[chromedp.Void] {
	return chromedp.Navigate(p.base + path)
}

// waitText waits until the element shows the text. It asks again after an error,
// since chromedp.Poll stops when the page changes.
func waitText(selector, text string) chromedp.Action[chromedp.Void] {
	shown := chromedp.Evaluate[bool](fmt.Sprintf("!!document.querySelector(%q)?.innerText.includes(%q)", selector, text))
	return chromedp.Func(func(ctx context.Context, _ *chromedp.Target) error {
		for {
			if ok, err := chromedp.Run(ctx, shown); err == nil && ok {
				return nil
			}
			select {
			case <-ctx.Done():
				return fmt.Errorf("%q not shown in %s: %w", text, selector, ctx.Err())
			case <-time.After(100 * time.Millisecond):
			}
		}
	})
}

func (p *webPage) signIn(password string) {
	p.t.Helper()
	p.run("sign-in form",
		p.open("/login"),
		chromedp.SetValue(chromedp.CSS("#domaine"), "EDUSYNC.LOCAL"),
		chromedp.SetValue(chromedp.CSS("#controleur"), "127.0.0.1"),
		chromedp.SetValue(chromedp.CSS("#utilisateur"), "Administrator"),
		chromedp.SetValue(chromedp.CSS("#motdepasse"), password),
		chromedp.Evaluate[chromedp.Void]("document.querySelector('input[type=checkbox][name=verify_cert]').checked = false"),
		chromedp.Click(chromedp.CSS("form[action='/login'] button[type=submit]")),
	)
}

// Sign in, import a CSV file, correct a row, create the account, find it in the
// explorer, then in the log.
func TestBrowserImportOnRealAD(t *testing.T) {
	p := openWebPage(t)
	admin, err := dialAD(t, testAdminUPN, "TestPass123")
	if err != nil {
		t.Fatalf("admin bind: %v", err)
	}
	suffix := time.Now().UnixNano() % 1_000_000
	surname, edited := fmt.Sprintf("Browser%d", suffix), fmt.Sprintf("e2e%d", suffix)
	accounts := func() []*ldap.Entry {
		t.Helper()
		res, err := admin.Search(ldap.NewSearchRequest(testBaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 0, 0, false,
			"(&(objectClass=user)(sn="+surname+"))", []string{"sAMAccountName"}, nil))
		if err != nil {
			t.Fatal(err)
		}
		return res.Entries
	}
	t.Cleanup(func() {
		for _, e := range accounts() {
			_ = admin.Del(ldap.NewDelRequest(e.DN, nil))
		}
	})

	p.signIn("not the password")
	refused := ""
	for end := time.Now().Add(20 * time.Second); refused == "" && time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		refused = strings.Join(p.takeProblems(), "\n")
	}
	if !strings.Contains(refused, "HTTP 422") { // also proves that refused requests are seen
		t.Fatalf("wrong password: want HTTP 422, got %q", refused)
	}
	p.signIn("TestPass123")
	p.run("dashboard", waitText("header", "Administrator"))

	file := filepath.Join(t.TempDir(), "accounts.csv")
	content := "first_name;last_name;ou\nZoé;" + surname + ";OU=Eleves," + testBaseDN + "\nMax;" + surname + ";OU=Eleves," + testBaseDN + "\n"
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	p.run("simulation", p.open("/app/users"),
		chromedp.SetUploadFiles(chromedp.CSS("#csv_file"), []string{file}),
		chromedp.Click(chromedp.CSS("form[action='/app/users/import'] button[type=submit]")),
		chromedp.WaitVisible(chromedp.CSS("#execute-form button[type=submit]")))
	if found := accounts(); len(found) != 0 {
		t.Fatalf("the simulation wrote %d accounts", len(found))
	}
	p.run("creation",
		chromedp.SetValue(chromedp.CSS("input[name='lignes[0].identifiant']"), edited),
		chromedp.Click(chromedp.CSS("input[name=lignes][value='1']")), // leave the second row out
		chromedp.Click(chromedp.CSS("#execute-form button[type=submit]")),
		waitText("#execute-result", edited))
	if found := accounts(); len(found) != 1 || found[0].GetAttributeValue("sAMAccountName") != edited {
		t.Fatalf("want only %s in the directory, got %v", edited, found)
	}

	p.run("explorer", p.open("/app/explorer"),
		chromedp.SendKeys(chromedp.CSS("#search-query"), surname+"\r"),
		waitText("#explorer-results", surname),
		chromedp.Click(chromedp.CSS("#explorer-results tr[data-dn]")),
		waitText("#explorer-details-content", edited))
	p.run("log", p.open("/app/audit"), waitText("main", edited))

	if problems := p.takeProblems(); len(problems) > 0 {
		t.Errorf("errors in the browser:\n%s", strings.Join(problems, "\n"))
	}
}

// Every page of the menu opens in both languages, without a JavaScript error
// nor a refused request.
func TestBrowserOpensEveryPageOnRealAD(t *testing.T) {
	p := openWebPage(t)
	p.signIn("TestPass123")
	p.run("dashboard", waitText("header", "Administrator"))
	links, err := chromedp.Run(p.ctx, chromedp.Evaluate[[]string](`[...new Set([...document.querySelectorAll('a[href^="/app/"]')].map(a => a.getAttribute('href')))]`))
	if err != nil || len(links) < 20 {
		t.Fatalf("%d links in the menu (%v): %v", len(links), err, links)
	}
	for _, language := range []string{"fr", "en"} {
		p.run(language, chromedp.Evaluate[chromedp.Void](
			"fetch('/langue', {method: 'POST', body: new URLSearchParams({langue: '"+language+"'})})", chromedp.EvalAwaitPromise))
		for _, link := range links {
			p.run(link, p.open(link), chromedp.WaitVisible(chromedp.CSS("h1")))
			shown, err := chromedp.Run(p.ctx, chromedp.Evaluate[string]("document.documentElement.lang"))
			if err != nil || shown != language {
				t.Errorf("%s is in %q, want %q (%v)", link, shown, language, err)
			}
			if problems := p.takeProblems(); len(problems) > 0 {
				t.Errorf("%s (%s):\n%s", link, language, strings.Join(problems, "\n"))
			}
		}
	}
}

// Every action on an account, run from its details window in the explorer. The
// result is read in the directory with a connection of its own.
func TestBrowserExplorerActionsOnRealAD(t *testing.T) {
	p := openWebPage(t)
	admin, err := dialAD(t, testAdminUPN, "TestPass123")
	if err != nil {
		t.Fatalf("admin bind: %v", err)
	}
	lab := newExplorerLab(t, admin)
	dn := lab.user
	// The pages show the names as the directory writes them, case included.
	group, target := lab.attr(lab.group, "distinguishedName"), lab.attr(lab.target, "distinguishedName")
	moved := `CN=Martin\, Léa,` + lab.target
	t.Cleanup(func() { _ = admin.Del(ldap.NewDelRequest(moved, nil)) }) // left there by a failure

	p.signIn("TestPass123")
	p.run("dashboard", waitText("header", "Administrator"))

	const window = "#explorer-details-content "
	confirmForm := window + "form:has(input[name=token]) "
	// start opens the account and clicks the button of the action.
	start := func(kind string) {
		t.Helper()
		p.run(kind+": open the account", p.open("/app/explorer"),
			chromedp.Click(chromedp.CSS("input[name=include_disabled]")), // off by default
			chromedp.SendKeys(chromedp.CSS("#search-query"), lab.sam+"\r"),
			waitText("#explorer-results", lab.sam),
			chromedp.Click(chromedp.CSS("#explorer-results tr[data-dn^='CN=Martin']")), // the search also finds the group and the OU
			chromedp.Click(chromedp.CSS(window+"button[data-kind="+kind+"]")))
	}
	simulate := func(kind string, fill ...chromedp.Action[chromedp.Void]) {
		t.Helper()
		p.run(kind+": simulate", append(fill,
			chromedp.Click(chromedp.CSS(window+"form button[type=submit]")),
			chromedp.WaitVisible(chromedp.CSS(confirmForm+"button[type=submit]")))...)
	}
	confirm := func(kind string) {
		t.Helper()
		p.run(kind+": confirm",
			chromedp.Click(chromedp.CSS(confirmForm+"button[type=submit]")),
			chromedp.WaitVisible(chromedp.CSS(window+"[data-action-done]")))
	}
	check := func(what, dn, attr, want string) {
		t.Helper()
		if got := lab.attr(dn, attr); !strings.EqualFold(got, want) {
			t.Fatalf("%s: %s is %q, want %q", what, attr, got, want)
		}
	}

	start("edit")
	simulate("edit", chromedp.SetValue(chromedp.CSS(window+"input[name=department]"), "Sciences"))
	check("simulated edit", dn, "department", "")
	confirm("edit")
	check("edit", dn, "department", "Sciences")

	start("groups")
	simulate("groups", chromedp.Click(chromedp.CSS(window+"input[name=groups][value='"+group+"']")))
	confirm("groups")
	check("groups", dn, "memberOf", lab.group)

	password := fmt.Sprintf("Browser-Pass-%d", time.Now().UnixNano())
	start("password")
	simulate("password",
		chromedp.SetValue(chromedp.CSS(window+"input[name=password]"), password),
		chromedp.Click(chromedp.CSS(window+"input[name=force_change]"))) // not at the next sign-in
	confirm("password")
	if _, err := dialAD(t, lab.sam+"@EDUSYNC.LOCAL", password); err != nil {
		t.Fatalf("sign-in with the new password: %v", err)
	}

	lab.set(dn, "userAccountControl", "66048") // password never expires: kept below
	start("disable")
	confirm("disable")
	check("disable", dn, "userAccountControl", "66050")
	start("enable")
	confirm("enable")
	check("enable", dn, "userAccountControl", "66048")

	start("move") // to an OU inside another one
	simulate("move", chromedp.SetValue(chromedp.CSS(window+"select[name=ou]"), target))
	confirm("move")
	check("move", moved, "sAMAccountName", lab.sam)

	if problems := p.takeProblems(); len(problems) > 0 {
		t.Errorf("errors in the browser:\n%s", strings.Join(problems, "\n"))
	}

	// A wrong username deletes nothing and says so in the window.
	start("delete")
	p.run("delete: wrong username",
		chromedp.SetValue(chromedp.CSS(confirmForm+"input[name=confirm]"), "other"),
		chromedp.Click(chromedp.CSS(confirmForm+"button[type=submit]")),
		chromedp.WaitVisible(chromedp.CSS(window+"[data-action-errors] *")))
	check("refused deletion", moved, "sAMAccountName", lab.sam)
	if problems := p.takeProblems(); len(problems) != 1 || !strings.Contains(problems[0], "HTTP 422") {
		t.Errorf("wrong username: want one HTTP 422, got %v", problems)
	}
	p.run("delete: right username", chromedp.SetValue(chromedp.CSS(confirmForm+"input[name=confirm]"), lab.sam))
	confirm("delete")
	check("delete", moved, "sAMAccountName", "")
	if problems := p.takeProblems(); len(problems) > 0 {
		t.Errorf("errors in the browser:\n%s", strings.Join(problems, "\n"))
	}
}
