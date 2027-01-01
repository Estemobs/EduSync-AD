package config

import (
	"strconv"
	"testing"

	"github.com/estemobs/EduSync-AD/internal/models"
)

// exemplesPredefinis repeats the table "Génération des identifiants — Formats
// prédéfinis" (Thomas Martin) of the specification, identical to the Python test
// `tests/core/test_identifiers.py`.
var exemplesPredefinis = []struct {
	format  string
	attendu string
}{
	{"prenom", "thomas"},
	{"nom", "martin"},
	{"prenomnom", "thomasmartin"},
	{"nomprenom", "martinthomas"},
	{"prenom.nom", "thomas.martin"},
	{"nom.prenom", "martin.thomas"},
	{"p.nom", "t.martin"},
	{"nom.p", "martin.t"},
	{"pnom", "tmartin"},
	{"nomp", "martint"},
	{"pp.nom", "th.martin"},
	{"ppp.nom", "tho.martin"},
	{"nom.pp", "martin.th"},
	{"nom.ppp", "martin.tho"},
	{"prenom.nnn", "thomas.mar"},
	{"prenom_nom", "thomas_martin"},
	{"nom_prenom", "martin_thomas"},
	{"prenomNom", "thomasMartin"},
	{"NomPrenom", "MartinThomas"},
}

func TestFormatsPredefinis(t *testing.T) {
	for _, cas := range exemplesPredefinis {
		moteur := MoteurIdentifiants{Format: cas.format}
		if obtenu := moteur.IdentifiantBase("Thomas", "Martin"); obtenu != cas.attendu {
			t.Errorf("format %q : obtenu %q, attendu %q", cas.format, obtenu, cas.attendu)
		}
	}
}

func TestPresetsIdentifiantsCouvrentLesExemples(t *testing.T) {
	index := map[string]bool{}
	for _, format := range PresetsIdentifiants {
		index[format] = true
	}
	for _, cas := range exemplesPredefinis {
		if !index[cas.format] {
			t.Errorf("format %q absent de PresetsIdentifiants", cas.format)
		}
	}
	for _, format := range PresetsIdentifiantsCamel {
		if !index[format] {
			t.Errorf("format camel %q absent de PresetsIdentifiants", format)
		}
	}
}

func TestStripAccents(t *testing.T) {
	if got := StripAccents("Éléonore"); got != "Eleonore" {
		t.Errorf("StripAccents(Éléonore) = %q", got)
	}
	if got := StripAccents("François"); got != "Francois" {
		t.Errorf("StripAccents(François) = %q", got)
	}
}

func TestCleanTokenIdentifiants(t *testing.T) {
	cas := []struct{ entree, attendu string }{
		{"O'Brien", "obrien"},
		{"Jean Paul", "jeanpaul"},
		{"Renée", "renee"},
		{"Müller!", "muller"},
		{"Jean-Pierre", "jean-pierre"}, // the hyphen is kept
	}
	for _, c := range cas {
		if got := CleanToken(c.entree); got != c.attendu {
			t.Errorf("CleanToken(%q) = %q, attendu %q", c.entree, got, c.attendu)
		}
	}
}

func TestModelesPersonnalises(t *testing.T) {
	cas := []struct {
		format  string
		annee   int
		attendu string
	}{
		{"eleve.{p1}.{N}", 0, "eleve.t.martin"},
		{"{p1}{N}{AN}", 2025, "tmartin25"},
		{"{P}.{n3}", 0, "thomas.mar"},
	}
	for _, c := range cas {
		moteur := MoteurIdentifiants{Format: c.format, Annee: c.annee}
		if got := moteur.IdentifiantBase("Thomas", "Martin"); got != c.attendu {
			t.Errorf("format %q : obtenu %q, attendu %q", c.format, got, c.attendu)
		}
	}
}

func TestRenderTemplatePartageAvecLeMoteur(t *testing.T) {
	// RenderTemplate (password patterns and mail addresses) must give the
	// same result as the identifier engine for the same pattern.
	if got := RenderTemplate("{P}.{N}", "Thomas", "Martin", 2025); got != "thomas.martin" {
		t.Errorf("RenderTemplate = %q", got)
	}
	if got := RenderTemplate("{p1}{N}{AN}", "Thomas", "Martin", 2025); got != "tmartin25" {
		t.Errorf("RenderTemplate = %q", got)
	}
}

