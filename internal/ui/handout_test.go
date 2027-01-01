package ui

import (
	"encoding/csv"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestHandoutExportsNewPasswords(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)
	auth := map[string]string{"Cookie": cookie.String()}
	get := func(source, format string) (int, http.Header, string) {
		w := demander(t, s, "POST", "/app/export/handout", url.Values{"source": {source}, "format": {format}}, auth)
		return w.Code, w.Header(), w.Body.String()
	}
	if code, _, _ := get(handoutUsers, "csv"); code == http.StatusOK {
		t.Error("nothing was processed: an error is expected, not an empty file")
	}

	const ou = "OU=3emeA,OU=Eleves,DC=EDUSYNC,DC=LOCAL"
	s.setHandout(cookie.Value, handoutUsers, []map[string]any{handoutRow("CN=Zoé,"+ou, "zoe.l", "Zoé Lefèvre", `a;"B1=`)})
	s.setHandout(cookie.Value, handoutMigration, []map[string]any{handoutRow("CN=x,"+ou, "tom.m", "", "")})

	code, header, body := get(handoutUsers, "csv")
	if code != http.StatusOK || header.Get("Cache-Control") != "no-store" {
		t.Fatalf("code %d, headers %v", code, header)
	}
	r := csv.NewReader(strings.NewReader(strings.TrimPrefix(body, "\xEF\xBB\xBF")))
	r.Comma = ';'
	rows, err := r.ReadAll()
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows %q, err %v", rows, err)
	}
	if got := strings.Join(rows[1], "|"); got != `Zoé Lefèvre|zoe.l|3emeA|a;"B1=` {
		t.Errorf("row = %q", got)
	}
	if code, _, body := get(handoutUsers, "labels"); code != http.StatusOK || !strings.HasPrefix(body, "%PDF") {
		t.Errorf("labels: code %d, %.100q", code, body)
	}
	if _, _, body := get(handoutMigration, "csv"); !strings.Contains(body, "tom.m;tom.m;3emeA") || strings.Contains(body, "Mot de passe") {
		t.Errorf("a migration sets no password: %q", body)
	}

	// A run without success keeps the export; a name never becomes a formula.
	s.setHandout(cookie.Value, handoutUsers, nil)
	s.setHandout(cookie.Value, handoutPassword, []map[string]any{handoutRow("CN=x,"+ou, "eve", "=1+1", "+keep")})
	if code, _, _ := get(handoutUsers, "csv"); code != http.StatusOK {
		t.Error("a run without success dropped the previous passwords")
	}
	if _, _, body := get(handoutPassword, "csv"); !strings.Contains(body, "'=1+1;eve;3emeA;+keep") {
		t.Errorf("formula guard: %q", body)
	}

	// Another session never sees these accounts.
	other := ouvrirSession(t, s)
	w := demander(t, s, "POST", "/app/export/handout", url.Values{"source": {handoutUsers}}, map[string]string{"Cookie": other.String()})
	if w.Code == http.StatusOK {
		t.Error("the accounts of a session are visible from another one")
	}
	// The log counts the accounts and never holds a password.
	entries := demander(t, s, "GET", "/app/audit", nil, auth).Body.String()
	if strings.Contains(entries, "B1=") {
		t.Error("password in the log")
	}
}
