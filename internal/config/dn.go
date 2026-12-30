package config

import (
	"encoding/hex"
	"strings"
)

// CutDN splits a DN after its first component. A comma escaped in a name
// (CN=Martin\, Léa,OU=...) does not separate components.
func CutDN(dn string) (rdn, parent string) {
	for i := 0; i < len(dn); i++ {
		switch dn[i] {
		case '\\':
			i++
		case ',':
			return strings.TrimSpace(dn[:i]), strings.TrimSpace(dn[i+1:])
		}
	}
	return strings.TrimSpace(dn), ""
}

// DNName returns the name held by the first component of a DN, as a person
// reads it: "OU=Lycée\, A,DC=x" gives "Lycée, A". A plain name is kept as is.
func DNName(dn string) string {
	rdn, _ := CutDN(dn)
	if _, value, ok := strings.Cut(rdn, "="); ok {
		rdn = value
	}
	var b strings.Builder
	for i := 0; i < len(rdn); i++ {
		if rdn[i] != '\\' || i+1 == len(rdn) {
			b.WriteByte(rdn[i])
			continue
		}
		if i+2 < len(rdn) {
			if raw, err := hex.DecodeString(rdn[i+1 : i+3]); err == nil {
				b.Write(raw)
				i += 2
				continue
			}
		}
		i++
		b.WriteByte(rdn[i])
	}
	return b.String()
}

// DNOUName returns the name of the closest OU in a DN, empty if there is none.
func DNOUName(dn string) string {
	for dn != "" {
		rdn, parent := CutDN(dn)
		if len(rdn) >= 3 && strings.EqualFold(rdn[:3], "OU=") {
			return DNName(rdn)
		}
		dn = parent
	}
	return ""
}
