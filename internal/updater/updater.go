// Package updater implémente la vérification et l'installation des mises à
// jour depuis les releases GitHub.
//
// Chaque opération suit le pattern : vérifier → télécharger → vérifier
// l'intégrité (SHA-256) → préparer l'installation → relancer. Le lancement
// effectif (finalize) n'est déclenché qu'après confirmation explicite de
// l'utilisateur, jamais pendant le téléchargement en arrière-plan.
package updater

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// assetAPI décrit un artefact d'une release GitHub.
type assetAPI struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

// releaseAPI décrit une release dans la réponse de l'API GitHub releases.
type releaseAPI struct {
	TagName    string     `json:"tag_name"`
	Prerelease bool       `json:"prerelease"`
	Body       string     `json:"body"`
	Assets     []assetAPI `json:"assets"`
}

// UpdateInfo décrit une mise à jour disponible.
type UpdateInfo struct {
	Version      string // ex: "v0.1.0-alpha.2"
	Current      string // version courante
	DownloadURL  string // URL de l'artefact pour la plateforme courante
	ChecksumURL  string // URL du fichier .sha256 associé
	ReleaseNotes string // notes de version (markdown)
}

// checkForUpdateImpl permet de simuler l'OS dans les tests.
// Par défaut retourne runtime.GOOS.
var checkForUpdateOS = func() string { return runtime.GOOS }

// cacheDirFunc permet de simuler le dossier de cache dans les tests.
// Par défaut retourne le dossier utilisateur standard.
var cacheDirFunc = func() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "EduSyncAD", "updates"), nil
}

// CheckForUpdate interroge l'API GitHub releases (liste) et retourne les
// infos de mise à jour si une version Go plus récente existe.
//
// It returns (nil, nil) when the application is up to date, and an error when
// the releases could not be read, so that the UI never claims "up to date"
// without knowing.
func CheckForUpdate(ctx context.Context, apiURL, currentVersion string) (*UpdateInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "EduSync-AD-Updater")
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("updater: release list: HTTP %d", resp.StatusCode)
	}

	var releases []releaseAPI
	if err := json.NewDecoder(resp.Body).Decode(&releases); err != nil {
		return nil, fmt.Errorf("updater: release list: %w", err)
	}

	release := newestRelease(releases, currentVersion)
	if release == nil {
		return nil, nil
	}

	dl, cs := selectionnerArtefact(release.Assets, checkForUpdateOS())

	return &UpdateInfo{
		Version:      release.TagName,
		Current:      currentVersion,
		DownloadURL:  dl,
		ChecksumURL:  cs,
		ReleaseNotes: release.Body,
	}, nil
}

// newestRelease returns the highest Go release above current, or nil.
// Prereleases are only offered to users who already run one.
func newestRelease(releases []releaseAPI, current string) *releaseAPI {
	var best *releaseAPI
	floor := current
	for i := range releases {
		rel := &releases[i]
		if !isGoRelease(rel.Assets) || (rel.Prerelease && prerelease(current) == "") {
			continue
		}
		if versionSuperieure(rel.TagName, floor) {
			best, floor = rel, rel.TagName
		}
	}
	return best
}

// isGoRelease tells Go releases from those of the retired Python version,
// which share the repository and the Windows installer name. Tags are not
// enough: v0.2.0 to v0.22.0 were Python builds too. Only the Go workflow
// publishes a Linux tarball.
func isGoRelease(assets []assetAPI) bool {
	for _, a := range assets {
		if strings.HasPrefix(a.Name, "edusync-ad-linux-") {
			return true
		}
	}
	return false
}

