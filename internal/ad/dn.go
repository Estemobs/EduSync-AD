package ad

import "strings"

// EchapperRDN escapes a value meant to build an RDN (relative name of a
// DN), exactly as the `ldap3.utils.dn.escape_rdn` used by the Python
// version: the characters , + " \ ; < > = and the null byte are
// preceded by a backslash, "#" only at the start, a space only at the start or
// at the end of the value.
//
// This function is different from `ldap.EscapeDN` (go-ldap) on purpose:
// that one follows RFC 4514 and does not escape "=", which would give a DN
// different from the one written by Python for a name with this character.
func EchapperRDN(valeur string) string {
	if valeur == "" {
		return valeur
	}
	runes := []rune(valeur)
	var b strings.Builder
	for index, r := range runes {
		besoin := false
		switch r {
		case ',', '+', '"', '\\', ';', '<', '>', '=', 0x00:
			besoin = true
		case '#':
			besoin = index == 0
		case ' ':
			besoin = index == 0 || index == len(runes)-1
		}
		if besoin {
			b.WriteRune('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}
