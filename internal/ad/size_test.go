package ad

import "testing"

// TestFormateTaille checks the size formatting.
func TestFormateTaille(t *testing.T) {
	cas := []struct {
		octets  int64
		attendu string
	}{
		{0, "0 B"},
		{500, "500 B"},
		{1024, "1.00 KB"},
		{1536, "1.50 KB"},
		{1048576, "1.00 MB"},
		{1073741824, "1.00 GB"},
		{1099511627776, "1.00 TB"},
	}
	for _, c := range cas {
		got := FormateTaille(c.octets)
		if got != c.attendu {
			t.Errorf("FormateTaille(%d) = %q, expected %q", c.octets, got, c.attendu)
		}
	}
}
