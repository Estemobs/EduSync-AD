package ui

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/estemobs/EduSync-AD/internal/models"
	"github.com/go-ldap/ldap/v3"
)

// The published figures are in docs/BENCHMARKS.md, with the command.

// pupilsCSV returns n pupils with different names, all placed in ou.
func pupilsCSV(n int, ou string) string {
	first := []string{"Zoé", "Anne-Marie", "Maël", "Inès", "Jean", "Chloé", "Noah", "Léa", "Hugo", "Aïcha"}
	var b strings.Builder
	b.WriteString("first_name;last_name;ou\n")
	for i := range n {
		// Digits written as letters: names have no digits.
		name := strings.Map(func(r rune) rune { return r - '0' + 'a' }, fmt.Sprintf("%05d", i))
		fmt.Fprintf(&b, "%s;%s;%s\n", first[i%len(first)], name, ou)
	}
	return b.String()
}

// benchBrowser is signed in, with a new empty OU emptied again by clean.
func benchBrowser(b *testing.B) (browser *adBrowser, ou string, clean func() int) {
	b.Helper()
	browser = newADBrowser(b)
	cfg, err := config.Load(browser.s.opts.ConfigPath)
	if err != nil {
		b.Fatal(err)
	}
	cfg.PolitiqueMDPEleve = models.PasswordPolicy{Longueur: 14, Majuscules: true, Chiffres: true, CaracteresSpeciaux: true}
	if err := config.Save(cfg, browser.s.opts.ConfigPath); err != nil {
		b.Fatal(err)
	}
	admin, err := dialAD(b, testAdminUPN, "TestPass123")
	if err != nil {
		b.Fatalf("admin bind: %v", err)
	}
	ou = fmt.Sprintf("OU=Bench%d,%s", time.Now().UnixNano()%1_000_000, testBaseDN)
	add := ldap.NewAddRequest(ou, nil)
	add.Attribute("objectClass", []string{"organizationalUnit"})
	if err := admin.Add(add); err != nil {
		b.Fatalf("create OU: %v", err)
	}
	clean = func() int {
		res, err := admin.Search(ldap.NewSearchRequest(ou, ldap.ScopeSingleLevel, ldap.NeverDerefAliases, 0, 0, false,
			"(objectClass=user)", []string{"sAMAccountName"}, nil))
		if err != nil {
			b.Fatal(err)
		}
		for _, e := range res.Entries {
			if err := admin.Del(ldap.NewDelRequest(e.DN, nil)); err != nil {
				b.Fatal(err)
			}
		}
		return len(res.Entries)
	}
	b.Cleanup(func() {
		clean()
		_ = admin.Del(ldap.NewDelRequest(ou, nil))
	})
	return browser, ou, clean
}

// simulate imports the file and fails if a row is refused.
func simulate(b *testing.B, browser *adBrowser, file string, n int) {
	b.Helper()
	browser.upload("/app/users/import", file, nil)
	rows := browser.session().DerniereSimulation
	if len(rows) != n {
		b.Fatalf("simulation: want %d rows, got %d", n, len(rows))
	}
	for _, row := range rows {
		if row.Erreur != "" {
			b.Fatalf("%s %s refused: %s", row.Source.Prenom, row.Source.Nom, row.Erreur)
		}
	}
}

// From the uploaded file to the page that shows the simulation.
func BenchmarkSimulate1500OnRealAD(b *testing.B) {
	browser, ou, clean := benchBrowser(b)
	file := pupilsCSV(1500, ou)
	for b.Loop() {
		simulate(b, browser, file, 1500)
	}
	if n := clean(); n != 0 {
		b.Fatalf("the simulation wrote %d accounts", n)
	}
}

// From the confirmation to the result page: accounts, passwords and log.
func BenchmarkCreate100OnRealAD(b *testing.B) {
	browser, ou, clean := benchBrowser(b)
	file := pupilsCSV(100, ou)
	form := url.Values{"forcer_mdp": {"1"}, champSelection: {"1"}}
	for i := range 100 {
		form.Add(champLignes, strconv.Itoa(i))
	}
	for b.Loop() {
		b.StopTimer()
		simulate(b, browser, file, 100)
		b.StartTimer()
		browser.post("/app/users/execute", form)
		b.StopTimer()
		if n := clean(); n != 100 {
			b.Fatalf("want 100 accounts in the directory, got %d", n)
		}
		b.StartTimer()
	}
}
