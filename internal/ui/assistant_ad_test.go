package ui

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-ldap/ldap/v3"
)

// TestAssistantAndGDPROnRealAD checks that the cleanup advice finds a really
// empty OU and group but leaves the objects of Windows alone, and that new
// accounts are not reported as kept for too long.
func TestAssistantAndGDPROnRealAD(t *testing.T) {
	b := newADBrowser(t)
	admin, err := dialAD(t, testAdminUPN, "TestPass123")
	if err != nil {
		t.Fatalf("admin bind: %v", err)
	}
	name := fmt.Sprintf("empty%d", time.Now().UnixNano()%1_000_000)
	create := func(dn, class string) {
		t.Helper()
		add := ldap.NewAddRequest(dn, nil)
		add.Attribute("objectClass", []string{class})
		if err := admin.Add(add); err != nil {
			t.Fatalf("create %s: %v", dn, err)
		}
		t.Cleanup(func() { _ = admin.Del(ldap.NewDelRequest(dn, nil)) })
	}
	create("OU="+name+","+testBaseDN, "organizationalUnit")
	create("CN="+name+"g,OU=Eleves,"+testBaseDN, "group")

	page := b.post("/app/assistant/anomalies", url.Values{})
	for _, want := range []string{"OU=" + name, "CN=" + name + "g"} {
		if !strings.Contains(page, want) {
			t.Errorf("%s is missing: %.1500s", want, page)
		}
	}
	for _, builtin := range []string{"Domain Controllers", "Account Operators"} {
		if strings.Contains(page, builtin) {
			t.Errorf("%s must not be flagged", builtin)
		}
	}

	page = b.post("/app/compliance/rgpd", url.Values{})
	if !strings.Contains(page, "Comptes au total") || strings.Contains(page, "[conservation]") {
		t.Errorf("GDPR report: %.2500s", page)
	}
}
