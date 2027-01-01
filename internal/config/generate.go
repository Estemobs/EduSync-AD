// This file provides the helpers that generate identifiers, passwords and
// mail addresses, as well as the duplicate resolution. The identifier
// engine itself (predefined formats, free patterns, duplicate
// rules) is in `identifiers.go`.
package config

import (
	"crypto/rand"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/estemobs/EduSync-AD/internal/models"
)

// MoteurIdentifiants returns the identifier engine configured for an account
// type: student or staff format, duplicate rule, compound first name rule
// and current year.
func (c *AppConfig) MoteurIdentifiants(typeCompte models.AccountType) MoteurIdentifiants {
	format := c.IdentifiantFormatEleve
	if typeCompte == models.AccountPersonnel {
		format = c.IdentifiantFormatPersonnel
	}
	return MoteurIdentifiants{
		Format:             format,
		RegleDoublon:       c.RegleDoublons,
		ReglePrenomCompose: c.ReglePrenomCompose,
		Annee:              time.Now().Year(),
	}
}

// GenerateIdentifiant creates an identifier following the configured format,
// without duplicate resolution. To take the identifiers already taken into
// account, use `MoteurIdentifiants(...).GenererUnique(...)`.
func (c *AppConfig) GenerateIdentifiant(prenom, nom string, typeCompte models.AccountType) string {
	return c.MoteurIdentifiants(typeCompte).IdentifiantBase(prenom, nom)
}

// GenerateEmail generates a mail address following `format_mail`: the local
// part goes through the same pattern engine as the identifiers ({P}, {N}, {p1},
// {n1}, {AN}, {ANNEE}), the compound first name being first reduced by the
// configured rule.
func (c *AppConfig) GenerateEmail(prenom, nom, domaine string) string {
	modele := c.FormatMail
	if modele == "" {
		modele = "{P}.{N}"
	}
	prenomNet := CleanToken(AppliquerReglePrenomCompose(prenom, c.ReglePrenomCompose))
	nomNet := CleanToken(nom)
	locale := RenderTemplate(modele, prenomNet, nomNet, time.Now().Year())
	return locale + "@" + domaine
}

// ResolveDuplicate resolves a conflict on a value already computed (identifier
// or local part of a mail address) following the configured rule.
//
// The 20-character limit of the sAMAccountName does not apply here: it is
// applied upstream by the identifier engine, and mail addresses are not
// subject to it. The "letters" rules fall back on a numeric suffix,
// for lack of a first/last name to lengthen a prefix (same fallback as Python).
func (c *AppConfig) ResolveDuplicate(base string, existants []string, regle models.DoublonRule) (string, bool) {
	index := make(map[string]bool, len(existants))
	for _, valeur := range existants {
		index[strings.ToLower(valeur)] = true
	}
	if !index[strings.ToLower(base)] {
		return base, false
	}

	candidats := make([]string, 0, 1000)
	if regle == models.DoublonAnneeSuffixe {
		candidats = append(candidats, base+strconv.Itoa(time.Now().Year()))
	}
	for n := 2; n < 1000; n++ {
		switch regle {
		case models.DoublonPrefixeNumerique:
			candidats = append(candidats, strconv.Itoa(n)+"."+base)
		case models.DoublonSuffixeNumeriqueSep:
			candidats = append(candidats, base+"-"+strconv.Itoa(n))
		default:
			candidats = append(candidats, base+strconv.Itoa(n))
		}
	}
	for _, candidat := range candidats {
		if !index[strings.ToLower(candidat)] {
			return candidat, true
		}
	}
	return base, false
}

// GeneratePassword generates a password following the policy.
func (c *AppConfig) GeneratePassword(policy models.PasswordPolicy) (string, error) {
	const (
		lower     = "abcdefghijklmnopqrstuvwxyz"
		upper     = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
		digits    = "0123456789"
		special   = "!@#$%^&*"
		ambiguous = "Il1O0"
	)

	var charset strings.Builder
	var required []string

	// Lowercase is always required: uppercase + digits alone is only two
	// character classes, which the AD complexity rule refuses.
	charset.WriteString(lower)
	required = append(required, lower)
	if policy.Majuscules {
		charset.WriteString(upper)
		required = append(required, upper)
	}
	if policy.Chiffres {
		charset.WriteString(digits)
		required = append(required, digits)
	}
	if policy.CaracteresSpeciaux {
		charset.WriteString(special)
		required = append(required, special)
	}

	chars := charset.String()
	if len(chars) == 0 {
		chars = lower
	}

	// Minimum length
	length := policy.Longueur
	if length < 8 {
		length = 8
	}
	if length > 64 {
		length = 64
	}

	// Generate while making sure there is at least one of each required kind
	var password strings.Builder
	for _, req := range required {
		idx, _ := rand.Int(rand.Reader, big.NewInt(int64(len(req))))
		password.WriteByte(req[idx.Int64()])
	}

	// Fill up
	for password.Len() < length {
		idx, _ := rand.Int(rand.Reader, big.NewInt(int64(len(chars))))
		c := chars[idx.Int64()]
		// Avoid ambiguous characters
		if strings.ContainsRune(ambiguous, rune(c)) {
			continue
		}
		password.WriteByte(c)
	}

	// Shuffle (Fisher-Yates)
	pw := []rune(password.String())
	for i := len(pw) - 1; i > 0; i-- {
		j, _ := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		pw[i], pw[j.Int64()] = pw[j.Int64()], pw[i]
	}

	// A spreadsheet reads a cell that starts like this as a formula: the
	// exported password would be wrong.
	if strings.ContainsRune("=+-@", pw[0]) {
		return c.GeneratePassword(policy)
	}
	return string(pw), nil
}

// SanitizeDNPart cleans a string to be used in a DN (CN, OU, etc.).
var dnInvalidChars = regexp.MustCompile(`[<>,;=+"]`)

func SanitizeDNPart(s string) string {
	s = strings.TrimSpace(s)
	s = dnInvalidChars.ReplaceAllString(s, "")
	return s
}

// BuildUserDN builds the full DN of a user.
func BuildUserDN(cn, ou string) string {
	return "CN=" + SanitizeDNPart(cn) + "," + ou
}

// DomaineToBaseDN converts "EDUSYNC.LOCAL" → "DC=EDUSYNC,DC=LOCAL".
func DomaineToBaseDN(domaine string) string {
	parts := strings.Split(domaine, ".")
	var dns []string
	for _, p := range parts {
		dns = append(dns, "DC="+p)
	}
	return strings.Join(dns, ",")
}
