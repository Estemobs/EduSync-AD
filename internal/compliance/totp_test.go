package compliance

import (
	"encoding/base32"
	"strings"
	"testing"
	"time"
)

// secretRFC6238 is the secret of the RFC 6238 test vectors: the 20 ASCII
// bytes "12345678901234567890".
func secretRFC6238() []byte { return []byte("12345678901234567890") }

// TestCodeTOTPVecteursRFC6238 checks the HOTP/TOTP implementation against the
// values published in RFC 6238 (8-digit codes, HMAC-SHA1).
func TestCodeTOTPVecteursRFC6238(t *testing.T) {
	cas := []struct {
		compteur uint64
		attendu  string
	}{
		{1, "94287082"},
		{0x00000000023523EC, "07081804"},
		{0x00000000023523ED, "14050471"},
		{0x000000000273EF07, "89005924"},
		{0x0000000003F940AA, "69279037"},
		{0x0000000027BC86AA, "65353130"},
	}
	for _, c := range cas {
		obtenu, err := codeTOTPPourCompteur(secretRFC6238(), c.compteur, 8)
		if err != nil {
			t.Fatalf("counter %d: %v", c.compteur, err)
		}
		if obtenu != c.attendu {
			t.Errorf("counter %d: got %s, expected %s", c.compteur, obtenu, c.attendu)
		}
	}
}

func TestCodeTOTPPourCompteurSecretVide(t *testing.T) {
	if _, err := codeTOTPPourCompteur(nil, 1, 6); err == nil {
		t.Fatal("an empty secret must be refused")
	}
}

func TestGenererSecretTOTP(t *testing.T) {
	secret, err := GenererSecretTOTP()
	if err != nil {
		t.Fatal(err)
	}
	brut, err := DecoderSecretTOTP(secret)
	if err != nil {
		t.Fatalf("secret cannot be decoded: %v", err)
	}
	if len(brut) != TOTPSecretOctets {
		t.Fatalf("%d bytes, expected %d", len(brut), TOTPSecretOctets)
	}
	if strings.Contains(secret, "=") {
		t.Errorf("the secret must not contain padding: %q", secret)
	}

	autre, err := GenererSecretTOTP()
	if err != nil {
		t.Fatal(err)
	}
	if autre == secret {
		t.Error("two successive secrets must differ")
	}
}

func TestDecoderSecretTOTPTolerant(t *testing.T) {
	reference := base32.StdEncoding.WithPadding(base32.NoPadding).
		EncodeToString(secretRFC6238())

	for _, variante := range []string{
		reference,
		strings.ToLower(reference),
		" " + reference + " ",
		reference + "==",
	} {
		brut, err := DecoderSecretTOTP(variante)
		if err != nil {
			t.Fatalf("decoding %q: %v", variante, err)
		}
		if string(brut) != string(secretRFC6238()) {
			t.Errorf("decoding %q = %q", variante, brut)
		}
	}

	if _, err := DecoderSecretTOTP(""); err == nil {
		t.Error("an empty secret must be refused")
	}
	if _, err := DecoderSecretTOTP("!!!"); err == nil {
		t.Error("an invalid secret must be refused")
	}
	if _, err := DecoderSecretTOTP("ABC"); err == nil {
		t.Error("a secret that is too short must be refused")
	}
}

func TestCodeTOTPEtVerification(t *testing.T) {
	secret, err := GenererSecretTOTP()
	if err != nil {
		t.Fatal(err)
	}
	moment := time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)

	code, err := CodeTOTP(secret, moment)
	if err != nil {
		t.Fatal(err)
	}
	if len(code) != TOTPChiffres {
		t.Fatalf("code = %q (%d chiffres)", code, len(code))
	}

	ok, err := VerifierTOTP(secret, code, moment, TOTPTolerance)
	if err != nil || !ok {
		t.Fatalf("current code refused (ok=%v, err=%v)", ok, err)
	}

	// Tolerance: a code generated one step earlier is still valid on the current
	// step, and the other way round.
	precedent, _ := CodeTOTP(secret, moment.Add(-TOTPPeriode))
	if ok, _ := VerifierTOTP(secret, precedent, moment, TOTPTolerance); !ok {
		t.Error("the code of the previous step must be accepted within the tolerance")
	}
	suivant, _ := CodeTOTP(secret, moment.Add(TOTPPeriode))
	if ok, _ := VerifierTOTP(secret, suivant, moment, TOTPTolerance); !ok {
		t.Error("the code of the next step must be accepted within the tolerance")
	}

	// Out of tolerance.
	lointain, _ := CodeTOTP(secret, moment.Add(5*TOTPPeriode))
	if ok, _ := VerifierTOTP(secret, lointain, moment, TOTPTolerance); ok {
		t.Error("a code outside the tolerance must not be accepted")
	}

	// Wrong length and wrong code.
	if ok, _ := VerifierTOTP(secret, "12345", moment, TOTPTolerance); ok {
		t.Error("a code that is too short must not be accepted")
	}
	if ok, _ := VerifierTOTP(secret, "000000", moment, TOTPTolerance); ok {
		t.Error("a wrong code must not be accepted")
	}

	if _, err := VerifierTOTP("!!!", code, moment, TOTPTolerance); err == nil {
		t.Error("an unreadable secret must return an error")
	}
	if _, err := VerifierTOTP("ABC", code, moment, TOTPTolerance); err == nil {
		t.Error("a secret that is too short must return an error")
	}
}

func TestCompteurTOTP(t *testing.T) {
	// The counter must be 0 at the Unix epoch and 1 after one step.
	epoque := time.Unix(0, 0).UTC()
	if got := compteurTOTP(epoque); got != 0 {
		t.Errorf("counter at the epoch = %d", got)
	}
	if got := compteurTOTP(epoque.Add(TOTPPeriode)); got != 1 {
		t.Errorf("counter after one step = %d", got)
	}
	if got := compteurTOTP(time.Unix(59, 0).UTC()); got != 1 {
		t.Errorf("counter at T=59 = %d", got)
	}
}

func TestGenererCodesSecours(t *testing.T) {
	codes, empreintes, err := GenererCodesSecours()
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) != NombreCodesSecours || len(empreintes) != NombreCodesSecours {
		t.Fatalf("%d codes / %d empreintes", len(codes), len(empreintes))
	}
	vus := map[string]bool{}
	for index, code := range codes {
		if len(code) != 9 || code[4] != '-' {
			t.Errorf("unexpected code format: %q", code)
		}
		if vus[code] {
			t.Errorf("duplicate backup code: %q", code)
		}
		vus[code] = true
		if empreintes[index] != EmpreinteCodeSecours(code) {
			t.Errorf("inconsistent hash for %q", code)
		}
	}
}

func TestVerifierCodeSecours(t *testing.T) {
	codes, empreintes, err := GenererCodesSecours()
	if err != nil {
		t.Fatal(err)
	}
	if index := VerifierCodeSecours(codes[2], empreintes); index != 2 {
		t.Errorf("index = %d, expected 2", index)
	}
	// Tolerance to case and to the separator, as when typed by a human.
	variante := strings.ToLower(strings.ReplaceAll(codes[0], "-", ""))
	if index := VerifierCodeSecours(variante, empreintes); index != 0 {
		t.Errorf("index = %d, expected 0", index)
	}
	if index := VerifierCodeSecours("ZZZZ-ZZZZ", empreintes); index != -1 {
		t.Errorf("index = %d, expected -1", index)
	}
	if index := VerifierCodeSecours("", empreintes); index != -1 {
		t.Errorf("index = %d, expected -1", index)
	}
}
