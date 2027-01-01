package config

import "strings"

// NormalizeOU turns the OU column of an import CSV into a full DN under the
// domain: "Eleves" and "OU=Eleves" become "OU=Eleves,DC=...". A value that
// already names a domain component is kept as is. Empty stays empty.
func NormalizeOU(ou, baseDN string) string {
	ou = strings.TrimSpace(ou)
	if ou == "" || strings.Contains(strings.ToUpper(ou), "DC=") {
		return ou
	}
	if !strings.Contains(ou, "=") {
		ou = "OU=" + SanitizeDNPart(ou)
	}
	return ou + "," + baseDN
}

// ClassOU returns the DN of the OU of a class: under the parent OU of the
// settings, or under OU=Eleves of the domain when none is set.
func ClassOU(class, parent, baseDN string) string {
	if parent = NormalizeOU(parent, baseDN); parent == "" {
		parent = "OU=Eleves," + baseDN
	}
	return "OU=" + SanitizeDNPart(class) + "," + parent
}
