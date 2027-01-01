package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestPermissionsStandards checks that the list of permissions matches
// `STANDARD_PERMISSIONS` on the Python side exactly.
func TestPermissionsStandards(t *testing.T) {
	attendues := [][2]string{
		{"*", "Full access (API admin)"},
		{"users:read", "List/view users"},
		{"users:write", "Create/edit/delete users"},
		{"users:password", "Reset passwords"},
		{"groups:read", "List/view groups"},
		{"groups:write", "Create/edit/delete groups"},
		{"ous:read", "List/view OUs"},
		{"ous:write", "Create/edit/delete OUs"},
		{"audit:read", "View the audit log"},
		{"config:read", "Read the configuration"},
		{"config:write", "Edit the configuration"},
		{"portal:read", "View the self-service portal"},
		{"portal:write", "Manage the portal (start/stop, approve requests)"},
		{"webhooks:read", "List webhooks"},
		{"webhooks:write", "Create/edit/delete webhooks"},
	}
	if len(PermissionsStandards) != len(attendues) {
		t.Fatalf("permissions = %d, expected %d", len(PermissionsStandards), len(attendues))
	}
	for index, attendue := range attendues {
		if PermissionsStandards[index].Code != attendue[0] ||
			PermissionsStandards[index].Libelle != attendue[1] {
			t.Errorf("permission %d = %+v, expected %v",
				index, PermissionsStandards[index], attendue)
		}
	}
}

// TestMagasinClesCycleDeVie covers creation, validation, revocation and
// deletion, as well as the file format (Python keys).
func TestMagasinClesCycleDeVie(t *testing.T) {
	chemin := filepath.Join(t.TempDir(), NomFichierCles)
	magasin, err := OuvrirMagasinCles(chemin)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	moment := time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)

	cle, info, err := magasin.Creer("Poste admin", []string{"users:read", "inexistante"}, 0, moment)
	if err != nil {
		t.Fatalf("creation: %v", err)
	}
	if !strings.HasPrefix(cle, "edusync_") || len(cle) != len(PrefixeCle)+32 {
		t.Fatalf("key = %q (%d characters)", cle, len(cle))
	}
	if info.Prefixe != cle[:12] || info.ID[:3] != "ak_" || len(info.ID) != 15 {
		t.Fatalf("metadata = %+v", info)
	}
	if info.Empreinte == cle || len(info.Empreinte) != 64 {
		t.Fatalf("empreinte = %q", info.Empreinte)
	}
	if len(info.Permissions) != 1 || info.Permissions[0] != "users:read" {
		t.Errorf("permissions = %v", info.Permissions)
	}
	if info.CreeLe != "2026-10-17T12:00:00+00:00" || info.ExpireLe != nil || !info.Active {
		t.Errorf("info = %+v", info)
	}

	// The file never holds the key in clear text.
	contenu, err := os.ReadFile(chemin)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if strings.Contains(string(contenu), cle) {
		t.Fatal("the full key must never be written to disk")
	}
	var bruts []map[string]any
	if err := json.Unmarshal(contenu, &bruts); err != nil {
		t.Fatalf("JSON: %v", err)
	}
	clesPython := []string{"id", "name", "key_hash", "prefix", "permissions",
		"created_at", "expires_at", "last_used_at", "active"}
	if len(bruts) != 1 || len(bruts[0]) != len(clesPython) {
		t.Fatalf("written keys = %v", bruts[0])
	}
	for _, clef := range clesPython {
		if _, ok := bruts[0][clef]; !ok {
			t.Errorf("key %q missing", clef)
		}
	}
	infos, err := os.Stat(chemin)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if infos.Mode().Perm() != 0o600 {
		t.Errorf("permissions = %v", infos.Mode().Perm())
	}

	// Validation: the key is recognized, its use is dated, a variant is not.
	if obtenu := magasin.Valider(cle, moment); obtenu == nil || obtenu.ID != info.ID {
		t.Fatalf("validation = %+v", obtenu)
	} else if obtenu.DernierUsage == nil || *obtenu.DernierUsage != "2026-10-17T12:00:00+00:00" {
		t.Errorf("dernier usage = %v", obtenu.DernierUsage)
	}
	if obtenu := magasin.Valider(cle+"x", moment); obtenu != nil {
		t.Error("a modified key must not be accepted")
	}
	if obtenu := magasin.Valider("pas-une-cle", moment); obtenu != nil {
		t.Error("a key with a wrong format must not be accepted")
	}
	if obtenu := magasin.Valider(cle[:11], moment); obtenu != nil {
		t.Error("a key that is too short must not be accepted")
	}

	// List: the key shows up, then disappears once revoked.
	if liste := magasin.Lister(false, moment); len(liste) != 1 {
		t.Fatalf("list = %d", len(liste))
	}
	if revoque, err := magasin.Revoquer(info.ID); err != nil || !revoque {
		t.Fatalf("revocation = %v (%v)", revoque, err)
	}
	if obtenu := magasin.Valider(cle, moment); obtenu != nil {
		t.Error("a revoked key must no longer be accepted")
	}
	if liste := magasin.Lister(false, moment); len(liste) != 0 {
		t.Errorf("list after the revocation = %d", len(liste))
	}
	if liste := magasin.Lister(true, moment); len(liste) != 1 {
		t.Errorf("full list = %d", len(liste))
	}
	if revoque, _ := magasin.Revoquer("inconnu"); revoque {
		t.Error("revoking an unknown key must return false")
	}
	if supprime, err := magasin.Supprimer(info.ID); err != nil || !supprime {
		t.Fatalf("deletion = %v (%v)", supprime, err)
	}
	if supprime, _ := magasin.Supprimer(info.ID); supprime {
		t.Error("a second deletion must return false")
	}
	if obtenu := magasin.Obtenir(info.ID); obtenu != nil {
		t.Error("the key must be gone")
	}
}

