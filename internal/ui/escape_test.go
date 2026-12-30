package ui

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/estemobs/EduSync-AD/internal/ad"
)

const markup = `CN=<img src=x onerror=alert(1)>`

// Names read from the directory and server errors are text, never markup.
func TestErrorMessagesAreEscaped(t *testing.T) {
	w := httptest.NewRecorder()
	(&Server{}).erreur(w, markup)
	if body := w.Body.String(); strings.Contains(body, "<img") || !strings.Contains(body, "&lt;img") {
		t.Errorf("markup not escaped: %s", body)
	}
}

func TestResultFragmentsAreEscaped(t *testing.T) {
	s := &Server{}
	w := httptest.NewRecorder()
	s.rendreDepartResultat(w, "fr", &ad.DepartResult{SAMAccountName: markup, DisplayName: markup, Mode: markup, Detail: markup})
	s.profilsResultatFragment(w, "fr", &ad.ProfileResult{SAMAccountName: markup, Type: markup, CheminResolve: markup, Detaille: markup})
	s.logonHoursResultatFragment(w, "fr", &ad.LogonHoursResult{UserDN: markup, Detaille: markup})
	s.homeDirsResultatFragment(w, "fr", &ad.HomeDirResult{UserDN: markup, SAMAccountName: markup, Type: markup, Chemin: markup, LettreLecteur: markup, Detaille: markup})
	s.photosResultatFragment(w, "fr", &ad.PhotoResult{UserDN: markup, Type: markup, Chemin: markup, Detaille: markup})
	if body := w.Body.String(); strings.Contains(body, "<img") {
		t.Errorf("markup not escaped: %s", body)
	}
}
