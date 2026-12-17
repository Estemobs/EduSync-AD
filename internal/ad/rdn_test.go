package ad

import (
	"strings"
	"testing"
)

func TestRdnFromDN(t *testing.T) {
	for in, want := range map[string]string{
		"CN=Léa Martin,OU=Eleves,DC=a,DC=b":          "CN=Léa Martin",
		`CN=Martin\, Léa,OU=Eleves,DC=a`:             `CN=Martin\, Léa`,
		"OU=6A,OU=Eleves,DC=a":                       "OU=6A",
		"CN=Léa Martin (lea.martin2),OU=Eleves,DC=a": "CN=Léa Martin (lea.martin2)",
	} {
		if got := rdnFromDN(in); got != want {
			t.Errorf("rdnFromDN(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGenerateAlwaysHasLowercase(t *testing.T) {
	p := PasswordPolicy{Length: 8, RequireUppercase: true, RequireDigits: true}
	for i := 0; i < 500; i++ {
		pwd, err := p.Generate()
		if err != nil {
			t.Fatal(err)
		}
		if !strings.ContainsAny(pwd, "abcdefghijkmnopqrstuvwxyz") {
			t.Fatalf("no lowercase in %q", pwd)
		}
	}
}
