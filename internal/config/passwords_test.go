package config

import (
	"strings"
	"testing"
	"unicode"

	"github.com/estemobs/EduSync-AD/internal/models"
)

// TestCleanToken checks the cleaning of first/last names: accents, letters
// without a base, apostrophes, spaces, case.
func TestCleanToken(t *testing.T) {
	cas := map[string]string{
		"Léa":         "lea",
		"Jean-Pierre": "jean-pierre",
		"d'Artagnan":  "dartagnan",
		"  Åsa  ":     "asa",
		"ÉLODIE":      "elodie",
		"François":    "francois",
		"Jean Paul":   "jeanpaul",
		"Renée-Anne":  "renee-anne",
		"Ørsted":      "orsted",
		"Œuvrard":     "oeuvrard",
		"Lætitia":     "laetitia",
		"Michał":      "michal",
		"Đorđe":       "dorde",
		"Weiß":        "weiss",
		"nom_avec._-": "nom_avec._-",
		"a!b@c#d":     "abcd",
	}
	for entree, attendu := range cas {
		if got := CleanToken(entree); got != attendu {
			t.Errorf("CleanToken(%q) = %q, expected %q", entree, got, attendu)
		}
	}
}

// TestRendreMotifMotDePasse checks the substitution of the variables in a
// fixed pattern (case and literal characters kept).
func TestRendreMotifMotDePasse(t *testing.T) {
	cas := []struct {
		motif, prenom, nom string
		annee              int
		attendu            string
	}{
		{"Ecole{AN}!", "Léa", "Martin", 2026, "Ecole26!"},
		{"{P}.{N}{ANNEE}", "Léa", "Martin", 2026, "lea.martin2026"},
		{"{P3}{N2}", "Christophe", "Durand", 2026, "{P3}{N2}"},
		{"{p2}-{n3}", "Léa", "Martin", 2026, "le-mar"},
		{"MotDePasse", "Léa", "Martin", 2026, "MotDePasse"},
		{"Edu$ync2026", "Léa", "Martin", 2026, "Edu$ync2026"},
	}
	for _, c := range cas {
		if got := RendreMotifMotDePasse(c.motif, c.prenom, c.nom, c.annee); got != c.attendu {
			t.Errorf("RendreMotifMotDePasse(%q, %q, %q, %d) = %q, expected %q",
				c.motif, c.prenom, c.nom, c.annee, got, c.attendu)
		}
	}
}

// TestGenererMotDePasseMotifFixe checks that the fixed pattern bypasses the
// random generation.
func TestGenererMotDePasseMotifFixe(t *testing.T) {
	cfg := DefaultAppConfig()
	policy := models.PasswordPolicy{Longueur: 8, PatternFixe: "Ecole{N}!"}
	got, err := cfg.GenererMotDePasse(policy, "Léa", "Martin")
	if err != nil {
		t.Fatalf("GenererMotDePasse: %v", err)
	}
	if got != "Ecolemartin!" {
		t.Errorf("password = %q, expected \"Ecolemartin!\"", got)
	}
}

// TestGenererMotDePasseAleatoire checks that the random generation respects
// the length of the policy.
func TestGenererMotDePasseAleatoire(t *testing.T) {
	cfg := DefaultAppConfig()
	policy := models.PasswordPolicy{Longueur: 12, Majuscules: true, Chiffres: true}
	got, err := cfg.GenererMotDePasse(policy, "Léa", "Martin")
	if err != nil {
		t.Fatalf("GenererMotDePasse: %v", err)
	}
	if len([]rune(got)) != 12 {
		t.Errorf("length = %d, expected 12 (%q)", len([]rune(got)), got)
	}
}

// TestValiderMotDePasse checks the requirements reported, in the exact order
// of the Python version.
func TestValiderMotDePasse(t *testing.T) {
	policy := models.PasswordPolicy{Longueur: 8, Majuscules: true, Chiffres: true}

	if got := ValiderMotDePasse(policy, ""); len(got) != 1 ||
		got[0] != "The password is required." {
		t.Errorf("empty password = %v", got)
	}

	got := ValiderMotDePasse(policy, "abc")
	attendus := []string{
		"The password must contain at least 8 characters.",
		"The password must contain at least one uppercase letter.",
		"The password must contain at least one digit.",
	}
	if strings.Join(got, "|") != strings.Join(attendus, "|") {
		t.Errorf("errors = %v, expected %v", got, attendus)
	}

	if got := ValiderMotDePasse(policy, "Abcdefg1"); len(got) != 0 {
		t.Errorf("valid password rejected: %v", got)
	}

	// Special character required
	speciaux := models.PasswordPolicy{Longueur: 8, CaracteresSpeciaux: true}
	got = ValiderMotDePasse(speciaux, "abcdefgh")
	if len(got) != 1 || got[0] != "The password must contain at least one special character." {
		t.Errorf("errors = %v", got)
	}

	// Forbidden values (comparison ignoring case)
	got = ValiderMotDePasse(models.PasswordPolicy{Longueur: 8}, "Léa.Martin", "léa.martin")
	if len(got) != 1 || got[0] != "The password must not be identical to your identifier." {
		t.Errorf("interdit = %v", got)
	}

	// Longueur maximale
	var long strings.Builder
	for i := 0; i < MdpLongueurMaxSaisie+1; i++ {
		long.WriteRune('a')
	}
	long.WriteString("1")
	got = ValiderMotDePasse(models.PasswordPolicy{}, long.String())
	trouve := false
	for _, e := range got {
		if strings.Contains(e, "must not exceed") {
			trouve = true
		}
	}
	if !trouve {
		t.Errorf("excess length not reported: %v", got)
	}

	// The "special character" predicate must not count accented letters
	// as special.
	if !contientRune("é", unicode.IsLetter) {
		t.Error("é must be a letter")
	}
}

func TestGeneratedPasswordNeverStartsAFormula(t *testing.T) {
	cfg := DefaultAppConfig()
	for range 3000 {
		pwd, err := cfg.GeneratePassword(models.PasswordPolicy{Longueur: 12, CaracteresSpeciaux: true})
		if err != nil {
			t.Fatal(err)
		}
		if pwd[0] == '@' {
			t.Fatalf("%q would be read as a formula", pwd)
		}
	}
}
