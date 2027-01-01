// Package crypto encrypts the local data of EduSync-AD (remembered
// config, password vault).
//
// The format is **strictly identical** to that of the Python version
// (src/edusync_ad/core/crypto.py):
//
//	raw AES-256 key (32 bytes) stored in secret.key (0600)
//	token = base64( nonce(12) || ciphertext(AES-256-GCM) )
//
// This parity allows the migration without a reset: a
// secret.key produced by Python is read by Go and the other way round
// (see ROADMAP_GO_MIGRATION.md §8).
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const (
	// KeySize is the size of the AES key (AES-256).
	KeySize = 32
	// NonceSize is the size of the AES-GCM nonce (96 bits, the recommended
	// reference value).
	NonceSize = 12
)

var (
	// ErrInvalidKey reports a key of the wrong size.
	ErrInvalidKey = errors.New("crypto: clé de chiffrement invalide (32 octets attendus)")
	// ErrInvalidToken reports an unreadable token (base64, truncated…).
	ErrInvalidToken = errors.New("crypto: empreinte de chiffrement illisible")
	// ErrDecryptFailed reports an impossible decryption (wrong key or
	// altered data). Never tell the two cases apart in the application:
	// it would allow an oracle attack.
	ErrDecryptFailed = errors.New("crypto: déchiffrement impossible (clé ou donnée incorrecte)")
)

// NewKey generates a new random AES-256 key.
func NewKey() ([]byte, error) {
	key := make([]byte, KeySize)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, fmt.Errorf("crypto: génération de clé: %w", err)
	}
	return key, nil
}

// LoadOrCreateKey reads the key located at path. If the file does not exist,
// it is created (0600 permissions, owner only), exactly like
// get_or_create_key() on the Python side.
//
// An existing key is never rewritten: rewriting it would make
// all the data already encrypted unrecoverable.
func LoadOrCreateKey(path string) ([]byte, error) {
	if path == "" {
		return nil, fmt.Errorf("crypto: chemin de clé vide")
	}

	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		if len(data) != KeySize {
			return nil, fmt.Errorf("%w: %d octets lus dans %s", ErrInvalidKey, len(data), path)
		}
		return data, nil
	case !errors.Is(err, os.ErrNotExist):
		return nil, fmt.Errorf("crypto: lecture de %s: %w", path, err)
	}

	// Creation of the key file.
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("crypto: création du dossier %s: %w", dir, err)
		}
	}

	key, err := NewKey()
	if err != nil {
		return nil, err
	}

	// O_EXCL: if another process creates the key in the meantime, its key is read instead.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return LoadOrCreateKey(path)
		}
		return nil, fmt.Errorf("crypto: création de %s: %w", path, err)
	}
	if _, err := f.Write(key); err != nil {
		f.Close() //nolint:errcheck // the close error brings nothing here
		_ = os.Remove(path)
		return nil, fmt.Errorf("crypto: écriture de %s: %w", path, err)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("crypto: fermeture de %s: %w", path, err)
	}
	return key, nil
}

// Encrypt encrypts plaintext with AES-256-GCM and returns
// base64(nonce || ciphertext), the format the Python version can read.
func Encrypt(key []byte, plaintext string) (string, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return "", err
	}

	nonce := make([]byte, NonceSize)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("crypto: génération du nonce: %w", err)
	}

	ciphertext := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(ciphertext), nil
}

// Decrypt reverses Encrypt. On failure (wrong key, altered token),
// ErrDecryptFailed is returned, never any information about the exact cause.
func Decrypt(key []byte, token string) (string, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return "", err
	}

	raw, err := base64.StdEncoding.DecodeString(token)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidToken, err)
	}
	if len(raw) <= NonceSize {
		return "", ErrInvalidToken
	}

	nonce, ciphertext := raw[:NonceSize], raw[NonceSize:]
	plaintext, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", ErrDecryptFailed
	}
	return string(plaintext), nil
}

func newGCM(key []byte) (cipher.AEAD, error) {
	if len(key) != KeySize {
		return nil, fmt.Errorf("%w: %d octets fournis", ErrInvalidKey, len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("crypto: AES-256 indisponible: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("crypto: mode GCM indisponible: %w", err)
	}
	return gcm, nil
}

// PBKDF2 derives a key through PBKDF2-HMAC-SHA256 (RFC 2898).
// Identical to hashlib.pbkdf2_hmac("sha256", ...) on the Python side.
func PBKDF2(motDePasse, sel []byte, iterations, longueurCle int) []byte {
	prf := hmac.New(sha256.New, motDePasse)
	tailleEmpreinte := prf.Size()
	nombreBlocs := (longueurCle + tailleEmpreinte - 1) / tailleEmpreinte

	var compteur [4]byte
	cle := make([]byte, 0, nombreBlocs*tailleEmpreinte)
	u := make([]byte, tailleEmpreinte)

	for bloc := 1; bloc <= nombreBlocs; bloc++ {
		prf.Reset()
		prf.Write(sel)
		compteur[0] = byte(bloc >> 24)
		compteur[1] = byte(bloc >> 16)
		compteur[2] = byte(bloc >> 8)
		compteur[3] = byte(bloc)
		prf.Write(compteur[:4])
		cle = prf.Sum(cle)
		t := cle[len(cle)-tailleEmpreinte:]
		copy(u, t)

		for n := 2; n <= iterations; n++ {
			prf.Reset()
			prf.Write(u)
			u = u[:0]
			u = prf.Sum(u)
			for i := range u {
				t[i] ^= u[i]
			}
		}
	}
	return cle[:longueurCle]
}
