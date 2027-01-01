package config

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/estemobs/EduSync-AD/internal/models"
)

// ─── Identifier generation engine (§4 of the specification) ─────────────────
//
// A single pattern engine handles the predefined formats (table p.5-6) and the
// free custom format. The predefined formats are themselves patterns
// (e.g. "prenom.nom" → "{P}.{N}"), except "prenomNom" and "NomPrenom", which
// use letter case (camelCase), impossible to express with the documented
// variables, and are thus handled separately.
//
// Faithful port of `core/identifiers.py`: same formats, same duplicate
// rules, same length limit for the sAMAccountName.

// LongueurMaxIdentifiant is the limit of the sAMAccountName (pre-Windows 2000
// logon name). It comes from the SAM database of Active Directory itself,
// a historical constraint that cannot be configured: a longer identifier
// is refused by the domain controller with an unhelpful error.
// It is thus truncated here rather than letting a format/name that is too long pass.
const LongueurMaxIdentifiant = 20

// PresetsIdentifiants lists the predefined formats, in the order of the
// specification (table "Génération des identifiants — Formats prédéfinis").
var PresetsIdentifiants = []string{
	"prenom",
	"nom",
	"prenomnom",
	"nomprenom",
	"prenom.nom",
	"nom.prenom",
	"p.nom",
	"nom.p",
	"pnom",
	"nomp",
	"pp.nom",
	"ppp.nom",
	"nom.pp",
	"nom.ppp",
	"prenom.nnn",
	"prenom_nom",
	"nom_prenom",
	"prenomNom",
	"NomPrenom",
}

// PresetsIdentifiantsCamel lists the predefined camelCase formats.
var PresetsIdentifiantsCamel = []string{"prenomNom", "NomPrenom"}

// modelesIdentifiants ties each predefined format to its pattern.
var modelesIdentifiants = map[string]string{
	"prenom":     "{P}",
	"nom":        "{N}",
	"prenomnom":  "{P}{N}",
	"nomprenom":  "{N}{P}",
	"prenom.nom": "{P}.{N}",
	"nom.prenom": "{N}.{P}",
	"p.nom":      "{p1}.{N}",
	"nom.p":      "{N}.{p1}",
	"pnom":       "{p1}{N}",
	"nomp":       "{N}{p1}",
	"pp.nom":     "{p2}.{N}",
	"ppp.nom":    "{p3}.{N}",
	"nom.pp":     "{N}.{p2}",
	"nom.ppp":    "{N}.{p3}",
	"prenom.nnn": "{P}.{n3}",
	"prenom_nom": "{P}_{N}",
	"nom_prenom": "{N}_{P}",
}

// presetsCamelIndex indexes the camelCase formats for an O(1) test.
var presetsCamelIndex = func() map[string]bool {
	index := make(map[string]bool, len(PresetsIdentifiantsCamel))
	for _, preset := range PresetsIdentifiantsCamel {
		index[preset] = true
	}
	return index
}()

// separatorPrenomCompose splits a compound first name on hyphens and
// spaces (several consecutive separators count as one).
var separatorPrenomCompose = regexp.MustCompile(`[-\s]+`)

// accentsLatinsMaj derives the accented capitals of `accentsLatins`: as on
// the Python side (`strip_accents` goes through NFKD), the mapping is the
// same whatever the case.
var accentsLatinsMaj = func() map[rune]string {
	table := make(map[rune]string, len(accentsLatins))
	for lettre, base := range accentsLatins {
		majuscule := unicode.ToUpper(lettre)
		if majuscule != lettre {
			table[majuscule] = strings.ToUpper(base)
		}
	}
	return table
}()

