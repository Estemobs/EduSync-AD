package ad

import (
	"strings"
	"testing"
)

func TestGeneratedPasswordNeverStartsAFormula(t *testing.T) {
	p := PasswordPolicy{Length: 12, RequireUppercase: true, RequireDigits: true, RequireSpecial: true}
	for range 3000 {
		pwd, err := p.Generate()
		if err != nil {
			t.Fatal(err)
		}
		if strings.ContainsRune("=+-@", rune(pwd[0])) {
			t.Fatalf("%q would be read as a formula", pwd)
		}
	}
}
