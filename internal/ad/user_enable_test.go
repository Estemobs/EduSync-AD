package ad

import "testing"

func TestWithEnabledKeepsTheOtherOptions(t *testing.T) {
	const neverExpires = 0x10000
	if got := withEnabled(512|neverExpires, false); got != 514|neverExpires {
		t.Errorf("disable: %d", got)
	}
	if got := withEnabled(514|neverExpires, true); got != 512|neverExpires {
		t.Errorf("enable: %d", got)
	}
	if got := withEnabled(512, true); got != 512 {
		t.Errorf("already enabled: %d", got)
	}
}
