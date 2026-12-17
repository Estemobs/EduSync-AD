package ui

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNormaliserOU(t *testing.T) {
	base := "DC=edusync,DC=local"
	for in, want := range map[string]string{
		"":                              "",
		"Eleves":                        "OU=Eleves," + base,
		"OU=Eleves":                     "OU=Eleves," + base,
		"OU=6A,OU=Eleves":               "OU=6A,OU=Eleves," + base,
		"OU=Eleves,DC=edusync,DC=local": "OU=Eleves,DC=edusync,DC=local",
	} {
		if got := normaliserOU(in, base); got != want {
			t.Errorf("normaliserOU(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDetectCSVSeparatorIgnoresDNCommas(t *testing.T) {
	s := newTestServer(t)
	csv := "identifiant;ou_source;ou_cible\nhugo;OU=Eleves,DC=a,DC=b;OU=Personnels,DC=a,DC=b\n"
	if got := s.detectCSVSeparator(strings.NewReader(csv)); got != ';' {
		t.Errorf("separator = %q, want ';'", got)
	}
}

func TestPasswordExecuteShowsResults(t *testing.T) {
	s := newTestServer(t)
	d := donneesTestCompletes()
	d.Fragment = true
	d.ResultatPwd = &PasswordExecResult{Crees: 1, Lignes: []MigrationExecLine{{Identifiant: "lea.martin", NouveauMDP: "Secret42x", Statut: "succes"}}}
	rec := httptest.NewRecorder()
	s.rendre(rec, 200, "password_execute.html", d)
	if !strings.Contains(rec.Body.String(), "Secret42x") {
		t.Errorf("new password not shown: %.300s", rec.Body.String())
	}
}
