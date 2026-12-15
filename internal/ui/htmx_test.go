package ui

import (
	"bytes"
	"io/fs"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/estemobs/EduSync-AD/web"
)

// A HTMX POST must return only the template root: nesting a full page inside
// the target div breaks the layout and its scripts.
func TestRendreHTMXRenvoieSansLayout(t *testing.T) {
	s := newTestServer(t)
	d := donneesTestCompletes()
	d.Fragment = true

	rec := httptest.NewRecorder()
	s.rendre(rec, 200, "users.html", d)
	corps := rec.Body.String()
	if strings.Contains(corps, "<html") || strings.Contains(corps, "<!doctype") {
		t.Errorf("un rendu HTMX ne doit pas contenir le layout : %.200s", corps)
	}
	if !strings.Contains(corps, "users.import") && !strings.Contains(corps, "Gestion des utilisateurs") {
		t.Errorf("le contenu de la page manque : %.200s", corps)
	}
}

func TestPasswordPageModes(t *testing.T) {
	s := newTestServer(t)
	for mode, champ := range map[string]string{
		"ou":    `name="ou"`,
		"group": `name="group_dn"`,
		"csv":   `name="csv_file"`,
	} {
		d := donneesTestCompletes()
		d.ModePwd = mode
		var buf bytes.Buffer
		tmpl := s.pages["password.html"]
		if err := tmpl.ExecuteTemplate(&buf, "layout", d); err != nil {
			t.Fatalf("mode %s: %v", mode, err)
		}
		if !strings.Contains(buf.String(), champ) {
			t.Errorf("mode %s : champ %s absent", mode, champ)
		}
	}
}

// Every static hx-target must have a matching id somewhere in the templates,
// otherwise the button silently does nothing in the browser.
func TestHXTargetsExistants(t *testing.T) {
	ids := map[string]bool{}
	fichiers, err := fs.Glob(web.FS, "templates/*.html")
	if err != nil {
		t.Fatal(err)
	}
	idRe := regexp.MustCompile(`\bid="([^"]+)"`)
	targetRe := regexp.MustCompile(`hx-target="([^"]+)"`)
	for _, f := range fichiers {
		brut, _ := fs.ReadFile(web.FS, f)
		for _, m := range idRe.FindAllStringSubmatch(string(brut), -1) {
			ids[m[1]] = true
		}
	}
	for _, f := range fichiers {
		brut, _ := fs.ReadFile(web.FS, f)
		for _, m := range targetRe.FindAllStringSubmatch(string(brut), -1) {
			if strings.Contains(m[1], "{{") {
				continue
			}
			for _, cible := range regexp.MustCompile(`#([A-Za-z0-9_-]+)`).FindAllStringSubmatch(m[1], -1) {
				if !ids[cible[1]] {
					t.Errorf("%s : hx-target #%s n'existe dans aucun gabarit", f, cible[1])
				}
			}
		}
	}
}
