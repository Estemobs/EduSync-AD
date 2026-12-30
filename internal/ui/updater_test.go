package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"strings"
	"testing"
)

// fakeReleases serves one Go release whose files are missing, and records the
// paths requested.
func fakeReleases(t *testing.T, tag string) (*httptest.Server, *[]string) {
	t.Helper()
	var paths []string
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.URL.Path != "/releases" {
			http.NotFound(w, r)
			return
		}
		var assets []map[string]string
		for _, n := range []string{"edusync-ad-linux-" + runtime.GOARCH + ".tar.gz", "EduSyncAD-Setup.exe"} {
			for _, f := range []string{n, n + ".sha256"} {
				assets = append(assets, map[string]string{"name": f, "browser_download_url": srv.URL + "/" + f})
			}
		}
		_ = json.NewEncoder(w).Encode([]map[string]any{{"tag_name": tag, "body": "<b>notes</b>", "assets": assets}})
	}))
	t.Cleanup(srv.Close)
	return srv, &paths
}

func updaterPage(s *Server) string {
	rec := httptest.NewRecorder()
	s.pageUpdaterCheck(rec, httptest.NewRequest("GET", "/app/updater/check", nil), &session{}, nil)
	return rec.Body.String()
}

func TestUpdaterPage(t *testing.T) {
	s := newTestServer(t)
	s.opts.Version = "2.0.0"

	srv, _ := fakeReleases(t, "v2.0.1")
	s.opts.UpdaterAPIURL = srv.URL + "/releases"
	page := updaterPage(s)
	for _, want := range []string{"v2.0.1", `hx-post="/app/updater/install"`, "&lt;b&gt;notes"} {
		if !strings.Contains(page, want) {
			t.Errorf("update available: %q missing", want)
		}
	}

	srv, _ = fakeReleases(t, "v2.0.0")
	s.opts.UpdaterAPIURL = srv.URL + "/releases"
	if page := updaterPage(s); !strings.Contains(page, Tr("fr", "updater.a_jour")) || strings.Contains(page, "/app/updater/install") {
		t.Error("up to date: wrong page")
	}

	s.opts.UpdaterAPIURL = "http://127.0.0.1:1/releases"
	if page := updaterPage(s); !strings.Contains(page, Tr("fr", "updater.verification_impossible")) {
		t.Error("offline: the page must say the check failed")
	}
}

// The package comes from the release found by the server, never from the form.
func TestUpdaterInstallIgnoresFormURL(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	s := newTestServer(t)
	s.opts.Version = "2.0.0"
	srv, paths := fakeReleases(t, "v2.0.1")
	s.opts.UpdaterAPIURL = srv.URL + "/releases"

	form := url.Values{"download_url": {srv.URL + "/evil"}, "checksum_url": {srv.URL + "/evil.sha256"}}
	req := httptest.NewRequest("POST", "/app/updater/install", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	s.pageUpdaterInstall(rec, req, &session{}, nil)

	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("missing checksum: code %d", rec.Code)
	}
	if got := strings.Join(*paths, " "); strings.Contains(got, "evil") || !strings.Contains(got, ".sha256") {
		t.Errorf("requested: %s", got)
	}
}