// TestMagasinClesValidation checks the refused creations.
func TestMagasinClesValidation(t *testing.T) {
	magasin, err := OuvrirMagasinCles(filepath.Join(t.TempDir(), NomFichierCles))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	moment := time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)
	if _, _, err := magasin.Creer("   ", []string{"*"}, 0, moment); err == nil {
		t.Error("an empty name must be refused")
	}
	if _, _, err := magasin.Creer("Test", []string{"inexistante"}, 0, moment); err == nil {
		t.Error("an unknown permission must be refused")
	} else if err.Error() != "No valid permission" {
		t.Errorf("message = %q", err.Error())
	}
}

// TestMagasinClesExpiration checks that an expired key is no longer valid.
func TestMagasinClesExpiration(t *testing.T) {
	magasin, err := OuvrirMagasinCles(filepath.Join(t.TempDir(), NomFichierCles))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	moment := time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)
	cle, info, err := magasin.Creer("Temporaire", []string{"audit:read"}, 30, moment)
	if err != nil {
		t.Fatalf("creation: %v", err)
	}
	if info.ExpireLe == nil || *info.ExpireLe != "2026-11-16T12:00:00+00:00" {
		t.Fatalf("expiration = %v", info.ExpireLe)
	}
	if obtenu := magasin.Valider(cle, moment.AddDate(0, 0, 29)); obtenu == nil {
		t.Error("a key that is still valid must be accepted")
	}
	if obtenu := magasin.Valider(cle, moment.AddDate(0, 0, 31)); obtenu != nil {
		t.Error("an expired key must no longer be accepted")
	}
	if liste := magasin.Lister(false, moment.AddDate(0, 0, 31)); len(liste) != 0 {
		t.Errorf("list of active keys = %d", len(liste))
	}
	if info.Expiree(moment) {
		t.Error("Expiree() must be false before the due date")
	}
}

// TestAutorisationPermissionsMiseAJour checks the permission control.
func TestAutorisationPermissionsMiseAJour(t *testing.T) {
	info := CleAPIInfo{Permissions: []string{"users:read", "groups:read"}}
	if !info.Autorise() {
		t.Error("without a requirement, access must be allowed")
	}
	if !info.Autorise("users:read") || !info.Autorise("groups:read", "users:write") {
		t.Error("a held permission must be enough")
	}
	if info.Autorise("users:write") || info.Autorise("audit:read") {
		t.Error("a missing permission must be refused")
	}
	admin := CleAPIInfo{Permissions: []string{"*"}}
	if !admin.Autorise("n'importe:quoi") {
		t.Error("the wildcard must allow everything")
	}

	magasin, err := OuvrirMagasinCles(filepath.Join(t.TempDir(), NomFichierCles))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	moment := time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)
	_, cree, err := magasin.Creer("Test", []string{"users:read"}, 0, moment)
	if err != nil {
		t.Fatalf("creation: %v", err)
	}
	modifie, err := magasin.DefinirPermissions(cree.ID, []string{"audit:read", "inconnue"})
	if err != nil {
		t.Fatalf("definition: %v", err)
	}
	if modifie == nil || len(modifie.Permissions) != 1 || modifie.Permissions[0] != "audit:read" {
		t.Fatalf("permissions = %+v", modifie)
	}
	if vide, err := magasin.DefinirPermissions(cree.ID, nil); err != nil || vide == nil ||
		len(vide.Permissions) != 0 {
		t.Errorf("emptied permissions = %+v (%v)", vide, err)
	}
	if obtenu, err := magasin.DefinirPermissions("inconnu", []string{"*"}); err != nil || obtenu != nil {
		t.Errorf("unknown key = %+v (%v)", obtenu, err)
	}
}

// TestMagasinClesRelitPython checks that an `api_keys.json` written by Python
// (same key and fields) can be used as is.
func TestMagasinClesRelitPython(t *testing.T) {
	chemin := filepath.Join(t.TempDir(), NomFichierCles)
	contenu := `[
  {
    "id": "ak_0123456789ab",
    "name": "Python",
    "key_hash": "` + empreinteCle("edusync_laclef") + `",
    "prefix": "edusync_lacl",
    "permissions": ["users:read"],
    "created_at": "2026-10-17T12:00:00+00:00",
    "expires_at": null,
    "last_used_at": null,
    "active": true
  }
]`
	if err := os.WriteFile(chemin, []byte(contenu), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	magasin, err := OuvrirMagasinCles(chemin)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	// The Python prefix is 12 characters long: the full key must be
	// accepted as is.
	info := magasin.Valider("edusync_laclef", time.Now().UTC())
	if info == nil || info.ID != "ak_0123456789ab" {
		t.Fatalf("validation = %+v", info)
	}
	if !info.Autorise("users:read") || info.Autorise("users:write") {
		t.Errorf("permissions = %v", info.Permissions)
	}
}

// TestMagasinClesTolerant checks that an unreadable file is never blocking.
func TestMagasinClesTolerant(t *testing.T) {
	chemin := filepath.Join(t.TempDir(), NomFichierCles)
	if err := os.WriteFile(chemin, []byte("pas du json"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	magasin, err := OuvrirMagasinCles(chemin)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if liste := magasin.Lister(true, time.Now().UTC()); len(liste) != 0 {
		t.Errorf("list = %d", len(liste))
	}
	if magasin.Chemin() != chemin {
		t.Errorf("path = %q", magasin.Chemin())
	}
	if err := magasin.Enregistrer(); err != nil {
		t.Errorf("save: %v", err)
	}
}