func TestPrenomCompose(t *testing.T) {
	premier := MoteurIdentifiants{Format: "prenom.nom", ReglePrenomCompose: models.PrenomPremierPrenom}
	if got := premier.IdentifiantBase("Jean-Pierre", "Dupont"); got != "jean.dupont" {
		t.Errorf("premier prénom : %q", got)
	}
	concat := MoteurIdentifiants{Format: "prenom.nom", ReglePrenomCompose: models.PrenomConcatenation}
	if got := concat.IdentifiantBase("Jean-Pierre", "Dupont"); got != "jeanpierre.dupont" {
		t.Errorf("concaténation : %q", got)
	}
	// Truncation gives the same result as "first name only" (like Python).
	tronc := MoteurIdentifiants{Format: "prenom.nom", ReglePrenomCompose: models.PrenomTroncature}
	if got := tronc.IdentifiantBase("Jean-Pierre", "Dupont"); got != "jean.dupont" {
		t.Errorf("troncature : %q", got)
	}
}

// ensemble builds the index of the identifiers already taken.
func ensemble(valeurs ...string) map[string]bool {
	index := make(map[string]bool, len(valeurs))
	for _, valeur := range valeurs {
		index[valeur] = true
	}
	return index
}

func TestDoublonSuffixeNumerique(t *testing.T) {
	moteur := MoteurIdentifiants{Format: "prenom.nom"}
	identifiant, doublon, err := moteur.GenererUnique("Thomas", "Martin",
		ensemble("thomas.martin", "thomas.martin2"))
	if err != nil {
		t.Fatal(err)
	}
	if identifiant != "thomas.martin3" || !doublon {
		t.Fatalf("obtenu %q (doublon=%v)", identifiant, doublon)
	}
}

func TestDoublonSuffixeNumeriqueSeparateur(t *testing.T) {
	moteur := MoteurIdentifiants{
		Format:            "prenom.nom",
		RegleDoublon:      models.DoublonSuffixeNumeriqueSep,
		SeparateurDoublon: "-",
	}
	identifiant, doublon, err := moteur.GenererUnique("Thomas", "Martin", ensemble("thomas.martin"))
	if err != nil {
		t.Fatal(err)
	}
	if identifiant != "thomas.martin-2" || !doublon {
		t.Fatalf("obtenu %q (doublon=%v)", identifiant, doublon)
	}
}

func TestDoublonPrefixeNumerique(t *testing.T) {
	moteur := MoteurIdentifiants{Format: "prenom.nom", RegleDoublon: models.DoublonPrefixeNumerique}
	identifiant, doublon, err := moteur.GenererUnique("Thomas", "Martin", ensemble("thomas.martin"))
	if err != nil {
		t.Fatal(err)
	}
	if identifiant != "2.thomas.martin" || !doublon {
		t.Fatalf("obtenu %q (doublon=%v)", identifiant, doublon)
	}
}

func TestDoublonLettresPrenom(t *testing.T) {
	moteur := MoteurIdentifiants{Format: "p.nom", RegleDoublon: models.DoublonLettresPrenom}
	identifiant, doublon, err := moteur.GenererUnique("Thomas", "Martin",
		ensemble("t.martin", "th.martin"))
	if err != nil {
		t.Fatal(err)
	}
	if identifiant != "tho.martin" || !doublon {
		t.Fatalf("obtenu %q (doublon=%v)", identifiant, doublon)
	}
}

func TestDoublonLettresNom(t *testing.T) {
	moteur := MoteurIdentifiants{Format: "prenom.nnn", RegleDoublon: models.DoublonLettresNom}
	identifiant, doublon, err := moteur.GenererUnique("Thomas", "Martin", ensemble("thomas.mar"))
	if err != nil {
		t.Fatal(err)
	}
	if identifiant != "thomas.mart" || !doublon {
		t.Fatalf("obtenu %q (doublon=%v)", identifiant, doublon)
	}
}

func TestDoublonLettresSansVariableDePrefixe(t *testing.T) {
	// The pattern "{P}.{N}" holds no {pN}: the "letters" rule must
	// fall back on a numeric suffix, as on the Python side.
	moteur := MoteurIdentifiants{Format: "prenom.nom", RegleDoublon: models.DoublonLettresPrenom}
	identifiant, doublon, err := moteur.GenererUnique("Thomas", "Martin", ensemble("thomas.martin"))
	if err != nil {
		t.Fatal(err)
	}
	if identifiant != "thomas.martin2" || !doublon {
		t.Fatalf("obtenu %q (doublon=%v)", identifiant, doublon)
	}
}

