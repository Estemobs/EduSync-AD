// Package vault implements the local vault of the passwords set
// by the application.
//
// Deliberate and strictly limited exception to the rule stated in
// internal/crypto ("the password is never written to disk"): that rule is
// about the AD login credentials. Here, on the explicit request of
// the user, EduSync AD remembers the passwords of the student or staff
// accounts that it has just set itself (creation, reset), so that they
// can be shown again later (user sheet, CSV/label export) without going
// through another reset. A password changed by another tool is never
// known to EduSync AD and cannot be found: this is the expected
// behaviour.
//
// AES-256-GCM encryption with the same key as internal/crypto (secret.key
// file, restrictive permissions). Stored in a local SQLite database, also
// with restrictive permissions, never on the AD server. The schema and
// the password_vault.sqlite3 file are identical to the Python version
// (src/edusync_ad/core/password_vault.py).
package vault

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite" // pure Go driver, without CGO

	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/estemobs/EduSync-AD/internal/crypto"
)

const (
	// NomFichier is the name of the vault file, shared with Python.
	NomFichier = "password_vault.sqlite3"
	// NomFichierCle is the name of the key file (secret.key).
	NomFichierCle = "secret.key"
)

// CheminParDefaut returns the default path of the vault, shared with Python
// (user data folder).
func CheminParDefaut() (string, error) {
	dir, err := config.DataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, NomFichier), nil
}

// CheminCleParDefaut returns the path of the local key (secret.key).
func CheminCleParDefaut() (string, error) {
	dir, err := config.ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, NomFichierCle), nil
}

// Vault is the local password vault.
type Vault struct {
	chemin  string
	clePath string
	db      *sql.DB
}

// New opens (and creates) the vault located at chemin. An empty path uses the
// default path. An empty key path uses the shared local key.
func New(chemin, clePath string) (*Vault, error) {
	if chemin == "" {
		var err error
		if chemin, err = CheminParDefaut(); err != nil {
			return nil, err
		}
	}
	if clePath == "" {
		var err error
		if clePath, err = CheminCleParDefaut(); err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(filepath.Dir(chemin), 0o700); err != nil {
		return nil, fmt.Errorf("vault: création du dossier %s: %w", filepath.Dir(chemin), err)
	}

	db, err := sql.Open("sqlite", dsn(chemin))
	if err != nil {
		return nil, fmt.Errorf("vault: ouverture %s: %w", chemin, err)
	}
	db.SetMaxOpenConns(1)

	v := &Vault{chemin: chemin, clePath: clePath, db: db}
	if err := v.initialiser(); err != nil {
		_ = db.Close()
		return nil, err
	}
	// Restrictive permissions (owner only), like Python.
	_ = os.Chmod(chemin, 0o600)
	return v, nil
}

// dsn builds the connection string of the modernc.org/sqlite driver.
func dsn(chemin string) string {
	safe := strings.ReplaceAll(chemin, "?", "%3F")
	safe = strings.ReplaceAll(safe, "#", "%23")
	return "file:" + safe + "?_pragma=busy_timeout(5000)"
}

// initialiser creates the schema (identical to Python).
func (v *Vault) initialiser() error {
	_, err := v.db.Exec(`
		CREATE TABLE IF NOT EXISTS mots_de_passe (
			sam TEXT PRIMARY KEY,
			secret TEXT NOT NULL,
			horodatage TEXT NOT NULL
		)
	`)
	if err != nil {
		return fmt.Errorf("vault: création du schéma: %w", err)
	}
	return nil
}

// cle returns the local encryption key (created if missing).
func (v *Vault) cle() ([]byte, error) {
	return crypto.LoadOrCreateKey(v.clePath)
}

// Store records (or replaces) the password of an account. Empty identifiers
// are ignored.
func (v *Vault) Store(sam, motDePasse string) error {
	if strings.TrimSpace(sam) == "" || motDePasse == "" {
		return nil
	}
	cle, err := v.cle()
	if err != nil {
		return fmt.Errorf("vault: clé de chiffrement: %w", err)
	}
	jeton, err := crypto.Encrypt(cle, motDePasse)
	if err != nil {
		return fmt.Errorf("vault: chiffrement: %w", err)
	}
	_, err = v.db.Exec(`
		INSERT INTO mots_de_passe (sam, secret, horodatage) VALUES (?, ?, datetime('now'))
		ON CONFLICT(sam) DO UPDATE SET secret = excluded.secret, horodatage = excluded.horodatage
	`, strings.ToLower(sam), jeton)
	if err != nil {
		return fmt.Errorf("vault: enregistrement de %s: %w", sam, err)
	}
	return nil
}

// Get returns the password of an account. The second return value is false if
// the account is unknown or if the entry cannot be decrypted (key changed): in
// that case the caller treats it as "not recorded".
func (v *Vault) Get(sam string) (string, bool) {
	if strings.TrimSpace(sam) == "" {
		return "", false
	}
	var jeton string
	if err := v.db.QueryRow(
		"SELECT secret FROM mots_de_passe WHERE sam = ?", strings.ToLower(sam),
	).Scan(&jeton); err != nil {
		return "", false
	}
	cle, err := v.cle()
	if err != nil {
		return "", false
	}
	motDePasse, err := crypto.Decrypt(cle, jeton)
	if err != nil {
		return "", false
	}
	return motDePasse, true
}

// Has tells whether an account is present in the vault.
func (v *Vault) Has(sam string) bool {
	if strings.TrimSpace(sam) == "" {
		return false
	}
	var present int
	err := v.db.QueryRow(
		"SELECT 1 FROM mots_de_passe WHERE sam = ?", strings.ToLower(sam),
	).Scan(&present)
	return err == nil
}

// Delete removes the entry of an account.
func (v *Vault) Delete(sam string) error {
	if strings.TrimSpace(sam) == "" {
		return nil
	}
	if _, err := v.db.Exec("DELETE FROM mots_de_passe WHERE sam = ?", strings.ToLower(sam)); err != nil {
		return fmt.Errorf("vault: suppression de %s: %w", sam, err)
	}
	return nil
}

// ClearAll empties the whole vault and returns the number of entries removed.
func (v *Vault) ClearAll() (int, error) {
	nombre, err := v.Count()
	if err != nil {
		return 0, err
	}
	if _, err := v.db.Exec("DELETE FROM mots_de_passe"); err != nil {
		return 0, fmt.Errorf("vault: purge: %w", err)
	}
	return nombre, nil
}

// Count returns the number of entries in the vault.
func (v *Vault) Count() (int, error) {
	var nombre int
	if err := v.db.QueryRow("SELECT COUNT(*) FROM mots_de_passe").Scan(&nombre); err != nil {
		return 0, fmt.Errorf("vault: comptage: %w", err)
	}
	return nombre, nil
}

// Liste returns the identifiers (sam) present, in alphabetical order.
func (v *Vault) Liste() ([]string, error) {
	lignes, err := v.db.Query("SELECT sam FROM mots_de_passe ORDER BY sam")
	if err != nil {
		return nil, fmt.Errorf("vault: listage: %w", err)
	}
	defer func() { _ = lignes.Close() }()
	var sams []string
	for lignes.Next() {
		var sam string
		if err := lignes.Scan(&sam); err != nil {
			return nil, fmt.Errorf("vault: lecture: %w", err)
		}
		sams = append(sams, sam)
	}
	return sams, lignes.Err()
}

// Close closes the vault.
func (v *Vault) Close() error {
	if v == nil || v.db == nil {
		return nil
	}
	return v.db.Close()
}
