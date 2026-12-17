package ui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// An empty settings form must be refused, not saved over the configuration.
func TestParametresComptesRefusesEmptyForm(t *testing.T) {
	s := newTestServer(t)
	r := httptest.NewRequest(http.MethodPost, "/app/parametres/comptes", strings.NewReader(""))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	s.parametresComptes(rec, r, nil, nil)
	if rec.Code == http.StatusNoContent {
		t.Fatal("empty form was saved")
	}
}
