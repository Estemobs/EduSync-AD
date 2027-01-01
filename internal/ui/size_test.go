package ui

import "testing"

// TestTailleLisible checks the units of both languages.
func TestTailleLisible(t *testing.T) {
	cases := []struct {
		langue string
		octets int64
		want   string
	}{
		{"en", 500, "500 B"},
		{"en", 1536, "1.50 KB"},
		{"fr", 500, "500 o"},
		{"fr", 1536, "1,50 Ko"},
		{"fr", 1 << 20, "1,00 Mo"},
	}
	for _, c := range cases {
		if got := tailleLisible(c.langue, c.octets); got != c.want {
			t.Errorf("tailleLisible(%q, %d) = %q, want %q", c.langue, c.octets, got, c.want)
		}
	}
}
