package backup

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEmpreinteIsSHA256(t *testing.T) {
	// Known vector, identical to Python's hashlib.sha256(b"abc").hexdigest().
	const attendu = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	if got := Empreinte([]byte("abc")); got != attendu {
		t.Fatalf("Empreinte(abc) = %s, attendu %s", got, attendu)
	}
}

func TestEnveloppeRoundTrip(t *testing.T) {
	chemin := filepath.Join(t.TempDir(), "archive.esb")
	zip := []byte(MagicZIP + "contenu de test")
	if _, err := EcrireArchive(chemin, zip, true, "M0tDePasse!", ""); err != nil {
		t.Fatalf("écriture: %v", err)
	}
	brut, err := os.ReadFile(chemin)
	if err != nil {
		t.Fatal(err)
	}
	env, err := LireEnveloppe(brut)
	if err != nil {
		t.Fatalf("lecture: %v", err)
	}
	if err := env.VerifierCorps(); err != nil {
		t.Fatalf("corps: %v", err)
	}
	octets, err := OuvrirArchive(chemin, "M0tDePasse!", "")
	if err != nil {
		t.Fatalf("ouverture: %v", err)
	}
	if string(octets) != string(zip) {
		t.Fatal("contenu déchiffré différent")
	}
	if _, err := OuvrirArchive(chemin, "mauvais", ""); err == nil {
		t.Fatal("mauvais mot de passe accepté")
	}
}

func TestEmpreinteGlobaleIgnoresOrder(t *testing.T) {
	a := map[string]any{"chemin": "payload/a", "sha256": "1"}
	b := map[string]any{"chemin": "payload/b", "sha256": "2"}
	if CalculerEmpreinteGlobale([]map[string]any{a, b}) != CalculerEmpreinteGlobale([]map[string]any{b, a}) {
		t.Fatal("l'empreinte globale dépend de l'ordre des entrées")
	}
}
