package ui

import (
	"net/http/httptest"
	"strings"
	"testing"
)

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
