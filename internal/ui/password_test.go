package ui

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The CSV form is multipart: its "mode" field must be read, so that a CSV
// without any row is refused for that reason and not for an unknown mode.
func TestPasswordSimulateReadsMultipartMode(t *testing.T) {
	s := newTestServer(t)

	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if err := form.WriteField("mode", "csv"); err != nil {
		t.Fatal(err)
	}
	file, err := form.CreateFormFile("csv_file", "accounts.csv")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("identifiant\n")); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/app/password/simulate", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	rec := httptest.NewRecorder()
	s.passwordSimulate(rec, req, &session{}, nil)

	if want := Tr(s.langue(req), "erreur.csv_vide"); !strings.Contains(rec.Body.String(), want) {
		t.Errorf("code %d, body %q, want %q", rec.Code, rec.Body.String(), want)
	}
}
