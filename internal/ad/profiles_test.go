package ad

import (
	"errors"
	"testing"
)

func TestProfileTypeValide(t *testing.T) {
	cas := []struct {
		typ    ProfileType
		valide bool
	}{
		{ProfileTypeItinerant, true},
		{ProfileTypeLocal, true},
		{ProfileTypeObligatoire, true},
		{ProfileType("inconnu"), false},
	}
	for _, c := range cas {
		if c.typ.Valide() != c.valide {
			t.Errorf("ProfileType %q.Valide() = %v, expected %v", c.typ, !c.valide, c.valide)
		}
	}
}

func TestProfileParamsValidate(t *testing.T) {
	// DN manquant
	p := &ProfileParams{Type: ProfileTypeItinerant, Chemin: "\\\\srv\\profil\\%USERNAME%"}
	if err := p.Validate(); err == nil || !errors.Is(err, ErrUserDNManquant) {
		t.Errorf("Validate without DN: err=%v, expected ErrUserDNManquant", err)
	}

	// Type invalide
	p = &ProfileParams{UserDN: "CN=Test,OU=Users,DC=X", Type: "invalide", Chemin: "\\\\srv\\profil\\%USERNAME%"}
	if err := p.Validate(); err == nil || !errors.Is(err, ErrProfileTypeInvalide) {
		t.Errorf("Validate invalid type: err=%v, expected ErrProfileTypeInvalide", err)
	}

	// Missing path for roaming/mandatory
	p = &ProfileParams{UserDN: "CN=Test,OU=Users,DC=X", Type: ProfileTypeItinerant, Chemin: ""}
	if err := p.Validate(); err == nil || !errors.Is(err, ErrCheminProfilManquant) {
		t.Errorf("Validate empty path: err=%v, expected ErrCheminProfilManquant", err)
	}

	// Local without a path: valid
	p = &ProfileParams{UserDN: "CN=Test,OU=Users,DC=X", Type: ProfileTypeLocal, Chemin: ""}
	if err := p.Validate(); err != nil {
		t.Errorf("Validate local without a path: err=%v, expected nil", err)
	}

	// Valide complet
	p = &ProfileParams{UserDN: "CN=Test,OU=Users,DC=X", Type: ProfileTypeItinerant, Chemin: "\\\\srv\\profil\\%USERNAME%"}
	if err := p.Validate(); err != nil {
		t.Errorf("Validate complete: err=%v, expected nil", err)
	}
}

func TestProfileResolveVariables(t *testing.T) {
	cas := []struct {
		chemin  string
		sam     string
		ouNom   string
		attendu string
	}{
		{"\\\\srv\\profil\\%USERNAME%", "j.durand", "Eleves", "\\\\srv\\profil\\j.durand"},
		{"\\\\srv\\profil\\%SAM%", "j.durand", "Eleves", "\\\\srv\\profil\\j.durand"},
		{"\\\\srv\\profil\\%OU%\\%USERNAME%", "j.durand", "Eleves", "\\\\srv\\profil\\Eleves\\j.durand"},
		{"\\\\srv\\profils\\%USERNAME%.man", "j.durand", "Eleves", "\\\\srv\\profils\\j.durand.man"},
		{"chemin sans variable", "j.durand", "Eleves", "chemin sans variable"},
		{"", "j.durand", "Eleves", ""},
	}
	for _, c := range cas {
		got := resoudreVariables(c.chemin, c.sam, c.ouNom)
		if got != c.attendu {
			t.Errorf("resoudreVariables(%q, %q, %q) = %q, expected %q", c.chemin, c.sam, c.ouNom, got, c.attendu)
		}
	}
}

func TestProfileResolveVariablesVide(t *testing.T) {
	// Empty SAM → variable replaced with nothing
	if got := resoudreVariables("%USERNAME%", "", "Eleves"); got != "" {
		t.Errorf("resoudreVariables %%USERNAME%% empty = %q, expected %q", got, "")
	}
	// Empty OU → variable replaced with nothing
	if got := resoudreVariables("%OU%", "j.durand", ""); got != "" {
		t.Errorf("resoudreVariables %%OU%% empty = %q, expected %q", got, "")
	}
}
