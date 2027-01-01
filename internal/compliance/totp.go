package compliance

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
	"time"
)

// TOTP parameters (RFC 6238), identical to those of the common
// authenticator applications (Google Authenticator, Authy, FreeOTP): SHA-1,
// 30-second step, 6 digits.
const (
	// TOTPPeriode is the time step of a code.
	TOTPPeriode = 30 * time.Second
	// TOTPChiffres is the number of digits of a code.
	TOTPChiffres = 6
	// TOTPSecretOctets is the size of the random secret (160 bits, the
	// RFC 4226 / RFC 6238 recommendation).
	TOTPSecretOctets = 20
	// TOTPTolerance is the number of steps accepted before and after the current
	// time (tolerated clock drift).
	TOTPTolerance = 1
	// NombreCodesSecours is the number of recovery codes generated.
	NombreCodesSecours = 10
)

// encodageBase32 is the unpadded encoding that authenticator applications
// use for TOTP secrets.
var encodageBase32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// GenererSecretTOTP generates a random TOTP secret encoded in base32 (without
// padding), which can be typed directly in an authenticator
// application.
func GenererSecretTOTP() (string, error) {
	brut := make([]byte, TOTPSecretOctets)
	if _, err := io.ReadFull(rand.Reader, brut); err != nil {
		return "", fmt.Errorf("compliance: generating the TOTP secret: %w", err)
	}
	return encodageBase32.EncodeToString(brut), nil
}

// DecoderSecretTOTP decodes a base32 secret (tolerant to case, spaces
// and `=` padding).
func DecoderSecretTOTP(secret string) ([]byte, error) {
	nettoye := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(secret), " ", ""))
	nettoye = strings.TrimRight(nettoye, "=")
	brut, err := encodageBase32.DecodeString(nettoye)
	if err != nil {
		return nil, fmt.Errorf("compliance: unreadable TOTP secret: %w", err)
	}
	if len(brut) == 0 {
		return nil, fmt.Errorf("compliance: empty TOTP secret")
	}
	return brut, nil
}

// CodeTOTP returns the TOTP code valid at the given time.
func CodeTOTP(secret string, moment time.Time) (string, error) {
	brut, err := DecoderSecretTOTP(secret)
	if err != nil {
		return "", err
	}
	return codeTOTPPourCompteur(brut, compteurTOTP(moment), TOTPChiffres)
}

// VerifierTOTP compares a code to the expected one, tolerating `tolerance` time
// steps before and after the current time. The comparison is constant-time.
func VerifierTOTP(secret, code string, moment time.Time, tolerance int) (bool, error) {
	brut, err := DecoderSecretTOTP(secret)
	if err != nil {
		return false, err
	}
	code = strings.TrimSpace(code)
	if len(code) != TOTPChiffres {
		return false, nil
	}
	compteur := compteurTOTP(moment)
	for delta := -tolerance; delta <= tolerance; delta++ {
		// A negative counter makes no sense (before the Unix epoch).
		if delta < 0 && compteur < uint64(-delta) {
			continue
		}
		attendu, err := codeTOTPPourCompteur(brut, compteur+uint64(delta), TOTPChiffres)
		if err != nil {
			return false, err
		}
		if subtle.ConstantTimeCompare([]byte(attendu), []byte(code)) == 1 {
			return true, nil
		}
	}
	return false, nil
}

// compteurTOTP returns the time step number (T) of a given time.
func compteurTOTP(moment time.Time) uint64 {
	return uint64(moment.Unix() / int64(TOTPPeriode/time.Second))
}

// codeTOTPPourCompteur implements HOTP (RFC 4226), the building block of TOTP.
//
// The counter is encoded in 8 big-endian bytes, signed with HMAC-SHA1, then
// dynamically truncated (offset = 4 low-order bits of the last byte).
func codeTOTPPourCompteur(secret []byte, compteur uint64, chiffres int) (string, error) {
	if len(secret) == 0 {
		return "", fmt.Errorf("compliance: empty TOTP secret")
	}
	var tampon [8]byte
	binary.BigEndian.PutUint64(tampon[:], compteur)

	mac := hmac.New(sha1.New, secret)
	if _, err := mac.Write(tampon[:]); err != nil {
		return "", fmt.Errorf("compliance: HMAC computation: %w", err)
	}
	somme := mac.Sum(nil)

	offset := somme[len(somme)-1] & 0x0f
	binaire := (uint32(somme[offset])&0x7f)<<24 |
		uint32(somme[offset+1])<<16 |
		uint32(somme[offset+2])<<8 |
		uint32(somme[offset+3])

	modulo := uint32(1)
	for i := 0; i < chiffres; i++ {
		modulo *= 10
	}
	return fmt.Sprintf("%0*d", chiffres, binaire%modulo), nil
}

// GenererCodesSecours generates `NombreCodesSecours` recovery codes and their
// SHA-256 digests. The codes in clear text are returned only once:
// only the digests are persisted.
func GenererCodesSecours() (codes []string, empreintes []string, err error) {
	codes = make([]string, 0, NombreCodesSecours)
	empreintes = make([]string, 0, NombreCodesSecours)
	for i := 0; i < NombreCodesSecours; i++ {
		code, err := codeSecoursAleatoire()
		if err != nil {
			return nil, nil, err
		}
		codes = append(codes, code)
		empreintes = append(empreintes, EmpreinteCodeSecours(code))
	}
	return codes, empreintes, nil
}

// codeSecoursAleatoire returns a recovery code of the form "xxxx-xxxx"
// (8 characters of the Crockford base32 alphabet, without ambiguous ones).
func codeSecoursAleatoire() (string, error) {
	const alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	octets := make([]byte, 8)
	if _, err := io.ReadFull(rand.Reader, octets); err != nil {
		return "", fmt.Errorf("compliance: generating a backup code: %w", err)
	}
	var b strings.Builder
	for i, octet := range octets {
		if i == 4 {
			b.WriteByte('-')
		}
		b.WriteByte(alphabet[int(octet)%len(alphabet)])
	}
	return b.String(), nil
}

// EmpreinteCodeSecours returns the SHA-256 digest (hexadecimal) of a recovery
// code, as it is stored in the configuration.
func EmpreinteCodeSecours(code string) string {
	normalise := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))
	somme := sha256.Sum256([]byte(normalise))
	return hex.EncodeToString(somme[:])
}

// VerifierCodeSecours compares a recovery code to the recorded digests and
// returns the index of the matching digest (-1 if none). The comparison
// is constant-time, and a code cannot be replayed: the caller must
// remove the digest that was used.
func VerifierCodeSecours(code string, empreintes []string) int {
	empreinte := EmpreinteCodeSecours(code)
	for index, connue := range empreintes {
		if subtle.ConstantTimeCompare([]byte(empreinte), []byte(connue)) == 1 {
			return index
		}
	}
	return -1
}
