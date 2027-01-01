package ui

import (
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
)

// Every module page declared in routes() must be reachable from the menu.
func TestMenuCoversEveryPage(t *testing.T) {
	src, err := os.ReadFile("server.go")
	if err != nil {
		t.Fatal(err)
	}
	dansMenu := map[string]bool{}
	for _, g := range menuModules {
		for _, e := range g.Entrees {
			dansMenu[e.Chemin] = true
		}
	}
	// Top-level pages only: nested GET routes are HTMX fragments or downloads.
	for _, m := range regexp.MustCompile(`"GET (/app/[a-z-]+)"`).FindAllStringSubmatch(string(src), -1) {
		if !dansMenu[m[1]] {
			t.Errorf("page missing from the menu: %s", m[1])
		}
	}
}

func TestMenuLabelsExistInBothLanguages(t *testing.T) {
	for _, g := range menuModules {
		cles := []string{g.Cle}
		for _, e := range g.Entrees {
			cles = append(cles, e.Cle)
		}
		for _, cle := range cles {
			for _, langue := range []string{"fr", "en"} {
				if _, ok := messages[langue][cle]; !ok {
					t.Errorf("label %q missing in %s", cle, langue)
				}
			}
		}
	}
}

// Pages behind requireAuth need a live AD connection; the others only need a
// session, so they are rendered here.
func pagesSansAD(t *testing.T) map[string]bool {
	t.Helper()
	src, err := os.ReadFile("server.go")
	if err != nil {
		t.Fatal(err)
	}
	pages := map[string]bool{}
	for _, m := range regexp.MustCompile(`"GET (/app/[a-z/-]+)", s\.requireAuthSession\(`).FindAllStringSubmatch(string(src), -1) {
		pages[m[1]] = true
	}
	return pages
}

func TestMenuLinksWorkAndShowMenu(t *testing.T) {
	sansAD := pagesSansAD(t)
	s, _ := nouveauServeur(t)
	cookie := ouvrirSession(t, s)
	entetes := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}
	for _, g := range menuModules {
		for _, e := range g.Entrees {
			if !sansAD[e.Chemin] {
				continue
			}
			w := demander(t, s, "GET", e.Chemin, nil, entetes)
			if w.Code != http.StatusOK {
				t.Errorf("%s: code %d", e.Chemin, w.Code)
				continue
			}
			corps := w.Body.String()
			if !strings.Contains(corps, `href="/app/vault"`) {
				t.Errorf("%s: menu missing", e.Chemin)
			}
		}
	}
}

func TestMenuHiddenWhenLoggedOut(t *testing.T) {
	s, _ := nouveauServeur(t)
	w := demander(t, s, "GET", "/login", nil, nil)
	if strings.Contains(w.Body.String(), `href="/app/vault"`) {
		t.Error("the module menu must not be shown before the sign-in")
	}
}

func TestMenuActif(t *testing.T) {
	if !menuActif("/app/users", "/app/users") || !menuActif("/app/users/x", "/app/users") {
		t.Error("active path not recognised")
	}
	if menuActif("/app/users-old", "/app/users") {
		t.Error("prefix without a separator taken as active")
	}
}
