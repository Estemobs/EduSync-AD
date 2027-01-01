package ui

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/estemobs/EduSync-AD/internal/audit"
)

// Every action type written by the code must be listed and translated.
func TestActionTypesAreListedAndTranslated(t *testing.T) {
	written := regexp.MustCompile(`(?:nouvelleEntree\(|journaliseExport\(sess, |journaliserSauvegarde\(sess, |auditClassSpaces\(sess, |recordDeletion\(sess, |\brecord\(|\.journaliser\()"(\w+)"`)
	found := map[string]bool{}
	for _, pattern := range []string{"*.go", "../portal/*.go"} {
		files, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			source, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range written.FindAllStringSubmatch(string(source), -1) {
				found[m[1]] = true
			}
		}
	}
	if len(found) < 30 {
		t.Fatalf("only %d action types found in the code: update the pattern", len(found))
	}
	for code := range found {
		if !slices.Contains(actionTypes, code) {
			t.Errorf("%s is missing from actionTypes", code)
		}
	}
	for _, code := range actionTypes {
		if !found[code] {
			t.Errorf("%s is never written", code)
		}
		for _, langue := range []string{"fr", "en"} {
			if messages[langue]["action."+code] == "" {
				t.Errorf("%s has no %s text", code, langue)
			}
		}
	}
}

func TestActionLogShowsLabels(t *testing.T) {
	s := newTestServer(t)
	d := PageData{Langue: "en", Theme: "clair", Actions: []audit.Entry{
		{ActionType: "reinitialisation_mdp", Resultat: "succes"},
		{ActionType: "create_user", Resultat: "echec"},
	}}
	for _, page := range []string{"audit.html", "dashboard.html"} {
		d.Connecte = true
		rec := httptest.NewRecorder()
		s.rendre(rec, 200, page, d)
		body := rec.Body.String()
		for _, want := range []string{">Password reset<", ">create_user<"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: %s missing", page, want)
			}
		}
		if !strings.Contains(body, "Success") || !strings.Contains(body, "Failure") {
			t.Errorf("%s: result not translated", page)
		}
	}
}
