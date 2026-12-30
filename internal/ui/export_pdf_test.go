package ui

import (
	"testing"

	"github.com/estemobs/EduSync-AD/internal/ad"
)

func TestExportRowsAlwaysHaveAName(t *testing.T) {
	for want, u := range map[string]*ad.User{
		"Zoé L.":      {SAMAccountName: "zoe", DisplayName: "Zoé L.", GivenName: "Zoé", SN: "Lefèvre"},
		"Zoé Lefèvre": {SAMAccountName: "zoe", GivenName: "Zoé", SN: "Lefèvre"},
		"zoe":         {SAMAccountName: "zoe"},
	} {
		if got := lignesExport([]*ad.User{u})[0]["nom_complet"]; got != want {
			t.Errorf("name = %q, want %q", got, want)
		}
	}
}
