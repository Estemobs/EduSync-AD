package ui

import (
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/estemobs/EduSync-AD/internal/models"
)

var (
	settingsForm     = regexp.MustCompile(`(?s)<form method="post" action="(/app/parametres/\w+)".*?</form>`)
	settingsInput    = regexp.MustCompile(`<input [^>]*>`)
	settingsSelect   = regexp.MustCompile(`(?s)<select name="(\w+)".*?</select>`)
	settingsSelected = regexp.MustCompile(`<option value="(\w+)" selected>`)
	settingsName     = regexp.MustCompile(` name="(\w+)"`)
	settingsValue    = regexp.MustCompile(` value="([^"]*)"`)
)

// submittedValues returns what a browser posts for an untouched form.
func submittedValues(t *testing.T, form string) url.Values {
	t.Helper()
	values := url.Values{}
	for _, input := range settingsInput.FindAllString(form, -1) {
		if strings.Contains(input, `type="checkbox"`) && !strings.Contains(input, " checked") {
			continue
		}
		value := ""
		if m := settingsValue.FindStringSubmatch(input); m != nil {
			value = html.UnescapeString(m[1])
		}
		values.Set(settingsName.FindStringSubmatch(input)[1], value)
	}
	for _, sel := range settingsSelect.FindAllStringSubmatch(form, -1) {
		m := settingsSelected.FindStringSubmatch(sel[0])
		if m == nil {
			t.Fatalf("%s: no option selected", sel[1])
		}
		values.Set(sel[1], m[1])
	}
	return values
}

// TestSettingsPageKeepsSavedValues checks that saving each tab without a
// change leaves the configuration as it was.
func TestSettingsPageKeepsSavedValues(t *testing.T) {
	custom := config.DefaultAppConfig()
	custom.IdentifiantFormatEleve = "p.nom"
	custom.IdentifiantFormatPersonnel = "nom.prenom"
	custom.RegleDoublons = models.DoublonAnneeSuffixe
	custom.ReglePrenomCompose = models.PrenomComposeRule("troncature")
	custom.GroupesClasseAuto = false
	custom.OUParenteClasses = `OU=Classes "A" & B,DC=school,DC=example`
	custom.OUArchive = "OU=Archive,DC=school,DC=example"
	custom.DelaiSuppressionJours = 45
	custom.DomaineMail = "school.example"
	custom.FormatMail = "{N}.{P}"
	custom.PolitiqueMDPEleve = models.PasswordPolicy{Longueur: 11, CaracteresSpeciaux: true}
	custom.PolitiqueMDPPersonnel = models.PasswordPolicy{Longueur: 16, Majuscules: true, MotDePasseIdentique: true}
	custom.Theme, custom.Langue = "sombre", "en"

	for name, cfg := range map[string]config.AppConfig{"default": config.DefaultAppConfig(), "custom": custom} {
		t.Run(name, func(t *testing.T) {
			s := newTestServer(t)
			if err := config.Save(cfg, s.opts.ConfigPath); err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			s.pageParametres(rec, httptest.NewRequest(http.MethodGet, "/app/parametres", nil), &session{}, nil)

			handlers := map[string]func(http.ResponseWriter, *http.Request){
				"/app/parametres/comptes":       func(w http.ResponseWriter, r *http.Request) { s.parametresComptes(w, r, nil, nil) },
				"/app/parametres/mots_de_passe": func(w http.ResponseWriter, r *http.Request) { s.parametresMotsDePasse(w, r, nil, nil) },
				"/app/parametres/apparence":     func(w http.ResponseWriter, r *http.Request) { s.parametresApparence(w, r, nil, nil) },
			}
			forms := settingsForm.FindAllStringSubmatch(rec.Body.String(), -1)
			if len(forms) != len(handlers) {
				t.Fatalf("%d form(s) found, expected %d", len(forms), len(handlers))
			}
			for _, form := range forms {
				r := httptest.NewRequest(http.MethodPost, form[1], strings.NewReader(submittedValues(t, form[0]).Encode()))
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				w := httptest.NewRecorder()
				handlers[form[1]](w, r)
				if w.Code != http.StatusNoContent {
					t.Fatalf("%s: status %d: %s", form[1], w.Code, w.Body.String())
				}
			}
			got, err := config.Load(s.opts.ConfigPath)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, cfg) {
				t.Errorf("configuration changed:\n got %+v\nwant %+v", got, cfg)
			}
		})
	}
}

// The language and theme cookies win over the configuration: saving the
// Appearance tab must update them, or the choice has no effect.
func TestSettingsAppearanceUpdatesCookies(t *testing.T) {
	s := newTestServer(t)
	r := httptest.NewRequest(http.MethodPost, "/app/parametres/apparence", strings.NewReader("theme=sombre&langue=en"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	s.parametresApparence(w, r, nil, nil)

	got := map[string]string{}
	for _, c := range w.Result().Cookies() {
		got[c.Name] = c.Value
	}
	if got[cookieTheme] != "sombre" || got[cookieLangue] != "en" || w.Header().Get("HX-Refresh") != "true" {
		t.Errorf("cookies %v, HX-Refresh %q", got, w.Header().Get("HX-Refresh"))
	}
}

// The Appearance tab shows the choice in effect, held by the cookies.
func TestSettingsPageShowsCookieChoice(t *testing.T) {
	s := newTestServer(t)
	r := httptest.NewRequest(http.MethodGet, "/app/parametres", nil)
	r.AddCookie(&http.Cookie{Name: cookieTheme, Value: "sombre"})
	r.AddCookie(&http.Cookie{Name: cookieLangue, Value: "en"})
	w := httptest.NewRecorder()
	s.pageParametres(w, r, &session{}, nil)
	for _, want := range []string{`value="sombre" selected`, `value="en" selected`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s missing", want)
		}
	}
}
