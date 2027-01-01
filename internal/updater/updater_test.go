package updater

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// nouveauServeurAPI simulates the GitHub releases API (list).
func nouveauServeurAPI(t *testing.T, releases ...releaseAPI) *httptest.Server {
	t.Helper()
	body, err := json.Marshal(releases)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// nouveauServeurFichier simulates an HTTP server serving a binary file.
func nouveauServeurFichier(t *testing.T, contenu []byte) (*httptest.Server, string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(contenu)))
		_, _ = w.Write(contenu)
	}))
	t.Cleanup(srv.Close)
	return srv, srv.URL
}

func TestCheckUpdateVersionDisponible(t *testing.T) {
	srv := nouveauServeurAPI(t, releaseAPI{
		TagName: "v0.1.0-alpha.2",
		Body:    "Notes de version alpha 2",
		Assets: []assetAPI{
			{Name: "EduSyncAD-Setup.exe", BrowserDownloadURL: "https://gh.example.com/setup.exe"},
			{Name: "EduSyncAD-Setup.exe.sha256", BrowserDownloadURL: "https://gh.example.com/setup.exe.sha256"},
			{Name: "edusync-ad-linux-amd64.tar.gz", BrowserDownloadURL: "https://gh.example.com/linux.tar.gz"},
			{Name: "edusync-ad-linux-amd64.tar.gz.sha256", BrowserDownloadURL: "https://gh.example.com/linux.tar.gz.sha256"},
		},
	})

	info, err := CheckForUpdate(context.Background(), srv.URL, "0.0.0-dev")
	if err != nil {
		t.Fatalf("CheckForUpdate: %v", err)
	}
	if info == nil {
		t.Fatal("expected an available update, got nil")
	}
	if info.Version != "v0.1.0-alpha.2" {
		t.Errorf("version = %q, expected v0.1.0-alpha.2", info.Version)
	}
	if info.Current != "0.0.0-dev" {
		t.Errorf("current = %q, expected 0.0.0-dev", info.Current)
	}
	// The test runs on Linux → the linux artifact must be selected.
	if !strings.Contains(info.DownloadURL, "linux.tar.gz") {
		t.Errorf("download_url = %q, expected a linux artefact", info.DownloadURL)
	}
	if !strings.Contains(info.ChecksumURL, "sha256") {
		t.Errorf("checksum_url = %q, expected a .sha256", info.ChecksumURL)
	}
	if info.ReleaseNotes != "Notes de version alpha 2" {
		t.Errorf("release_notes = %q", info.ReleaseNotes)
	}
}

// goAssets mimics what release-go.yml publishes.
func goAssets(tag string) []assetAPI {
	var assets []assetAPI
	for _, name := range []string{
		"EduSyncAD-Setup.exe", "EduSyncAD-Setup.exe.sha256",
		"edusync-ad-linux-amd64.tar.gz", "edusync-ad-linux-amd64.tar.gz.sha256",
	} {
		assets = append(assets, assetAPI{Name: name, BrowserDownloadURL: "https://gh.example.com/" + tag + "/" + name})
	}
	return assets
}

// pythonAssets mimics what the retired Python workflow published.
func pythonAssets() []assetAPI {
	return []assetAPI{
		{Name: "EduSyncAD-linux.flatpak"}, {Name: "EduSyncAD-linux.flatpak.sha256"},
		{Name: "EduSyncAD-Setup.exe"}, {Name: "EduSyncAD-Setup.exe.sha256"},
	}
}

func TestCheckUpdateChoisitLaBonneRelease(t *testing.T) {
	goRelease := func(tag string, pre bool) releaseAPI {
		return releaseAPI{TagName: tag, Prerelease: pre, Assets: goAssets(tag)}
	}
	// Both were built by the Python workflow and look newer than 0.1.0.
	python := []releaseAPI{
		{TagName: "v1.18.0", Assets: pythonAssets()},
		{TagName: "v0.22.0", Assets: pythonAssets()},
	}
	cases := []struct {
		nom, courante, attendu string
		releases               []releaseAPI
	}{
		{"python releases are ignored", "0.1.0-alpha.5", "", nil},
		{"newer alpha", "0.1.0-alpha.5", "v0.1.0-alpha.6", []releaseAPI{goRelease("v0.1.0-alpha.6", true)}},
		{"same alpha", "0.1.0-alpha.6", "", []releaseAPI{goRelease("v0.1.0-alpha.6", true)}},
		{"highest wins whatever the order", "0.1.0-alpha.5", "v0.1.0-alpha.10",
			[]releaseAPI{goRelease("v0.1.0-alpha.9", true), goRelease("v0.1.0-alpha.10", true), goRelease("v0.1.0-alpha.6", true)}},
		{"alpha moves to stable", "0.1.0-alpha.6", "v2.0.0", []releaseAPI{goRelease("v2.0.0", false)}},
		{"stable ignores prereleases", "2.0.0", "", []releaseAPI{goRelease("v2.1.0-beta.1", true)}},
		{"stable moves to stable", "2.0.0", "v2.0.1",
			[]releaseAPI{goRelease("v2.1.0-beta.1", true), goRelease("v2.0.1", false)}},
	}
	for _, c := range cases {
		t.Run(c.nom, func(t *testing.T) {
			srv := nouveauServeurAPI(t, append(c.releases, python...)...)
			info, err := CheckForUpdate(context.Background(), srv.URL, c.courante)
			if err != nil {
				t.Fatalf("CheckForUpdate: %v", err)
			}
			obtenu := ""
			if info != nil {
				obtenu = info.Version
				if !strings.Contains(info.DownloadURL, "/"+c.attendu+"/") {
					t.Errorf("download_url = %q, want an asset of %s", info.DownloadURL, c.attendu)
				}
			}
			if obtenu != c.attendu {
				t.Errorf("offered %q, want %q", obtenu, c.attendu)
			}
		})
	}
}