// StripAccents replaces the decomposable accented Latin letters with their
// base and keeps the case (equivalent of `strip_accents`).
func StripAccents(texte string) string {
	var b strings.Builder
	for _, r := range texte {
		switch {
		case accentsLatins[r] != "":
			b.WriteString(accentsLatins[r])
		case accentsLatinsMaj[r] != "":
			b.WriteString(accentsLatinsMaj[r])
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// AppliquerReglePrenomCompose applies the compound first name rule to the raw
// first name (before cleaning).
func AppliquerReglePrenomCompose(prenomBrut string, regle models.PrenomComposeRule) string {
	parties := []string{}
	for _, partie := range separatorPrenomCompose.Split(strings.TrimSpace(prenomBrut), -1) {
		if partie != "" {
			parties = append(parties, partie)
		}
	}
	if len(parties) == 0 {
		return prenomBrut
	}
	if regle == models.PrenomConcatenation {
		return strings.Join(parties, "")
	}
	// First name only and truncation both end up keeping only what
	// comes before the first separator (hyphen or space).
	return parties[0]
}

// rendreTemplate renders a pattern, optionally forcing the length of the
// {pN} prefixes (override == "p") or {nN} (override == "n").
func rendreTemplate(motif, prenom, nom string, annee int, override string, longueur int) string {
	rendu := motifVarRe.ReplaceAllStringFunc(motif, func(motifTrouve string) string {
		token := motifVarRe.FindStringSubmatch(motifTrouve)[1]
		switch {
		case token == "P":
			return prenom
		case token == "N":
			return nom
		case token == "ANNEE":
			return strconv.Itoa(annee)
		case token == "AN":
			return deuxDerniersChiffres(strconv.Itoa(annee))
		case strings.HasPrefix(token, "p"):
			return premiersCaracteres(prenom, longueurPrefixe(token, "p", override, longueur))
		case strings.HasPrefix(token, "n"):
			return premiersCaracteres(nom, longueurPrefixe(token, "n", override, longueur))
		}
		return motifTrouve
	})
	return CleanToken(rendu)
}

// longueurPrefixe computes the effective length of a {pN}/{nN} prefix.
func longueurPrefixe(token, famille, override string, longueur int) int {
	if override == famille {
		return longueur
	}
	valeur, err := strconv.Atoi(token[1:])
	if err != nil || valeur < 0 {
		return 0
	}
	return valeur
}

// deuxDerniersChiffres returns the last two characters of a year.
func deuxDerniersChiffres(annee string) string {
	if len(annee) > 2 {
		return annee[len(annee)-2:]
	}
	return annee
}

// premiersCaracteres returns at most the first `longueur` characters.
func premiersCaracteres(texte string, longueur int) string {
	if longueur <= 0 {
		return ""
	}
	runes := []rune(texte)
	if len(runes) <= longueur {
		return texte
	}
	return string(runes[:longueur])
}

// tronquerIdentifiant brings an identifier back to the SAM limit.
func tronquerIdentifiant(identifiant string) string {
	if len(identifiant) <= LongueurMaxIdentifiant {
		return identifiant
	}
	return identifiant[:LongueurMaxIdentifiant]
}

// tronquerAvecSuffixe truncates `base` (not the suffix) so that `base+suffixe`
// fits within the limit: a disambiguation suffix must never be cut by a
// naive truncation at the end of the string, which would cancel the
// duplicate resolution it is meant to bring.
func tronquerAvecSuffixe(base, suffixe string) string {
	place := LongueurMaxIdentifiant - len(suffixe)
	if place < 1 {
		return tronquerIdentifiant(suffixe)
	}
	return base[:min(place, len(base))] + suffixe
}

// majusculePremiere capitalizes the first character (safe on an empty string).
func majusculePremiere(texte string) string {
	if texte == "" {
		return ""
	}
	return strings.ToUpper(texte[:1]) + texte[1:]
}

// identifiantCamel applies the camelCase formats ("prenomNom", "NomPrenom").
func identifiantCamel(format, prenom, nom string) string {
	switch format {
	case "prenomNom":
		return prenom + majusculePremiere(nom)
	case "NomPrenom":
		return majusculePremiere(nom) + majusculePremiere(prenom)
	}
	return prenom + nom
}

// MoteurIdentifiants generates the identifiers following a format and a
// duplicate rule. The fields left at zero take the Python values:
// duplicate rule "suffixe_numerique", compound first name rule
// "premier_prenom", separator "-", current year.
type MoteurIdentifiants struct {
	Format             string
	RegleDoublon       models.DoublonRule
	ReglePrenomCompose models.PrenomComposeRule
	SeparateurDoublon  string
	Annee              int
}

// ReglePrenomComposeEffective returns the compound first name rule applied.
func (m MoteurIdentifiants) ReglePrenomComposeEffective() models.PrenomComposeRule {
	if m.ReglePrenomCompose == "" {
		return models.PrenomPremierPrenom
	}
	return m.ReglePrenomCompose
}

// regleDoublon returns the duplicate rule applied.
func (m MoteurIdentifiants) regleDoublon() models.DoublonRule {
	if m.RegleDoublon == "" {
		return models.DoublonSuffixeNumerique
	}
	return m.RegleDoublon
}

// separateur returns the duplicate separator applied.
func (m MoteurIdentifiants) separateur() string {
	if m.SeparateurDoublon == "" {
		return "-"
	}
	return m.SeparateurDoublon
}

// anneeEffective returns the year used by the {AN}/{ANNEE} variables.
func (m MoteurIdentifiants) anneeEffective() int {
	if m.Annee != 0 {
		return m.Annee
	}
	return time.Now().Year()
}

// estCamel tells whether the format is a camelCase preset.
func (m MoteurIdentifiants) estCamel() bool {
	return presetsCamelIndex[m.Format]
}

// modele returns the effective pattern of the format (the format itself if it
// is not a known preset: free custom format).
func (m MoteurIdentifiants) modele() string {
	if modele, ok := modelesIdentifiants[m.Format]; ok {
		return modele
	}
	return m.Format
}

// parties cleans the first name (after the compound first name rule) and the last name.
func (m MoteurIdentifiants) parties(prenomBrut, nomBrut string) (string, string) {
	prenom := CleanToken(AppliquerReglePrenomCompose(prenomBrut, m.ReglePrenomComposeEffective()))
	nom := CleanToken(nomBrut)
	return prenom, nom
}

// IdentifiantBase returns the identifier without duplicate resolution.
func (m MoteurIdentifiants) IdentifiantBase(prenomBrut, nomBrut string) string {
	prenom, nom := m.parties(prenomBrut, nomBrut)
	if m.estCamel() {
		return tronquerIdentifiant(identifiantCamel(m.Format, prenom, nom))
	}
	return tronquerIdentifiant(rendreTemplate(m.modele(), prenom, nom, m.anneeEffective(), "", 0))
}

// lettersDroppedByV1 removes the letters that version 1.x left out of the
// identifiers.
var lettersDroppedByV1 = strings.NewReplacer("œ", "", "Œ", "", "æ", "", "Æ", "", "ø", "", "Ø", "",
	"ł", "", "Ł", "", "đ", "", "Đ", "", "ß", "", "ẞ", "")

// V1Identifier returns the identifier that version 1.x gave to a user, or an
// empty string when it is the same as today.
func (m MoteurIdentifiants) V1Identifier(firstName, lastName string) string {
	first, last := lettersDroppedByV1.Replace(firstName), lettersDroppedByV1.Replace(lastName)
	if first == firstName && last == lastName {
		return ""
	}
	return m.IdentifiantBase(first, last)
}

// GenererUnique returns (identifier, duplicateResolved) for a user, while
// avoiding the identifiers already in use (`existants`, compared ignoring case).
func (m MoteurIdentifiants) GenererUnique(prenomBrut, nomBrut string,
	existants map[string]bool) (string, bool, error) {
	index := make(map[string]bool, len(existants))
	for identifiant := range existants {
		index[strings.ToLower(identifiant)] = true
	}

	base := m.IdentifiantBase(prenomBrut, nomBrut)
	if !index[strings.ToLower(base)] {
		return base, false, nil
	}

	prenom, nom := m.parties(prenomBrut, nomBrut)
	for _, candidat := range m.candidatsDoublon(base, prenom, nom) {
		if !index[strings.ToLower(candidat)] {
			return candidat, true, nil
		}
	}
	return "", false, fmt.Errorf(
		"config: cannot generate a unique identifier for %s %s", prenomBrut, nomBrut)
}

// candidatsDoublon enumerates the replacement identifiers following the rule.
func (m MoteurIdentifiants) candidatsDoublon(base, prenom, nom string) []string {
	switch m.regleDoublon() {
	case models.DoublonSuffixeNumerique:
		return suffixesNumeriques(base)
	case models.DoublonSuffixeNumeriqueSep:
		candidats := make([]string, 0, 998)
		for n := 2; n < 1000; n++ {
			candidats = append(candidats, tronquerAvecSuffixe(base, m.separateur()+strconv.Itoa(n)))
		}
		return candidats
	case models.DoublonPrefixeNumerique:
		candidats := make([]string, 0, 998)
		for n := 2; n < 1000; n++ {
			// Prefix: truncating the end of the string keeps the leading "{n}.",
			// so tronquerAvecSuffixe is not needed here.
			candidats = append(candidats, tronquerIdentifiant(strconv.Itoa(n)+"."+base))
		}
		return candidats
	case models.DoublonLettresPrenom:
		return append(m.candidatsLettres("p", base, prenom, nom), suffixesNumeriques(base)...)
	case models.DoublonLettresNom:
		return append(m.candidatsLettres("n", base, prenom, nom), suffixesNumeriques(base)...)
	case models.DoublonAnneeSuffixe:
		premier := tronquerAvecSuffixe(base, strconv.Itoa(m.anneeEffective()))
		return append([]string{premier}, suffixesNumeriques(base)...)
	}
	return suffixesNumeriques(base)
}

// suffixesNumeriques enumerates base+"2", base+"3", …
func suffixesNumeriques(base string) []string {
	candidats := make([]string, 0, 998)
	for n := 2; n < 1000; n++ {
		candidats = append(candidats, tronquerAvecSuffixe(base, strconv.Itoa(n)))
	}
	return candidats
}

// candidatsLettres lengthens the first name ("p") or last name ("n") prefix of
// the pattern, then falls back on numeric suffixes if the pattern has no
// matching prefix variable.
func (m MoteurIdentifiants) candidatsLettres(famille, base, prenom, nom string) []string {
	motif := m.modele()
	if m.estCamel() {
		return nil
	}
	recherche := regexp.MustCompile(`\{` + famille + `(\d+)\}`)
	trouve := recherche.FindStringSubmatch(motif)
	if trouve == nil {
		return nil
	}
	debut, err := strconv.Atoi(trouve[1])
	if err != nil {
		return nil
	}
	maximum := len([]rune(nom))
	if famille == "p" {
		maximum = len([]rune(prenom))
	}

	candidats := []string{}
	for longueur := debut + 1; longueur <= maximum; longueur++ {
		candidat := tronquerIdentifiant(
			rendreTemplate(motif, prenom, nom, m.anneeEffective(), famille, longueur))
		if candidat != base {
			candidats = append(candidats, candidat)
		}
	}
	return candidats
}