func TestDoublonAnneeSuffixe(t *testing.T) {
	moteur := MoteurIdentifiants{Format: "prenom.nom", RegleDoublon: models.DoublonAnneeSuffixe, Annee: 2025}
	identifiant, doublon, err := moteur.GenererUnique("Thomas", "Martin", ensemble("thomas.martin"))
	if err != nil {
		t.Fatal(err)
	}
	if identifiant != "thomas.martin2025" || !doublon {
		t.Fatalf("obtenu %q (doublon=%v)", identifiant, doublon)
	}
}

func TestSansDoublon(t *testing.T) {
	moteur := MoteurIdentifiants{Format: "prenom.nom"}
	identifiant, doublon, err := moteur.GenererUnique("Thomas", "Martin", ensemble())
	if err != nil {
		t.Fatal(err)
	}
	if identifiant != "thomas.martin" || doublon {
		t.Fatalf("obtenu %q (doublon=%v)", identifiant, doublon)
	}
}

// The sAMAccountName is limited to 20 characters by Active Directory itself
// (pre-Windows 2000 SAM constraint, not configurable), found while testing
// against a real AD ("Thérèse Müller-Özdemir" → 21 characters).
func TestTroncatureLimiteSAM(t *testing.T) {
	moteur := MoteurIdentifiants{Format: "prenom.nom"}
	identifiant := moteur.IdentifiantBase("Thérèse", "Müller-Özdemir")
	if identifiant != "therese.muller-ozdem" {
		t.Fatalf("identifiant = %q", identifiant)
	}
	if len(identifiant) > LongueurMaxIdentifiant {
		t.Fatalf("longueur = %d", len(identifiant))
	}
}

func TestDoublonNumeriqueResteDansLaLimiteSAM(t *testing.T) {
	moteur := MoteurIdentifiants{Format: "prenom.nom"}
	base := moteur.IdentifiantBase("Thérèse", "Müller-Özdemir")
	identifiant, doublon, err := moteur.GenererUnique("Thérèse", "Müller-Özdemir", ensemble(base))
	if err != nil {
		t.Fatal(err)
	}
	if !doublon {
		t.Fatal("doublon attendu")
	}
	if len(identifiant) > LongueurMaxIdentifiant {
		t.Fatalf("longueur = %d (%q)", len(identifiant), identifiant)
	}
	// The suffix must never be cut by the truncation (otherwise
	// the identifier would fall back on `base`, already taken).
	if identifiant[len(identifiant)-1] != '2' {
		t.Fatalf("identifiant = %q, doit se terminer par « 2 »", identifiant)
	}
	if identifiant == base {
		t.Fatal("identifiant confondu avec la base")
	}
}

func TestGenererUniqueRemonteUneErreurQuandToutEstPris(t *testing.T) {
	// All the candidates are taken: the engine must return an error rather
	// than an identifier already in use.
	moteur := MoteurIdentifiants{Format: "prenom.nom"}
	existants := ensemble("thomas.martin")
	for n := 2; n < 1000; n++ {
		existants["thomas.martin"+strconv.Itoa(n)] = true
	}
	if _, _, err := moteur.GenererUnique("Thomas", "Martin", existants); err == nil {
		t.Fatal("une erreur est attendue quand tous les candidats sont pris")
	}
}

func TestGenerateEmailEtIdentifiantDepuisConfig(t *testing.T) {
	cfg := DefaultAppConfig()
	if got := cfg.GenerateIdentifiant("Thomas", "Martin", models.AccountEleve); got != "thomas.martin" {
		t.Errorf("élève : %q", got)
	}
	// The default staff format is "p.nom" (preset → "t.martin").
	if got := cfg.GenerateIdentifiant("Thomas", "Martin", models.AccountPersonnel); got != "t.martin" {
		t.Errorf("personnel : %q", got)
	}
	if got := cfg.GenerateEmail("Thomas", "Martin", "lycee.fr"); got != "thomas.martin@lycee.fr" {
		t.Errorf("mail : %q", got)
	}
	// The compound first name rule applies to the mail address.
	cfg.ReglePrenomCompose = models.PrenomConcatenation
	if got := cfg.GenerateEmail("Jean-Pierre", "Dupont", "lycee.fr"); got != "jeanpierre.dupont@lycee.fr" {
		t.Errorf("mail composé : %q", got)
	}
}

func TestV1Identifier(t *testing.T) {
	m := MoteurIdentifiants{Format: "prenom.nom"}
	for last, want := range map[string]string{"Œuvrard": "jean.uvrard", "Weiß": "jean.wei", "Élan": "", "Martin": ""} {
		if got := m.V1Identifier("Jean", last); got != want {
			t.Errorf("V1Identifier(%q) = %q, want %q", last, got, want)
		}
	}
}
