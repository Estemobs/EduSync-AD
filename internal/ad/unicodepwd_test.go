package ad

import (
	"bytes"
	"testing"
)

// AD only accepts a password through unicodePwd: the password in double
// quotes, encoded as UTF-16LE (MS-ADTS 3.1.1.3.1.5.1).
func TestEncodeUnicodePwd(t *testing.T) {
	got := []byte(encodeUnicodePwd("aé"))
	want := []byte{'"', 0, 'a', 0, 0xe9, 0, '"', 0}
	if !bytes.Equal(got, want) {
		t.Errorf("encodeUnicodePwd = % x, want % x", got, want)
	}
}
