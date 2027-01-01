package portal

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"math/big"
)

// octetsAleatoires returns n cryptographically random
// bytes (equivalent of `secrets.token_bytes`).
func octetsAleatoires(n int) ([]byte, error) {
	octets := make([]byte, n)
	if _, err := rand.Read(octets); err != nil {
		return nil, err
	}
	return octets, nil
}

// entierAleatoire returns a uniform integer in [0, limite).
func entierAleatoire(limite int) (int, error) {
	valeur, err := rand.Int(rand.Reader, big.NewInt(int64(limite)))
	if err != nil {
		return 0, err
	}
	return int(valeur.Int64()), nil
}

// empreinteEgale compares two hashes in constant time
// (equivalent of `hmac.compare_digest`).
func empreinteEgale(attendue, stockee []byte) bool {
	return hmac.Equal(attendue, stockee)
}

// deriverCode derives a verification code with PBKDF2-HMAC-SHA256, like
// `hashlib.pbkdf2_hmac("sha256", code, sel, 60000)` on the Python side. The derivation
// is slow on purpose: a 6-digit code only represents 10^6
// possibilities, the cost of PBKDF2 slows down an offline attack on the database.
func deriverCode(code string, sel []byte) []byte {
	return pbkdf2SHA256([]byte(code), sel, iterationsPBKDF2, sha256.Size)
}

// pbkdf2SHA256 is the reference implementation of PBKDF2 (RFC 2898) on
// HMAC-SHA256: it reproduces the output of `hashlib.pbkdf2_hmac` exactly.
// A test vector computed with the Python version locks this agreement
// (see internal/portal/random_test.go).
func pbkdf2SHA256(motDePasse, sel []byte, iterations, longueurCle int) []byte {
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