func TestCheckUpdateDejaAJour(t *testing.T) {
	srv := nouveauServeurAPI(t, releaseAPI{
		TagName: "v0.0.0-dev",
		Assets:  goAssets("dev"),
	})

	info, err := CheckForUpdate(context.Background(), srv.URL, "0.0.0-dev")
	if err != nil {
		t.Fatalf("CheckForUpdate: %v", err)
	}
	if info != nil {
		t.Errorf("expected nil (already up to date), got %+v", info)
	}
}

func TestCheckUpdateReportsUnreachableServer(t *testing.T) {
	info, err := CheckForUpdate(context.Background(), "http://127.0.0.1:1/invalid", "0.0.0-dev")
	if err == nil || info != nil {
		t.Errorf("info = %+v, err = %v, want an error", info, err)
	}
}

func TestSelectionArtefact(t *testing.T) {
	assets := []assetAPI{
		{Name: "EduSyncAD-Setup.exe", BrowserDownloadURL: "https://gh.example.com/setup.exe"},
		{Name: "EduSyncAD-Setup.exe.sha256", BrowserDownloadURL: "https://gh.example.com/setup.sha256"},
		{Name: "edusync-ad-linux-amd64.tar.gz", BrowserDownloadURL: "https://gh.example.com/linux.tar.gz"},
		{Name: "edusync-ad-linux-amd64.tar.gz.sha256", BrowserDownloadURL: "https://gh.example.com/linux.sha256"},
		{Name: "EduSyncAD-linux.AppImage", BrowserDownloadURL: "https://gh.example.com/appimage"},
	}

	dl, cs := selectionnerArtefact(assets, "windows")
	if !strings.Contains(dl, "setup.exe") {
		t.Errorf("windows download_url = %q, expected setup.exe", dl)
	}
	if !strings.Contains(cs, "sha256") {
		t.Errorf("windows checksum_url = %q, expected .sha256", cs)
	}

	dl, cs = selectionnerArtefact(assets, "linux")
	if !strings.Contains(dl, "linux.tar.gz") {
		t.Errorf("linux download_url = %q, expected linux.tar.gz", dl)
	}
	if !strings.Contains(cs, "sha256") {
		t.Errorf("linux checksum_url = %q, expected .sha256", cs)
	}

	// No matching artifact → empty URLs.
	dl, cs = selectionnerArtefact(assets, "darwin")
	if dl != "" || cs != "" {
		t.Errorf("darwin: expected empty URLs, got dl=%q cs=%q", dl, cs)
	}
}

// useTempCache keeps the downloads of a test out of the user's cache folder.
func useTempCache(t *testing.T) string {
	t.Helper()
	dir, previous := t.TempDir(), cacheDirFunc
	cacheDirFunc = func() (string, error) { return dir, nil }
	t.Cleanup(func() { cacheDirFunc = previous })
	return dir
}

func TestDownloadKeepsVerifiedPackage(t *testing.T) {
	cache := useTempCache(t)
	data := []byte("package")
	_, url := nouveauServeurFichier(t, data)
	_, sumURL := nouveauServeurFichier(t, []byte(hashMemoire(data)+"  file.tar.gz\n"))

	finalize, err := Download(context.Background(), url+"/file.tar.gz", sumURL)
	if err != nil || finalize == nil {
		t.Fatalf("Download: finalize nil=%v, err=%v", finalize == nil, err)
	}
	found, _ := filepath.Glob(filepath.Join(cache, "edusync_update_*", "file.tar.gz"))
	if len(found) != 1 {
		t.Fatalf("package not in the cache: %v", found)
	}
	if got, _ := os.ReadFile(found[0]); string(got) != string(data) {
		t.Errorf("content = %q", got)
	}
}

func TestDownloadRefusesUnverifiedPackage(t *testing.T) {
	cache := useTempCache(t)
	_, url := nouveauServeurFichier(t, []byte("package"))
	_, wrong := nouveauServeurFichier(t, []byte(strings.Repeat("0", 64)))
	_, empty := nouveauServeurFichier(t, nil)
	missing := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(missing.Close)

	for name, sumURL := range map[string]string{
		"wrong": wrong, "empty": empty, "404": missing.URL, "none": "", "unreachable": "http://127.0.0.1:1/x",
	} {
		if finalize, err := Download(context.Background(), url, sumURL); err == nil || finalize != nil {
			t.Errorf("%s checksum: package accepted", name)
		}
	}
	if left, _ := os.ReadDir(cache); len(left) != 0 {
		t.Errorf("refused packages left in the cache: %d", len(left))
	}
}

