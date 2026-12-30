package ad

import "testing"

func TestParentDN(t *testing.T) {
	for dn, want := range map[string]string{
		"CN=Zoé,OU=6eA,DC=x":                "OU=6eA,DC=x",
		`CN=Dupont\, Jean,OU=6eA,DC=x`:      "OU=6eA,DC=x",
		`CN=back\\,OU=6eA,DC=x`:             "OU=6eA,DC=x",
		"DC=x":                              "",
		"":                                  "",
		`OU=Lycée\, A,OU=Sites\, tous,DC=x`: `OU=Sites\, tous,DC=x`,
	} {
		if got := parentDN(dn); got != want {
			t.Errorf("parentDN(%q) = %q, want %q", dn, got, want)
		}
	}
}
