package ad

import (
	"errors"
	"testing"
)

// TestHomeDirTypeValide checks the types of home directory.
func TestHomeDirTypeValide(t *testing.T) {
	cas := []struct {
		typ    HomeDirType
		valide bool
	}{
		{HomeDirTypeStandard, true},
		{HomeDirTypePersonnalise, true},
		{HomeDirType("inconnu"), false},
	}
	for _, c := range cas {
		if c.typ.Valide() != c.valide {
			t.Errorf("HomeDirType %q.Valide() = %v, expected %v", c.typ, !c.valide, c.valide)
		}
	}
}

// TestHomeDirParamsValidate checks the validation of the parameters.
func TestHomeDirParamsValidate(t *testing.T) {
	// DN manquant.
	p := &HomeDirParams{Type: HomeDirTypeStandard, Chemin: "\\\\srv\\homes\\%USERNAME%"}
	if err := p.Validate(); err == nil || !errors.Is(err, ErrUserDNManquant) {
		t.Errorf("Validate without DN: err=%v, expected ErrUserDNManquant", err)
	}

	// Type invalide.
	p = &HomeDirParams{UserDN: "CN=Test,OU=Users,DC=X", Type: "invalide", Chemin: "\\\\srv\\homes\\%USERNAME%"}
	if err := p.Validate(); err == nil || !errors.Is(err, ErrHomeDirTypeInvalide) {
		t.Errorf("Validate invalid type: err=%v, expected ErrHomeDirTypeInvalide", err)
	}

	// Empty path for standard/custom.
	p = &HomeDirParams{UserDN: "CN=Test,OU=Users,DC=X", Type: HomeDirTypeStandard, Chemin: ""}
	if err := p.Validate(); err == nil || !errors.Is(err, ErrCheminHomeDirManquant) {
		t.Errorf("Validate empty path: err=%v, expected ErrCheminHomeDirManquant", err)
	}

	// Invalid drive letter (more than one character).
	p = &HomeDirParams{UserDN: "CN=Test,OU=Users,DC=X", Type: HomeDirTypeStandard, Chemin: "\\\\srv\\homes\\%USERNAME%", LettreLecteur: "AB"}
	if err := p.Validate(); err == nil || !errors.Is(err, ErrLettreLecteurInvalide) {
		t.Errorf("Validate invalid letter: err=%v, expected ErrLettreLecteurInvalide", err)
	}

	// Valide complet.
	p = &HomeDirParams{UserDN: "CN=Test,OU=Users,DC=X", Type: HomeDirTypeStandard, Chemin: "\\\\srv\\homes\\%USERNAME%", LettreLecteur: "H"}
	if err := p.Validate(); err != nil {
		t.Errorf("Validate complete: err=%v, expected nil", err)
	}
}

// TestResoudreVariablesHomeDir checks the substitution of the variables.
func TestResoudreVariablesHomeDir(t *testing.T) {
	cas := []struct {
		chemin  string
		user    *User
		attendu string
	}{
		{
			"\\\\srv\\homes\\%USERNAME%",
			&User{SAMAccountName: "j.durand", DisplayName: "Jean Durand"},
			"\\\\srv\\homes\\j.durand",
		},
		{
			"\\\\srv\\homes\\%SAM%",
			&User{SAMAccountName: "j.durand", DisplayName: "Jean Durand"},
			"\\\\srv\\homes\\j.durand",
		},
		{
			"\\\\srv\\homes\\%FULLNAME%",
			&User{SAMAccountName: "j.durand", DisplayName: "Jean Durand"},
			"\\\\srv\\homes\\Jean Durand",
		},
		{
			"pas de variable",
			&User{SAMAccountName: "j.durand"},
			"pas de variable",
		},
	}
	for _, c := range cas {
		got := resoudreVariablesHomeDir(c.chemin, c.user)
		if got != c.attendu {
			t.Errorf("resoudreVariablesHomeDir(%q) = %q, expected %q", c.chemin, got, c.attendu)
		}
	}
}

// TestHomeDirBulkParamsValidate checks the bulk validation.
func TestHomeDirBulkParamsValidate(t *testing.T) {
	// Neither DN nor OU.
	p := &HomeDirBulkParams{}
	if err := p.Validate(); err == nil {
		t.Error("Validate without DN or OU should fail")
	}

	// With an OU only.
	p = &HomeDirBulkParams{OU: "OU=Users,DC=X", Type: HomeDirTypeStandard, Chemin: "\\\\srv\\homes\\%USERNAME%"}
	if err := p.Validate(); err != nil {
		t.Errorf("Validate with OU: err=%v, expected nil", err)
	}

	// With UserDNs only.
	p = &HomeDirBulkParams{UserDNs: []string{"CN=Test,OU=Users,DC=X"}, Type: HomeDirTypeStandard, Chemin: "\\\\srv\\homes\\%USERNAME%"}
	if err := p.Validate(); err != nil {
		t.Errorf("Validate with UserDNs: err=%v, expected nil", err)
	}
}
