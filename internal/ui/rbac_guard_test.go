package ui

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/estemobs/EduSync-AD/internal/audit"
	"github.com/estemobs/EduSync-AD/internal/rbac"
)

// deleguer writes delegations.json directly, as an administrator would have.
func deleguer(t *testing.T, dir string, grants ...rbac.Grant) {
	t.Helper()
	for i := range grants {
		grants[i].ID = grants[i].Operateur
		grants[i].Actif = true
	}
	if err := rbac.SauvegarderGrants(grants, filepath.Join(dir, rbac.NomFichier)); err != nil {
		t.Fatal(err)
	}
}

func TestRBACRefusePerteAdmin(t *testing.T) {
	s, dir := nouveauServeur(t)
	cookie := ouvrirSession(t, s)
	w := demander(t, s, "POST", "/app/rbac/ajouter", url.Values{
		"operateur": {"alice"}, "role": {"helpdesk"}, "ous": {"OU=x,DC=lycee,DC=local"}, "actif": {"1"},
	}, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if !strings.Contains(w.Body.String(), "vous perdriez") {
		t.Fatalf("first third-party delegate accepted: %s", w.Body.String())
	}
	if grants, _ := rbac.ChargerGrants(filepath.Join(dir, rbac.NomFichier)); len(grants) != 0 {
		t.Errorf("delegation saved despite the refusal: %+v", grants)
	}
}

func TestRBACAdminPagesNeedAdmin(t *testing.T) {
	s, dir := nouveauServeur(t)
	// Administrator is helpdesk: may reset passwords, may not administer.
	deleguer(t, dir,
		rbac.Grant{Operateur: "chef", Role: rbac.SuperAdmin},
		rbac.Grant{Operateur: "Administrator", Role: rbac.Helpdesk, OUs: []string{"OU=x,DC=edusync,DC=local"}},
	)
	cookie := ouvrirSession(t, s)
	entetes := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}

	// /app/parametres needs AD (requireAuth), refused here after the pool
	// step, so it is checked through the route table below.
	for _, chemin := range []string{"/app/rbac", "/app/api", "/app/multisite", "/app/compliance"} {
		w := demander(t, s, "GET", chemin, nil, entetes)
		if w.Code != http.StatusForbidden {
			t.Errorf("%s: code %d, expected 403", chemin, w.Code)
		}
	}
	hx := demander(t, s, "POST", "/app/rbac/ajouter", url.Values{}, map[string]string{
		"Cookie": cookie.Name + "=" + cookie.Value, "HX-Request": "true",
	})
	if hx.Code != http.StatusForbidden || !strings.Contains(hx.Body.String(), "refusée") {
		t.Errorf("HTMX fragment: %d %s", hx.Code, hx.Body.String())
	}
	// Helpdesk may use the vault (reset_password).
	if w := demander(t, s, "GET", "/app/vault", nil, entetes); w.Code != http.StatusOK {
		t.Errorf("/app/vault: code %d, expected 200", w.Code)
	}
	// Deleting or purging vault entries is an administrator action.
	for _, chemin := range []string{"/app/vault/supprimer", "/app/vault/purger"} {
		if w := demander(t, s, "POST", chemin, url.Values{}, entetes); w.Code != http.StatusForbidden {
			t.Errorf("%s: code %d, expected 403", chemin, w.Code)
		}
	}

	entrees, err := s.journal.List(audit.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	refus := 0
	for _, e := range entrees {
		if e.ActionType == "refus_rbac" {
			refus++
		}
	}
	if refus < 5 {
		t.Errorf("logged refusals: %d", refus)
	}
}

func TestRBACReadOnlyCannotUseVault(t *testing.T) {
	s, dir := nouveauServeur(t)
	deleguer(t, dir, rbac.Grant{Operateur: "chef", Role: rbac.SuperAdmin})
	cookie := ouvrirSession(t, s) // Administrator is not listed: read-only
	w := demander(t, s, "GET", "/app/vault", nil, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if w.Code != http.StatusForbidden {
		t.Errorf("/app/vault in read-only mode: code %d", w.Code)
	}
}

func TestRBACNoDelegationKeepsFullAccess(t *testing.T) {
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)
	if w := demander(t, s, "GET", "/app/rbac", nil, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}); w.Code != http.StatusOK {
		t.Errorf("without a delegation: code %d, expected 200", w.Code)
	}
}

// Every admin route is wrapped: a new admin page cannot be added unguarded.
func TestRBACAdminRoutesAreGuarded(t *testing.T) {
	src, err := os.ReadFile("server.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, ligne := range strings.Split(string(src), "\n") {
		if !strings.Contains(ligne, "mux.HandleFunc(") {
			continue
		}
		for _, prefixe := range []string{"/app/rbac", "/app/parametres", "/app/backup", "/app/api", "/app/multisite", "/app/compliance", "/app/updater/install"} {
			if strings.Contains(ligne, " "+prefixe) && !strings.Contains(ligne, `exiger`) {
				t.Errorf("unprotected route: %s", strings.TrimSpace(ligne))
			}
		}
		attendu := `exiger("reset_password"`
		if strings.Contains(ligne, " /app/vault/supprimer") || strings.Contains(ligne, " /app/vault/purger") {
			attendu = `exiger("admin"`
		}
		if strings.Contains(ligne, " /app/vault") && !strings.Contains(ligne, attendu) {
			t.Errorf("unprotected vault route: %s", strings.TrimSpace(ligne))
		}
	}
}
