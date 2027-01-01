package config

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/estemobs/EduSync-AD/internal/models"
)

// Accepted length bounds for a password **chosen** by a user
// (they do not apply to generated passwords).
// Values identical to `core/passwords.py` (MIN_LENGTH / MAX_INPUT_LENGTH).
const (
	// MdpLongueurMin is the minimum length enforced whatever the
	// configured policy.
	MdpLongueurMin = 6
	// MdpLongueurMaxSaisie is the maximum length accepted.
	MdpLongueurMaxSaisie = 128
)

// motifVarRe recognizes the variables that can be substituted in a fixed
// password pattern: same variables as the identifier engine (`core/identifiers.py`).
var motifVarRe = regexp.MustCompile(`\{(P|N|AN|ANNEE|p\d+|n\d+)\}`)

// caracteresTokenInterdits matches `_INVALID_CHARS_RE` on the Python side:
// anything that is not an ASCII lowercase letter, a digit, ".", "_" or "-".
var caracteresTokenInterdits = regexp.MustCompile(`[^a-z0-9._-]`)

// sansAccents replaces the decomposable accented Latin letters with their
// base (equivalent of `strip_accents`, NFKD + removal of the diacritics).
// The letters that cannot be decomposed (ø, đ, ł…) are left as is: as on
// the Python side, the character filter then removes them.
func sansAccents(texte string) string {
	var b strings.Builder
	for _, r := range texte {
		if base, ok := tableAccents(r); ok {
			b.WriteString(base)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// tableAccents ties a decomposable Latin letter (lowercase) to its base.
func tableAccents(r rune) (string, bool) {
	base, ok := accentsLatins[r]
	return base, ok
}

// accentsLatins only holds the letters that NFKD really decomposes into a
// base letter followed by diacritics, which is what `strip_accents`
// removes. The letters without a decomposition (ø, đ, ł, ħ, ı, ŧ) are thus
// deliberately missing: `clean_token` removes them afterwards.
var accentsLatins = map[rune]string{
	'à': "a", 'á': "a", 'â': "a", 'ã': "a", 'ä': "a", 'å': "a", 'ā': "a", 'ă': "a", 'ą': "a",
	'ç': "c", 'ć': "c", 'ĉ': "c", 'ċ': "c", 'č': "c",
	'ď': "d",
	'è': "e", 'é': "e", 'ê': "e", 'ë': "e", 'ē': "e", 'ĕ': "e", 'ė': "e", 'ę': "e", 'ě': "e",
	'ĝ': "g", 'ğ': "g", 'ġ': "g", 'ģ': "g",
	'ĥ': "h",
	'ì': "i", 'í': "i", 'î': "i", 'ï': "i", 'ĩ': "i", 'ī': "i", 'ĭ': "i", 'į': "i",
	'ĵ': "j",
	'ķ': "k",
	'ĺ': "l", 'ļ': "l", 'ľ': "l", 'ŀ': "l",
	'ñ': "n", 'ń': "n", 'ņ': "n", 'ň': "n",
	'ò': "o", 'ó': "o", 'ô': "o", 'õ': "o", 'ö': "o", 'ō': "o", 'ŏ': "o", 'ő': "o",
	'ŕ': "r", 'ŗ': "r", 'ř': "r",
	'ś': "s", 'ŝ': "s", 'ş': "s", 'š': "s",
	'ţ': "t", 'ť': "t",
	'ù': "u", 'ú': "u", 'û': "u", 'ü': "u", 'ũ': "u", 'ū': "u", 'ŭ': "u", 'ů': "u", 'ű': "u", 'ų': "u",
	'ŵ': "w",
	'ý': "y", 'ÿ': "y", 'ŷ': "y",
	'ź': "z", 'ż': "z", 'ž': "z",
}

// CleanToken cleans a first or last name like `core/identifiers.py`:
// lowercase, without accents, apostrophes or spaces, and stripped of any
// character outside "a-z0-9._-".
func CleanToken(texte string) string {
	s := sansAccents(strings.ToLower(texte))
	s = strings.ReplaceAll(s, "'", "")
	s = strings.ReplaceAll(s, " ", "")
	return caracteresTokenInterdits.ReplaceAllString(s, "")
}

// RendreMotifMotDePasse substitutes the identifier variables in a fixed
// password pattern (`pattern_fixe`). Unlike the identifier engine, the
// pattern keeps its case and its literal characters (e.g. "Ecole{AN}!"
// gives "Ecole26!"): only the variables are replaced, after cleaning.
func RendreMotifMotDePasse(motif, prenom, nom string, annee int) string {
	prenomNet := CleanToken(prenom)
	nomNet := CleanToken(nom)
	anneeTexte := strconv.Itoa(annee)
	if len(anneeTexte) > 2 {
		anneeTexte = anneeTexte[len(anneeTexte)-2:]
	}
	return motifVarRe.ReplaceAllStringFunc(motif, func(m string) string {
		token := motifVarRe.FindStringSubmatch(m)[1]
		switch {
		case token == "P":
			return prenomNet
		case token == "N":
			return nomNet
		case token == "ANNEE":
			return strconv.Itoa(annee)
		case token == "AN":
			return anneeTexte
		case strings.HasPrefix(token, "p"):
			return tronquerRunes(prenomNet, token[1:])
		case strings.HasPrefix(token, "n"):
			return tronquerRunes(nomNet, token[1:])
		}
		return m
	})
}

// RenderTemplate renders an identifier or mail address template:
// the variables {P} {N} {pN} {nN} {ANNEE} {AN} are replaced, then the
// result is cleaned (lowercase, without accents or foreign characters),
// exactly like `identifiers.render_template` on the Python side.
func RenderTemplate(gabarit, prenom, nom string, annee int) string {
	return rendreTemplate(gabarit, prenom, nom, annee, "", 0)
}

// tronquerRunes keeps the first n characters (equivalent of Python's `s[:n]`).
func tronquerRunes(s, nTexte string) string {
	n, err := strconv.Atoi(nTexte)
	if err != nil || n < 0 {
		return s
	}
	runes := []rune(s)
	if n >= len(runes) {
		return s
	}
	return string(runes[:n])
}

// GenererMotDePasse applies the password policy: a fixed pattern is
// rendered with the identifier variables if it is set, otherwise a random
// password is generated. Equivalent of `passwords.generate_password`.
func (c *AppConfig) GenererMotDePasse(policy models.PasswordPolicy, prenom, nom string) (string, error) {
	if policy.PatternFixe != "" {
		return RendreMotifMotDePasse(policy.PatternFixe, prenom, nom, time.Now().Year()), nil
	}
	return c.GeneratePassword(policy)
}

// ValiderMotDePasse checks a password chosen by a user and returns the
// list of the requirements not met (empty = valid), in
// French. The fixed pattern does not count: it only serves to *generate*
// passwords. The `interdits` values (identifier, name…) are
// compared ignoring case.
// Equivalent of `passwords.validate_password`.
func ValiderMotDePasse(policy models.PasswordPolicy, motDePasse string, interdits ...string) []string {
	if motDePasse == "" {
		return []string{"Le mot de passe est obligatoire."}
	}

	var erreurs []string
	minimum := MdpLongueurMin
	if policy.Longueur > minimum {
		minimum = policy.Longueur
	}
	longueur := utf8.RuneCountInString(motDePasse)
	if longueur < minimum {
		erreurs = append(erreurs, fmt.Sprintf(
			"Le mot de passe doit contenir au moins %d caractères.", minimum))
	}
	if longueur > MdpLongueurMaxSaisie {
		erreurs = append(erreurs, fmt.Sprintf(
			"Le mot de passe ne doit pas dépasser %d caractères.", MdpLongueurMaxSaisie))
	}
	if policy.Majuscules && !contientRune(motDePasse, unicode.IsUpper) {
		erreurs = append(erreurs, "Le mot de passe doit contenir au moins une majuscule.")
	}
	if policy.Chiffres && !contientRune(motDePasse, unicode.IsDigit) {
		erreurs = append(erreurs, "Le mot de passe doit contenir au moins un chiffre.")
	}
	if policy.CaracteresSpeciaux && !contientRune(motDePasse, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		erreurs = append(erreurs, "Le mot de passe doit contenir au moins un caractère spécial.")
	}

	minuscule := strings.ToLower(motDePasse)
	for _, candidat := range interdits {
		if strings.TrimSpace(candidat) != "" &&
			minuscule == strings.ToLower(strings.TrimSpace(candidat)) {
			erreurs = append(erreurs,
				"Le mot de passe ne doit pas être identique à votre identifiant.")
			break
		}
	}
	return erreurs
}

// contientRune tells whether the string holds at least one character that
// satisfies the predicate.
func contientRune(texte string, predicat func(rune) bool) bool {
	for _, r := range texte {
		if predicat(r) {
			return true
		}
	}
	return false
}
