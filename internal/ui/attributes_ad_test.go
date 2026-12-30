package ui

import (
	"fmt"
	"image"
	"image/jpeg"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-ldap/ldap/v3"
)

// TestAccountAttributesOnRealAD checks what the profile, home folder, logon
// hours, logon script and photo modules really write, and that their simulation writes nothing.
func TestAccountAttributesOnRealAD(t *testing.T) {
	// Fixed zone: the expected UTC hours must not depend on the machine.
	previous := time.Local
	time.Local = time.FixedZone("UTC+2", 2*3600)
	t.Cleanup(func() { time.Local = previous })

	b := newADBrowser(t)
	admin, err := dialAD(t, testAdminUPN, "TestPass123")
	if err != nil {
		t.Fatalf("admin bind: %v", err)
	}
	sam := fmt.Sprintf("attr%d", time.Now().UnixNano()%1_000_000)
	dn := "CN=" + sam + ",OU=Eleves," + testBaseDN
	add := ldap.NewAddRequest(dn, nil)
	add.Attribute("objectClass", []string{"user"})
	add.Attribute("sAMAccountName", []string{sam})
	if err := admin.Add(add); err != nil {
		t.Fatalf("create account: %v", err)
	}
	t.Cleanup(func() { _ = admin.Del(ldap.NewDelRequest(dn, nil)) })

	read := func(attr string) []byte {
		t.Helper()
		res, err := admin.Search(ldap.NewSearchRequest(dn, ldap.ScopeBaseObject, ldap.NeverDerefAliases, 0, 0, false,
			"(objectClass=*)", []string{attr}, nil))
		if err != nil || len(res.Entries) != 1 {
			t.Fatalf("read %s: %v", attr, err)
		}
		return res.Entries[0].GetRawAttributeValue(attr)
	}
	// apply runs the simulation, checks that attr did not move, then executes.
	apply := func(module, attr string, form url.Values) []byte {
		t.Helper()
		form.Set("user_dn", dn)
		before := string(read(attr))
		b.post("/app/"+module+"/simulate", form)
		if string(read(attr)) != before {
			t.Errorf("%s: the simulation wrote %s", module, attr)
		}
		out := b.post("/app/"+module+"/execute", form)
		after := read(attr)
		if string(after) == before {
			t.Errorf("%s: %s unchanged: %.900s", module, attr, out)
		}
		return after
	}

	if got := apply("profils", "profilePath", url.Values{"type": {"itinérant"}, "chemin": {`\\srv\profiles\%USERNAME%`}}); string(got) != `\\srv\profiles\`+sam {
		t.Errorf("roaming profile: %q", got)
	}
	if got := apply("profils", "profilePath", url.Values{"type": {"local"}}); len(got) != 0 {
		t.Errorf("local profile must clear the path: %q", got)
	}

	if got := apply("homedirs", "homeDirectory", url.Values{"type": {"standard"}, "chemin": {`\\srv\homes\%USERNAME%`}, "lettre_lecteur": {"H"}}); string(got) != `\\srv\homes\`+sam {
		t.Errorf("home folder: %q", got)
	}
	if got := read("homeDrive"); string(got) != "H:" {
		t.Errorf("home drive: %q", got)
	}

	// Class hours, Monday to Friday 8:00-17:00 at UTC+2: 6:00-15:00 UTC.
	hours := apply("logon-hours", "logonHours", url.Values{"preset": {"cours"}})
	if len(hours) != 21 {
		t.Fatalf("logonHours: %d bytes", len(hours))
	}
	for i := range 7 * 24 {
		day, hour := i/24, i%24
		want := day >= 1 && day <= 5 && hour >= 6 && hour < 15
		if got := hours[i/8]&(1<<(i%8)) != 0; got != want {
			t.Errorf("day %d, %d:00 UTC: allowed=%v, want %v", day, hour, got, want)
		}
	}

	if got := apply("logon-scripts", "scriptPath", url.Values{"script": {`classes\%USERNAME%.bat`}}); string(got) != `classes\`+sam+".bat" {
		t.Errorf("logon script: %q", got)
	}

	photo := filepath.Join(t.TempDir(), "photo.jpg")
	f, err := os.Create(photo)
	if err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(f, image.NewRGBA(image.Rect(0, 0, 300, 400)), nil); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	for typ, attr := range map[string]string{"vignette": "thumbnailPhoto", "passeport": "jpegPhoto"} {
		if got := apply("photos", attr, url.Values{"type": {typ}, "chemin": {photo}}); len(got) < 2 || got[0] != 0xFF || got[1] != 0xD8 {
			t.Errorf("%s: %s is not a JPEG", typ, attr)
		}
	}
}