// selectionnerArtefact choisit l'artefact de téléchargement et son checksum
// selon le système d'exploitation.
func selectionnerArtefact(assets []assetAPI, goos string) (downloadURL, checksumURL string) {
	suffixes, ok := map[string][]string{
		"windows": {"EduSyncAD-Setup.exe", "EduSyncAD-Setup.exe.sha256"},
		"linux":   {"edusync-ad-linux-" + runtime.GOARCH + ".tar.gz", "edusync-ad-linux-" + runtime.GOARCH + ".tar.gz.sha256"},
	}[goos]
	if !ok || len(suffixes) != 2 {
		return "", ""
	}
	for _, a := range assets {
		if a.Name == suffixes[0] {
			downloadURL = a.BrowserDownloadURL
		}
		if a.Name == suffixes[1] {
			checksumURL = a.BrowserDownloadURL
		}
		if downloadURL != "" && checksumURL != "" {
			break
		}
	}
	return downloadURL, checksumURL
}

// Download fetches the package into the cache folder and checks its SHA-256.
// A missing, unreachable or different checksum is an error: nothing that could
// not be verified is ever installed.
//
// The returned finalize function starts the installer (Windows) or replaces the
// running binary (Linux). Call it only once the user has asked for the install.
func Download(ctx context.Context, downloadURL, checksumURL string) (finalize func() error, err error) {
	if downloadURL == "" || checksumURL == "" {
		return nil, errors.New("updater: no package or checksum for this system")
	}

	expected, err := fetchChecksum(ctx, checksumURL)
	if err != nil {
		return nil, err
	}

	cacheDir, err := cacheDirFunc()
	if err != nil {
		return nil, fmt.Errorf("updater: cache folder: %w", err)
	}
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return nil, fmt.Errorf("updater: cache folder: %w", err)
	}
	updateDir, err := os.MkdirTemp(cacheDir, "edusync_update_*")
	if err != nil {
		return nil, fmt.Errorf("updater: update folder: %w", err)
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(updateDir)
		}
	}()

	pkg := filepath.Join(updateDir, path.Base(downloadURL))
	if err := fetchFile(ctx, downloadURL, pkg); err != nil {
		return nil, err
	}
	actual, err := sha256OfFile(pkg)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(actual, expected) {
		return nil, errors.New("updater: the SHA-256 checksum does not match")
	}

	return func() error { return finaliserInstallation(updateDir, pkg) }, nil
}

// get sends a GET request and returns the body of a 200 response.
func get(ctx context.Context, url string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "EduSync-AD-Updater")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("updater: download: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("updater: download: HTTP %d", resp.StatusCode)
	}
	return resp.Body, nil
}

func fetchFile(ctx context.Context, url, dest string) error {
	body, err := get(ctx, url)
	if err != nil {
		return err
	}
	defer body.Close()
	return writeFile(dest, body, 0o600)
}

// fetchChecksum reads a checksum file, either "hash" or "hash  name".
func fetchChecksum(ctx context.Context, url string) (string, error) {
	body, err := get(ctx, url)
	if err != nil {
		return "", err
	}
	defer body.Close()
	content, err := io.ReadAll(io.LimitReader(body, 4096))
	if err != nil {
		return "", fmt.Errorf("updater: checksum: %w", err)
	}
	fields := strings.Fields(string(content))
	if len(fields) == 0 {
		return "", errors.New("updater: empty checksum file")
	}
	return fields[0], nil
}

