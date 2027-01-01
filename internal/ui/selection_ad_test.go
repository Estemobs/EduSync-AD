package ui

import (
	"bytes"
	"context"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/estemobs/EduSync-AD/internal/models"
	"github.com/go-ldap/ldap/v3"
)

// TestUsersExecuteSkipsUntickedRowsOnRealAD runs import → simulate → execute
// against the Samba test AD (task ad:start, ports 389/636 on localhost) with
// one of two rows unticked, and checks that only the ticked account exists.
func TestUsersExecuteSkipsUntickedRowsOnRealAD(t *testing.T) {
	if os.Getenv("AD_TEST") == "" {
		t.Skip("AD_TEST not set: start the test AD with `task ad:start` (docs/AD_TEST_ENV.md)")
	}
	s := newTestServer(t)
	// The test AD enforces password complexity; the default pupil policy
	// (8 lowercase letters and digits, as in the Python version) does not meet it.
	cfg, _ := config.Load(s.opts.ConfigPath)
	cfg.PolitiqueMDPEleve = models.PasswordPolicy{Longueur: 14, Majuscules: true, Chiffres: true, CaracteresSpeciaux: true}
	if err := config.Save(cfg, s.opts.ConfigPath); err != nil {
		t.Fatal(err)
	}

	w := demander(t, s, "POST", "/login", url.Values{
		"domaine":     {"EDUSYNC.LOCAL"},
		"controleur":  {"127.0.0.1"},
		"utilisateur": {"Administrator"},
		"motdepasse":  {"TestPass123"}, "verify_cert": {"0"},
	}, nil)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("login: code %d: %.300s", w.Code, w.Body.String())
	}
	var cookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == cookieSession {
			cookie = c
		}
	}
	envoyer := func(r *http.Request) *httptest.ResponseRecorder {
		r.AddCookie(cookie)
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, r)
		return rec
	}

	// Unique names so the test can run more than once against the same AD.
	suffixe := fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000)
	csvData := "prenom;nom;ou;classe\n" +
		"Kept;Selection" + suffixe + ";OU=Eleves,DC=EDUSYNC,DC=LOCAL;\n" +
		"Dropped;Selection" + suffixe + ";OU=Eleves,DC=EDUSYNC,DC=LOCAL;\n"
	var corps bytes.Buffer
	mw := multipart.NewWriter(&corps)
	fw, _ := mw.CreateFormFile("csv_file", "eleves.csv")
	_, _ = fw.Write([]byte(csvData))
	_ = mw.Close()
	req := httptest.NewRequest("POST", "/app/users/import", &corps)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if rec := envoyer(req); rec.Code != http.StatusOK {
		t.Fatalf("import: code %d: %.300s", rec.Code, rec.Body.String())
	}

	sid := cookie.Value
	s.mu.Lock()
	sim := s.sessions[sid].DerniereSimulation
	s.mu.Unlock()
	if len(sim) != 2 || sim[0].Erreur != "" || sim[1].Erreur != "" {
		t.Fatalf("simulation: want 2 valid rows, got %+v", sim)
	}
	garde, ecarte := sim[0].Identifiant, sim[1].Identifiant

	// Only row 0 stays ticked.
	form := url.Values{"forcer_mdp": {"0"}, "skip_ad": {"0"}, champSelection: {"1"}, champLignes: {"0"}}
	req = httptest.NewRequest("POST", "/app/users/execute", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if rec := envoyer(req); rec.Code != http.StatusOK {
		t.Fatalf("execute: code %d: %.300s", rec.Code, rec.Body.String())
	}

	s.mu.Lock()
	sess := s.sessions[sid]
	s.mu.Unlock()
	pool, err := s.getPool(sess)
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	existe := func(sam string) bool {
		conn, err := pool.Get(context.Background())
		if err != nil {
			t.Fatalf("connection: %v", err)
		}
		defer pool.Put(conn)
		res, err := conn.Search(ldap.NewSearchRequest("DC=EDUSYNC,DC=LOCAL", ldap.ScopeWholeSubtree,
			ldap.NeverDerefAliases, 0, 0, false, "(sAMAccountName="+ldap.EscapeFilter(sam)+")",
			[]string{"sAMAccountName"}, nil))
		if err != nil {
			t.Fatalf("search %s: %v", sam, err)
		}
		return len(res.Entries) > 0
	}
	if !existe(garde) {
		t.Errorf("ticked account %s was not created", garde)
	}
	if existe(ecarte) {
		t.Errorf("unticked account %s was created anyway", ecarte)
	}
}
