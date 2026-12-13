package ui

import (
	"bytes"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/estemobs/EduSync-AD/internal/ad"
	"github.com/estemobs/EduSync-AD/web"
)

// requeteSelection builds a POST request carrying a simulation-table form.
func requeteSelection(t *testing.T, form url.Values) *http.Request {
	t.Helper()
	r := httptest.NewRequest("POST", "/x", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return r
}

func TestLignesSelectionnees(t *testing.T) {
	cas := []struct {
		nom     string
		form    url.Values
		attendu []bool
		erreur  bool
	}{
		{"no marker keeps every row (legacy client)", url.Values{}, []bool{true, true, true}, false},
		{"marker with ticked rows", url.Values{champSelection: {"1"}, champLignes: {"0", "2"}}, []bool{true, false, true}, false},
		{"marker with nothing ticked", url.Values{champSelection: {"1"}}, []bool{false, false, false}, false},
		{"index out of range", url.Values{champSelection: {"1"}, champLignes: {"3"}}, nil, true},
		{"negative index", url.Values{champSelection: {"1"}, champLignes: {"-1"}}, nil, true},
		{"not a number", url.Values{champSelection: {"1"}, champLignes: {"abc"}}, nil, true},
	}
	for _, c := range cas {
		t.Run(c.nom, func(t *testing.T) {
			sel, err := lignesSelectionnees(requeteSelection(t, c.form), 3)
			if c.erreur {
				if err == nil {
					t.Fatalf("expected an error, got %v", sel)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(sel) != len(c.attendu) {
				t.Fatalf("len = %d, want %d", len(sel), len(c.attendu))
			}
			for i := range sel {
				if sel[i] != c.attendu[i] {
					t.Errorf("row %d selected = %v, want %v", i, sel[i], c.attendu[i])
				}
			}
		})
	}
}

func TestFiltrerPlanMigration(t *testing.T) {
	plan := &ad.MigrationPlan{Rows: []ad.MigrationRow{
		{SAMAccountName: "a", SourceOU: "OU=6A", TargetOU: "OU=5A"},
		{SAMAccountName: "b", SourceOU: "OU=6A", TargetOU: "OU=6A"},
		{SAMAccountName: "c", SourceOU: "OU=6B", TargetOU: "OU=5B"},
		{SAMAccountName: "d", Error: "not found"},
	}, Total: 4, WillMove: 2, WillSkip: 1, Errors: []string{"not found"}}

	filtre := filtrerPlanMigration(plan, []bool{false, true, true, false})

	var noms []string
	for _, r := range filtre.Rows {
		noms = append(noms, r.SAMAccountName)
	}
	// Unticked valid rows are dropped; error rows are kept so they are still reported.
	if got := strings.Join(noms, ","); got != "b,c,d" {
		t.Fatalf("rows = %s, want b,c,d", got)
	}
	if filtre.Total != 3 || filtre.WillMove != 1 || filtre.WillSkip != 1 {
		t.Errorf("counters = total %d move %d skip %d, want 3/1/1", filtre.Total, filtre.WillMove, filtre.WillSkip)
	}
	if len(plan.Rows) != 4 {
		t.Error("the stored plan must not be modified")
	}
}

func TestAucuneLigneValideSelectionnee(t *testing.T) {
	erreurs := []string{"", "boom", ""}
	if !aucuneLigneValide(erreurs, []bool{false, true, false}) {
		t.Error("only an error row ticked: nothing to execute")
	}
	if aucuneLigneValide(erreurs, []bool{false, false, true}) {
		t.Error("a valid row is ticked")
	}
}

// TestSimulationCasesDansFormulaireExecution checks that the row checkboxes of
// every simulation table are submitted with the form that runs the next step,
// together with the selection marker, so the server sees what was unticked.
func TestSimulationCasesDansFormulaireExecution(t *testing.T) {
	s := newTestServer(t)
	d := donneesTestCompletes()
	d.Simulation = &SimulationResult{Lignes: []SimulatedUserLine{{Identifiant: "a"}, {Identifiant: "b", Erreur: "x"}}, Total: 2}
	d.SimulationPwd = &PasswordSimResult{Lignes: []PasswordSimLine{{Identifiant: "a"}}, Total: 1}
	d.PlanMigration = &MigrationPlanResult{Lignes: []MigrationPlanLine{{Identifiant: "a"}}, Total: 1}
	d.SimulationMigration = &MigrationSimResult{Lignes: []MigrationSimLine{{Identifiant: "a"}}, Total: 1}

	pages := map[string]string{
		"users_simulate.html":     "execute-form",
		"password_simulate.html":  "pwd-execute-form",
		"migration_plan.html":     "migration-simulate-form",
		"migration_simulate.html": "migration-execute-form",
	}
	for page, formID := range pages {
		rec := httptest.NewRecorder()
		s.rendre(rec, http.StatusOK, page, d)
		html := rec.Body.String()
		cases := regexp.MustCompile(`<input[^>]*name="lignes"[^>]*>`).FindAllString(html, -1)
		if len(cases) == 0 {
			t.Errorf("%s: no row checkbox rendered", page)
			continue
		}
		for _, c := range cases {
			if !strings.Contains(c, `form="`+formID+`"`) {
				t.Errorf("%s: checkbox not bound to #%s: %s", page, formID, c)
			}
		}
		formulaire := regexp.MustCompile(`(?s)<form id="` + formID + `".*?</form>`).FindString(html)
		if !strings.Contains(formulaire, `name="`+champSelection+`"`) {
			t.Errorf("%s: #%s does not carry the selection marker", page, formID)
		}
	}
}

// TestCiblesHTMXRoutees fails when a template calls an hx-* URL that no route
// serves with that method: that is how the simulation checkboxes broke.
func TestCiblesHTMXRoutees(t *testing.T) {
	s := newTestServer(t)
	attr := regexp.MustCompile(`hx-(get|post|put|patch|delete)="([^"]*)"`)
	chemins, err := fs.Glob(web.FS, "templates/*.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, chemin := range chemins {
		brut, _ := fs.ReadFile(web.FS, chemin)
		for _, m := range attr.FindAllSubmatch(brut, -1) {
			methode, cible := strings.ToUpper(string(m[1])), string(m[2])
			if !strings.HasPrefix(cible, "/") {
				continue
			}
			// Template actions inside the URL stand for a path segment or a query.
			cible = regexp.MustCompile(`\{\{[^}]*\}\}`).ReplaceAllString(cible, "x")
			cible, _, _ = strings.Cut(cible, "?")
			req := httptest.NewRequest(methode, cible, bytes.NewReader(nil))
			if _, motif := s.mux.Handler(req); motif == "" {
				t.Errorf("%s: %s %s has no route", chemin, methode, cible)
			}
		}
	}
}