// writeFile copies src into a new file and reports close errors too.
func writeFile(dest string, src io.Reader, mode os.FileMode) error {
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, src); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func sha256OfFile(name string) (string, error) {
	f, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func finaliserInstallation(updateDir, pkg string) error {
	switch runtime.GOOS {
	case "windows":
		return finaliserWindows(updateDir, pkg)
	case "linux":
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		if err := replaceBinary(pkg, exe); err != nil {
			return err
		}
		return os.RemoveAll(updateDir)
	default:
		return fmt.Errorf("updater: finalisation non supportée sur %s", runtime.GOOS)
	}
}

func finaliserWindows(updateDir, installeur string) error {
	bat := filepath.Join(updateDir, "run_installer.bat")
	contenu := fmt.Sprintf(
		"@echo off\ntimeout /t 2 /nobreak > nul\n\"%s\" /VERYSILENT /NORESTART /SUPPRESSMSGBOXES\nrmdir /S /Q \"%s\"\n",
		installeur, updateDir,
	)
	if err := os.WriteFile(bat, []byte(contenu), 0o600); err != nil {
		return err
	}
	cmd := exec.Command("cmd.exe", "/c", bat)
	return cmd.Start()
}

// linuxBinary is the name of the application inside the release tarball.
const linuxBinary = "edusync-ad"

// replaceBinary puts the application found in the tarball in place of exe. The
// new file is written next to exe first: a rename is atomic only within one
// file system, and Linux allows it on a running binary.
func replaceBinary(tarball, exe string) error {
	f, err := os.Open(tarball)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("updater: package: %w", err)
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return fmt.Errorf("updater: %s not found in the package", linuxBinary)
		}
		if err != nil {
			return fmt.Errorf("updater: package: %w", err)
		}
		if h.Typeflag == tar.TypeReg && path.Clean(h.Name) == linuxBinary {
			break
		}
	}

	// A unique name: two installs at once must not write into the same file.
	out, err := os.CreateTemp(filepath.Dir(exe), filepath.Base(exe)+".new-*")
	if err != nil {
		return fmt.Errorf("updater: writing the new version: %w", err)
	}
	tmp := out.Name()
	_ = out.Close()
	defer os.Remove(tmp) // no-op once renamed
	if err := writeFile(tmp, tr, 0o755); err != nil {
		return fmt.Errorf("updater: writing the new version: %w", err)
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return fmt.Errorf("updater: writing the new version: %w", err)
	}
	if err := os.Rename(tmp, exe); err != nil {
		return fmt.Errorf("updater: replacing the application: %w", err)
	}
	return nil
}

// parseVersion extrait Maj.Minor.Patch d'une version "vX.Y-Z...".
// Retourne ok=false si la version n'est pas parsable.
func parseVersion(v string) (maj, min, patch int, ok bool) {
	v = strings.TrimPrefix(v, "v")
	v = strings.SplitN(v, "-", 2)[0] // ôte le suffixe -alpha.1 etc.
	parts := strings.Split(v, ".")
	if len(parts) < 3 {
		return 0, 0, 0, false
	}
	fmt.Sscanf(parts[0], "%d", &maj)
	fmt.Sscanf(parts[1], "%d", &min)
	fmt.Sscanf(parts[2], "%d", &patch)
	return maj, min, patch, true
}

// versionSuperieure retourne vrai si a est strictement supérieur à b.
func versionSuperieure(a, b string) bool {
	ma, mi, pa, oka := parseVersion(a)
	mb, mi2, pb, okb := parseVersion(b)
	if !oka || !okb {
		return false
	}
	if ma != mb {
		return ma > mb
	}
	if mi != mi2 {
		return mi > mi2
	}
	if pa != pb {
		return pa > pb
	}
	return prereleaseAbove(prerelease(a), prerelease(b))
}

// prerelease returns the part after the first dash ("alpha.6"), or "".
func prerelease(v string) string {
	_, suffix, _ := strings.Cut(v, "-")
	return suffix
}

// prereleaseAbove compares two suffixes: a stable version (no suffix) is above
// any prerelease, and numbers compare as numbers (alpha.10 > alpha.9).
func prereleaseAbove(a, b string) bool {
	if a == "" || b == "" {
		return a == "" && b != ""
	}
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) && i < len(bs); i++ {
		if as[i] == bs[i] {
			continue
		}
		na, errA := strconv.Atoi(as[i])
		nb, errB := strconv.Atoi(bs[i])
		if errA == nil && errB == nil {
			return na > nb
		}
		return as[i] > bs[i]
	}
	return len(as) > len(bs)
}