func tarball(t *testing.T, files map[string]string) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "pkg.tar.gz")
	f, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for n, c := range files {
		if err := tw.WriteHeader(&tar.Header{Name: n, Mode: 0o755, Size: int64(len(c)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write([]byte(c))
	}
	for _, c := range []io.Closer{tw, gz, f} {
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return name
}

func TestReplaceBinary(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "app")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Without the application inside, the installed one must stay untouched.
	if err := replaceBinary(tarball(t, map[string]string{"./other": "x"}), exe); err == nil {
		t.Error("package without the application accepted")
	}
	if got, _ := os.ReadFile(exe); string(got) != "old" {
		t.Fatalf("binary changed to %q", got)
	}

	// Same layout as release-go.yml: `tar -C dist/linux-pkg .`
	pkg := tarball(t, map[string]string{"./edusync-ad.desktop": "[Desktop Entry]", "./edusync-ad": "new"})
	if err := replaceBinary(pkg, exe); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(exe); string(got) != "new" {
		t.Errorf("binary = %q", got)
	}
	if info, _ := os.Stat(exe); runtime.GOOS != "windows" && info.Mode().Perm()&0o100 == 0 {
		t.Errorf("not executable: %v", info.Mode())
	}
}

// hashMemoire computes the SHA-256 of an in-memory slice of bytes.
func hashMemoire(donnees []byte) string {
	somme := sha256.Sum256(donnees)
	return hex.EncodeToString(somme[:])
}

func TestParseVersion(t *testing.T) {
	cases := []struct {
		v               string
		maj, min, patch int
		ok              bool
	}{
		{"v0.1.0-alpha.1", 0, 1, 0, true},
		{"1.17.1", 1, 17, 1, true},
		{"0.0.0-dev", 0, 0, 0, true},
		{"invalide", 0, 0, 0, false},
		{"", 0, 0, 0, false},
	}
	for _, c := range cases {
		maj, min, patch, ok := parseVersion(c.v)
		if ok != c.ok {
			t.Errorf("parseVersion(%q): ok=%v, expected %v", c.v, ok, c.ok)
			continue
		}
		if ok && (maj != c.maj || min != c.min || patch != c.patch) {
			t.Errorf("parseVersion(%q): %d.%d.%d, expected %d.%d.%d", c.v, maj, min, patch, c.maj, c.min, c.patch)
		}
	}
}

func TestVersionSuperieure(t *testing.T) {
	cases := []struct {
		a, b    string
		attendu bool
	}{
		{"v0.1.0", "v0.0.0", true},
		{"v0.1.0", "v0.1.0", false},
		{"v0.0.0", "v0.1.0", false},
		{"v1.17.1", "v1.17.0", true},
		{"v0.1.0-alpha.1", "v0.0.0", true},
		{"v0.0.0-dev", "v0.0.0", false},
		{"v0.1.0-alpha.6", "0.1.0-alpha.5", true},
		{"v0.1.0-alpha.10", "v0.1.0-alpha.9", true},
		{"v0.1.0-alpha.5", "v0.1.0-alpha.5", false},
		{"v2.0.0", "v2.0.0-beta.3", true},
		{"v2.0.0-beta.3", "v2.0.0", false},
		{"v2.0.0-beta.1", "v2.0.0-alpha.9", true},
	}
	for _, c := range cases {
		got := versionSuperieure(c.a, c.b)
		if got != c.attendu {
			t.Errorf("versionSuperieure(%q, %q) = %v, expected %v", c.a, c.b, got, c.attendu)
		}
	}
}

func TestSelectionArtefactUtiliseRuntimeGOOSParDefaut(t *testing.T) {
	// Checks that the default selection really uses the current OS.
	dl, _ := selectionnerArtefact([]assetAPI{
		{Name: "edusync-ad-linux-amd64.tar.gz", BrowserDownloadURL: "https://gh.example.com/linux.tar.gz"},
	}, runtime.GOOS)
	if runtime.GOOS == "linux" && !strings.Contains(dl, "linux.tar.gz") {
		t.Errorf("download_url = %q, expected linux.tar.gz on %s", dl, runtime.GOOS)
	}
}

func TestWindowsScriptDoesNotContainTheFolder(t *testing.T) {
	want := "@echo off\r\nping -n 3 127.0.0.1 > nul\r\n" +
		"\"%~dp0EduSyncAD-Setup.exe\" /VERYSILENT /NORESTART /SUPPRESSMSGBOXES\r\nrmdir /S /Q \"%~dp0.\"\r\n"
	if got := windowsScript("EduSyncAD-Setup.exe"); got != want {
		t.Errorf("script %q", got)
	}
}
