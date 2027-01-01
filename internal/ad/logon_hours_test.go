package ad

import (
	"errors"
	"testing"
)

// TestLogonHoursFromBytesEtRetour checks the two-way conversion
// between 21 LDAP bytes and the 7×24 grid.
func TestLogonHoursFromBytesEtRetour(t *testing.T) {
	// All bits at 1 (always allowed).
	tousUn := make([]byte, 21)
	for i := range tousUn {
		tousUn[i] = 0xFF
	}
	h := logonHoursFromBytes(tousUn)
	for j := 0; j < 7; j++ {
		for hh := 0; hh < 24; hh++ {
			if !h.EstAutorise(j, hh) {
				t.Errorf("expected allowed day=%d hour=%d", j, hh)
			}
		}
	}
	out := h.ToBytes()
	for i, b := range out {
		if b != 0xFF {
			t.Errorf("byte %d = 0x%02x, expected 0xFF", i, b)
		}
	}

	// All bits at 0 (never allowed).
	tousZeros := make([]byte, 21)
	h = logonHoursFromBytes(tousZeros)
	for j := 0; j < 7; j++ {
		for hh := 0; hh < 24; hh++ {
			if h.EstAutorise(j, hh) {
				t.Errorf("expected denied day=%d hour=%d", j, hh)
			}
		}
	}
	out = h.ToBytes()
	for i, b := range out {
		if b != 0x00 {
			t.Errorf("byte %d = 0x%02x, expected 0x00", i, b)
		}
	}
}

// TestLogonHoursBitUnique checks that a single bit is placed correctly.
func TestLogonHoursBitUnique(t *testing.T) {
	// Bit 0 = dimanche 00h-01h (premier octet, bit de poids faible).
	h := LogonHours{}
	h.Definir(0, 0, true)
	out := h.ToBytes()
	if out[0] != 0x01 {
		t.Errorf("first byte = 0x%02x, expected 0x01 (Sunday 00h)", out[0])
	}
	if !h.EstAutorise(0, 0) {
		t.Error("Sunday 00h should be allowed")
	}
	if h.EstAutorise(0, 1) {
		t.Error("Sunday 01h should not be allowed")
	}
	if h.EstAutorise(1, 0) {
		t.Error("Monday 00h should not be allowed")
	}

	// Bit 167 = samedi 23h-00h (dernier octet, bit de poids fort).
	h2 := LogonHours{}
	h2.Definir(6, 23, true)
	out2 := h2.ToBytes()
	if out2[20] != 0x80 {
		t.Errorf("last byte = 0x%02x, expected 0x80 (Saturday 23h)", out2[20])
	}
	if !h2.EstAutorise(6, 23) {
		t.Error("Saturday 23h should be allowed")
	}
}

// TestLogonHoursHeuresCours checks the "class hours" preset.
func TestLogonHoursHeuresCours(t *testing.T) {
	h := HeuresCours()
	// Lundi-vendredi (jours 1-5), 8h-17h (heures 8-16).
	for jour := 1; jour <= 5; jour++ {
		for hh := 8; hh < 17; hh++ {
			if !h.EstAutorise(jour, hh) {
				t.Errorf("school hours: expected allowed day=%d hour=%d", jour, hh)
			}
		}
	}
	// En dehors (samedi-dimanche, nuit).
	if h.EstAutorise(0, 12) {
		t.Error("Sunday noon should not be allowed (school hours)")
	}
	if h.EstAutorise(6, 12) {
		t.Error("Saturday noon should not be allowed (school hours)")
	}
	if h.EstAutorise(1, 7) {
		t.Error("Monday 7h should not be allowed (school hours)")
	}
	if h.EstAutorise(1, 17) {
		t.Error("Monday 17h should not be allowed (school hours)")
	}
}

// TestLogonHoursHeuresAdmin checks the "admin hours" preset (always).
func TestLogonHoursHeuresAdmin(t *testing.T) {
	h := HeuresAdmin()
	for j := 0; j < 7; j++ {
		for hh := 0; hh < 24; hh++ {
			if !h.EstAutorise(j, hh) {
				t.Errorf("admin hours: expected allowed day=%d hour=%d", j, hh)
			}
		}
	}
}

// TestLogonHoursParamsValidate checks the validation of the parameters.
func TestLogonHoursParamsValidate(t *testing.T) {
	// DN manquant.
	p := &LogonHoursParams{}
	if err := p.Validate(); err == nil || !errors.Is(err, ErrUserDNManquant) {
		t.Errorf("Validate without DN: err=%v, expected ErrUserDNManquant", err)
	}

	// Nil hours (no change) = valid.
	p = &LogonHoursParams{UserDN: "CN=Test,OU=Users,DC=X"}
	if err := p.Validate(); err != nil {
		t.Errorf("Validate nil hours: err=%v, expected nil", err)
	}

	// Hours set = valid.
	p = &LogonHoursParams{UserDN: "CN=Test,OU=Users,DC=X", Heures: &LogonHours{}}
	if err := p.Validate(); err != nil {
		t.Errorf("Validate defined hours: err=%v, expected nil", err)
	}
}

// TestResoudreIndexBit checks the computation of the bit index.
func TestResoudreIndexBit(t *testing.T) {
	cas := []struct {
		jour, heure int
		attendu     int
	}{
		{0, 0, 0},    // dimanche 00h
		{0, 23, 23},  // dimanche 23h
		{1, 0, 24},   // lundi 00h
		{6, 23, 167}, // samedi 23h
	}
	for _, c := range cas {
		if got := indexBit(c.jour, c.heure); got != c.attendu {
			t.Errorf("indexBit(%d, %d) = %d, expected %d", c.jour, c.heure, got, c.attendu)
		}
	}
}

// TestLogonHoursBulkParamsValidate checks the bulk validation.
func TestLogonHoursBulkParamsValidate(t *testing.T) {
	// Neither DN nor OU.
	p := &LogonHoursBulkParams{}
	if err := p.Validate(); err == nil {
		t.Error("Validate without DN or OU should fail")
	}

	// With an OU only.
	p = &LogonHoursBulkParams{OU: "OU=Users,DC=X"}
	if err := p.Validate(); err != nil {
		t.Errorf("Validate with OU: err=%v, expected nil", err)
	}

	// With UserDNs only.
	p = &LogonHoursBulkParams{UserDNs: []string{"CN=Test,OU=Users,DC=X"}}
	if err := p.Validate(); err != nil {
		t.Errorf("Validate with UserDNs: err=%v, expected nil", err)
	}
}

func TestLogonHoursToUTC(t *testing.T) {
	var local LogonHours
	local.Definir(0, 0, true)  // Sunday 0:00
	local.Definir(1, 8, true)  // Monday 8:00
	local.Definir(6, 23, true) // Saturday 23:00

	east, west := local.toUTC(2), local.toUTC(-5)
	for _, c := range []struct {
		grid      LogonHours
		day, hour int
	}{
		{east, 6, 22}, {east, 1, 6}, {east, 6, 21},
		{west, 0, 5}, {west, 1, 13}, {west, 0, 4},
	} {
		if !c.grid.EstAutorise(c.day, c.hour) {
			t.Errorf("day %d hour %d not set", c.day, c.hour)
		}
	}
	if local.toUTC(0) != local {
		t.Error("a zero offset must not change the grid")
	}
}
