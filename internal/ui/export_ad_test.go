package ui

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-ldap/ldap/v3"
)

// TestExportsOnRealAD checks the CSV fields, the labels and the photo sheet of
// one account that has every exported attribute.
func TestExportsOnRealAD(t *testing.T) {
	b := newADBrowser(t)
	admin, err := dialAD(t, testAdminUPN, "TestPass123")
	if err != nil {
		t.Fatalf("admin bind: %v", err)
	}
	var photo bytes.Buffer
	if err := jpeg.Encode(&photo, image.NewRGBA(image.Rect(0, 0, 30, 40)), nil); err != nil {
		t.Fatal(err)
	}
	sam := fmt.Sprintf("exp%d", time.Now().UnixNano()%1_000_000)
	ou := "OU=" + sam + "," + testBaseDN
	addOU := ldap.NewAddRequest(ou, nil)
	addOU.Attribute("objectClass", []string{"organizationalUnit"})
	if err := admin.Add(addOU); err != nil {
		t.Fatalf("create OU: %v", err)
	}
	t.Cleanup(func() { _ = admin.Del(ldap.NewDelRequest(ou, nil)) })

	if w := demander(t, b.s, "POST", "/app/export/pdf", url.Values{"ou": {ou}}, map[string]string{"Cookie": b.cookie.String()}); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("an empty OU must give a message, not a PDF: code %d", w.Code)
	}

	dn := "CN=" + sam + "," + ou
	add := ldap.NewAddRequest(dn, nil)
	for attr, value := range map[string]string{
		"objectClass": "user", "sAMAccountName": sam, "displayName": "Zoé Lefèvre", "givenName": "Zoé", "sn": "Lefèvre",
		"mail": "zoe@edusync.local", "title": "Professeure", "department": "Sciences", "employeeID": "E-42",
		"telephoneNumber": "0102030405", "mobile": "0607080910", "jpegPhoto": photo.String(),
	} {
		add.Attribute(attr, []string{value})
	}
	if err := admin.Add(add); err != nil {
		t.Fatalf("create account: %v", err)
	}
	t.Cleanup(func() { _ = admin.Del(ldap.NewDelRequest(dn, nil)) })

	csv := b.post("/app/export/csv", url.Values{"ou": {ou}, "champs": {
		"sAMAccountName", "displayName", "title", "department", "employeeID", "telephoneNumber", "mobile",
	}})
	if want := sam + ";Zoé Lefèvre;Professeure;Sciences;E-42;0102030405;0607080910"; !strings.Contains(csv, want) {
		t.Errorf("CSV: want %q in %q", want, csv)
	}

	labels := b.post("/app/export/pdf", url.Values{"ou": {ou}, "template": {"L7163"}, "qrcode": {"1"}})
	sheet := b.post("/app/export/trombinoscope", url.Values{"ou": {ou}, "titre": {"Élèves"}})
	for name, data := range map[string]string{"labels": labels, "sheet": sheet} {
		if !strings.HasPrefix(data, "%PDF") {
			t.Errorf("%s: not a PDF: %.300s", name, data)
		}
		if dir := os.Getenv("EXPORT_DIR"); dir != "" { // keep the files to look at them
			_ = os.WriteFile(filepath.Join(dir, name+".pdf"), []byte(data), 0o600)
		}
	}
	if !strings.Contains(sheet, "/DCTDecode") {
		t.Error("photo sheet: the account photo is missing")
	}
}
