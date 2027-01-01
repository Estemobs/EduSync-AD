package config

import "testing"

func TestNormalizeOU(t *testing.T) {
	base := "DC=edusync,DC=local"
	for in, want := range map[string]string{
		"":                              "",
		"Eleves":                        "OU=Eleves," + base,
		"OU=Eleves":                     "OU=Eleves," + base,
		"OU=6A,OU=Eleves":               "OU=6A,OU=Eleves," + base,
		"OU=Eleves,DC=edusync,DC=local": "OU=Eleves,DC=edusync,DC=local",
	} {
		if got := NormalizeOU(in, base); got != want {
			t.Errorf("NormalizeOU(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestClassOU(t *testing.T) {
	const base = "DC=school,DC=example"
	for parent, want := range map[string]string{
		"":                         "OU=7A,OU=Eleves," + base,
		"OU=Classes":               "OU=7A,OU=Classes," + base,
		"OU=Year 7,OU=Sch," + base: "OU=7A,OU=Year 7,OU=Sch," + base,
	} {
		if got := ClassOU("7A", parent, base); got != want {
			t.Errorf("ClassOU(7A, %q) = %q, want %q", parent, got, want)
		}
	}
}
