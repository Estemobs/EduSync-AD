package config

import "testing"

func TestDNHelpers(t *testing.T) {
	for _, c := range []struct{ dn, name, parent, ou string }{
		{`CN=Martin\, Léa,OU=Lycée\, A,DC=x`, "Martin, Léa", `OU=Lycée\, A,DC=x`, "Lycée, A"},
		{`ou=6e_A,DC=x`, "6e_A", "DC=x", "6e_A"},
		{`CN=a\\,OU=b,DC=x`, `a\`, "OU=b,DC=x", "b"},
		{`CN=L\C3\A9a\2C B,CN=Users,DC=x`, "Léa, B", "CN=Users,DC=x", ""},
		{`CN=a\=b, OU=c`, "a=b", "OU=c", "c"},
		{"6e_A", "6e_A", "", ""},
		{"", "", "", ""},
		{`CN=a\`, `a\`, "", ""},
	} {
		_, parent := CutDN(c.dn)
		if got := DNName(c.dn); got != c.name || parent != c.parent || DNOUName(c.dn) != c.ou {
			t.Errorf("%q: name %q, parent %q, OU %q", c.dn, got, parent, DNOUName(c.dn))
		}
	}
}
