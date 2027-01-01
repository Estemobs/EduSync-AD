package crypto

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// vecteurPython is a token produced by the Python version
// (cryptography, AESGCM.encrypt with a fixed nonce):
//
//	key   = bytes(range(32))
//	nonce = bytes(range(12))
//	plain = "EduSync AD 🔐 test"
//
// If this test breaks, compatibility with the existing data is broken.
const vecteurPython = "AAECAwQFBgcICQoLAmajSLyLoTvMBbd7Ln3oTfez9EBWKNaPCSd3yFtss/yp5Iv6"

const texteVecteur = "EduSync AD 🔐 test"

func cleDeTest() []byte {
	key := make([]byte, KeySize)
	for i := range key {
		key[i] = byte(i)
	}
	return key
}

func TestChiffrementDechiffrement(t *testing.T) {
	key := cleDeTest()

	token, err := Encrypt(key, "MotDePasse-Secrète-éà")
	if err != nil {
		t.Fatalf("encryption: %v", err)
	}
	if token == "MotDePasse-Secrète-éà" {
		t.Fatal("the clear text must never be returned as is")
	}

	plain, err := Decrypt(key, token)
	if err != nil {
		t.Fatalf("decryption: %v", err)
	}
	if plain != "MotDePasse-Secrète-éà" {
		t.Errorf("round-trip = %q", plain)
	}
}

// TestCompatibilitePython proves that a token made by Python can be
// decrypted in Go.
func TestCompatibilitePython(t *testing.T) {
	plain, err := Decrypt(cleDeTest(), vecteurPython)
	if err != nil {
		t.Fatalf("decrypting a Python vector: %v", err)
	}
	if plain != texteVecteur {
		t.Errorf("text = %q, expected %q", plain, texteVecteur)
	}
}

func TestNonceUnique(t *testing.T) {
	key := cleDeTest()
	a, err := Encrypt(key, "identique")
	if err != nil {
		t.Fatal(err)
	}
	b, err := Encrypt(key, "identique")
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Error("two encryptions of the same text must differ (random nonce)")
	}
	rawA, _ := base64.StdEncoding.DecodeString(a)
	rawB, _ := base64.StdEncoding.DecodeString(b)
	if string(rawA[:NonceSize]) == string(rawB[:NonceSize]) {
		t.Error("the nonces must be different")
	}
}

func TestRejetCleInvalide(t *testing.T) {
	if _, err := Encrypt([]byte("trop-court"), "x"); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("expected ErrInvalidKey, got %v", err)
	}
	if _, err := Decrypt(make([]byte, 16), vecteurPython); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("expected ErrInvalidKey, got %v", err)
	}
}

func TestRejetEmpreinteAbimee(t *testing.T) {
	key := cleDeTest()

	if _, err := Decrypt(key, "!!pas-du-base64!!"); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("expected ErrInvalidToken, got %v", err)
	}
	if _, err := Decrypt(key, base64.StdEncoding.EncodeToString([]byte("court"))); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("expected ErrInvalidToken for a truncated hash, got %v", err)
	}
}

// TestChiffrementSansMauvaiseCle: a different key must never
// decrypt (and above all not return corrupted data).
func TestChiffrementSansMauvaiseCle(t *testing.T) {
	token, err := Encrypt(cleDeTest(), "secret")
	if err != nil {
		t.Fatal(err)
	}
	autreCle := make([]byte, KeySize)
	autreCle[0] = 1
	if _, err := Decrypt(autreCle, token); !errors.Is(err, ErrDecryptFailed) {
		t.Errorf("expected ErrDecryptFailed, got %v", err)
	}
}

// TestDonneesAlterees: changing a single byte must be detected
// (GCM authentication).
func TestDonneesAlterees(t *testing.T) {
	key := cleDeTest()
	token, err := Encrypt(key, "données sensibles")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.StdEncoding.DecodeString(token)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)-1] ^= 0xFF

	if _, err := Decrypt(key, base64.StdEncoding.EncodeToString(raw)); !errors.Is(err, ErrDecryptFailed) {
		t.Errorf("expected ErrDecryptFailed after tampering, got %v", err)
	}
}

func TestCleCreeeUneSeuleFois(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret.key")

	premiere, err := LoadOrCreateKey(path)
	if err != nil {
		t.Fatalf("creation: %v", err)
	}
	if len(premiere) != KeySize {
		t.Fatalf("key size = %d, expected %d", len(premiere), KeySize)
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm&0o077 != 0 {
			t.Errorf("the key must be private (0600), permissions = %o", perm)
		}
	}

	seconde, err := LoadOrCreateKey(path)
	if err != nil {
		t.Fatalf("reading again: %v", err)
	}
	if string(seconde) != string(premiere) {
		t.Error("an existing key must never be generated again")
	}
}

func TestCleCorrompue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret.key")
	if err := os.WriteFile(path, []byte("trop-court"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateKey(path); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("expected ErrInvalidKey, got %v", err)
	}
}

func TestCheminVide(t *testing.T) {
	if _, err := LoadOrCreateKey(""); err == nil {
		t.Error("an empty path must be refused")
	}
}

// TestFormatEstBase64Standard checks that no URL-safe variant is used
// (Python uses base64.b64encode: standard alphabet with padding).
func TestFormatEstBase64Standard(t *testing.T) {
	token, err := Encrypt(cleDeTest(), strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(token, "-_") {
		t.Error("the hash must use the standard base64 alphabet")
	}
	if !strings.HasSuffix(token, "=") && len(token)%4 != 0 {
		t.Error("the hash must be padded like base64.b64encode")
	}
}
