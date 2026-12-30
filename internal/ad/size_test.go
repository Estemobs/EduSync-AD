package ad

import "testing"

// TestFormateTaille vérifie le formatage de taille.
func TestFormateTaille(t *testing.T) {
	cas := []struct {
		octets  int64
		attendu string
	}{
		{0, "0 o"},
		{500, "500 o"},
		{1024, "1,00 Ko"},
		{1536, "1,50 Ko"},
		{1048576, "1,00 Mo"},
		{1073741824, "1,00 Go"},
		{1099511627776, "1,00 To"},
	}
	for _, c := range cas {
		got := FormateTaille(c.octets)
		if got != c.attendu {
			t.Errorf("FormateTaille(%d) = %q, attendu %q", c.octets, got, c.attendu)
		}
	}
}
