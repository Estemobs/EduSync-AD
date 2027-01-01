package ui

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/estemobs/EduSync-AD/internal/config"
)

// The list offers ticks, the check offers only what can be deleted.
func TestPlannedDeletionsSteps(t *testing.T) {
	s := newTestServer(t)
	for dn, days := range map[string]int{"CN=Recent,OU=Archive": 30, "CN=<b>,OU=Archive": 60} {
		if err := s.journal.RecordPendingDeletion(dn, "sam-"+dn[3:6], "Name", "s", days); err != nil {
			t.Fatal(err)
		}
	}
	lines, err := s.plannedDeletions(config.AppConfig{DelaiSuppressionJours: 30})
	if err != nil || len(lines) != 2 || lines[0].Ready || lines[1].Ready {
		t.Fatalf("lines = %+v, err %v", lines, err)
	}
	render := func(step string) string {
		rec := httptest.NewRecorder()
		s.rendre(rec, 200, "departs.html", PageData{Langue: "fr", Theme: "clair", Connecte: true, Deletions: lines, DeletionStep: step})
		if out := os.Getenv("RENDER_DIR"); out != "" {
			_ = os.WriteFile(out+"/departs-"+step+".html", rec.Body.Bytes(), 0o600)
		}
		return rec.Body.String()
	}
	list := render("")
	if strings.Count(list, `type="checkbox" name="ids"`) != 2 || strings.Contains(list, "<b>,OU") {
		t.Error("the list must offer a tick per account and escape the names")
	}
	if strings.Contains(render("check"), "/app/departs/pending/execute") {
		t.Error("deletion offered although no account is due")
	}
	lines[0].Ready = true
	if out := render("check"); strings.Count(out, `name="ids"`) != 1 || !strings.Contains(out, "/app/departs/pending/execute") {
		t.Error("only the deletable account must be sent for deletion")
	}
}
