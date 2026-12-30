package ad

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-ldap/ldap/v3"
)

// TestPoolImportFromEachSource imports accounts by OU, by group and by filter.
func TestPoolImportFromEachSource(t *testing.T) {
	skipIfNoSamba(t)
	const base = "DC=EDUSYNC,DC=LOCAL"
	p, err := NewPool(Config{
		Domain: "EDUSYNC.LOCAL", Controller: "localhost", Port: 636, UseLDAPS: true,
		BindDN: "CN=Administrator,CN=Users," + base, BindPassword: "TestPass123",
		BaseDN: base, TLSSkipVerify: true, Timeout: 10 * time.Second, MaxConns: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var dns []string
	defer func() {
		conn, err := p.Get(ctx)
		if err != nil {
			return
		}
		defer p.Put(conn)
		for i := len(dns) - 1; i >= 0; i-- {
			_ = conn.Del(ldap.NewDelRequest(dns[i], nil))
		}
	}()

	prefix := fmt.Sprintf("imp%d", time.Now().UnixNano()%1_000_000)
	ou, err := p.OUCreate(ctx, OUCreateParams{Name: prefix, ParentDN: base})
	if err != nil {
		t.Fatal(err)
	}
	dns = append(dns, ou.DN)
	group, err := p.GroupCreate(ctx, GroupCreateParams{CN: "Terminale A, (éco) " + prefix, SAMAccountName: prefix + "g", OU: ou.DN, GroupType: "security"})
	if err != nil {
		t.Fatal(err)
	}
	dns = append(dns, group.DN)
	for i := range 3 {
		login := fmt.Sprintf("%s-%d", prefix, i)
		u, err := p.UserCreate(ctx, UserCreateParams{SAMAccountName: login, UserPrincipalName: login + "@edusync.local", DisplayName: "Élève, " + login, GivenName: "Élève", SN: "Test", OU: ou.DN, InitialPassword: "Test-Pass-123!"})
		if err != nil {
			t.Fatal(err)
		}
		dns = append(dns, u.DN)
		if i < 2 {
			if err := p.GroupAddMember(ctx, group.DN, u.DN); err != nil {
				t.Fatal(err)
			}
		}
	}

	for _, tc := range []struct {
		name  string
		edit  func(*SourceLDAP)
		count int
	}{
		{"ou", func(s *SourceLDAP) { s.Mode, s.OUDN = SourceLDAPOU, ou.DN }, 3},
		{"group", func(s *SourceLDAP) { s.Mode, s.GroupDN = SourceLDAPGroupe, group.DN }, 2},
		{"filter", func(s *SourceLDAP) { s.Mode, s.Filtre = SourceLDAPFiltre, "(sAMAccountName="+prefix+"-1)" }, 1},
		{"limit", func(s *SourceLDAP) { s.Mode, s.OUDN, s.Limite = SourceLDAPOU, ou.DN, 2 }, 2},
	} {
		source := NouvelleSourceLDAP()
		source.BaseDN = base
		tc.edit(&source)
		entries, err := p.ImporterDepuisAD(ctx, source)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if len(entries) != tc.count {
			t.Errorf("%s: %d accounts, want %d", tc.name, len(entries), tc.count)
			continue
		}
		if got := valeurTexte(entries[0]["givenName"]); got != "Élève" {
			t.Errorf("%s: first name %q", tc.name, got)
		}
		dest := filepath.Join(t.TempDir(), "out")
		if _, err := ExportEntreesCSV(entries, dest+".csv"); err != nil {
			t.Errorf("%s: CSV: %v", tc.name, err)
		}
		if _, err := ExportLDIF(entries, dest+".ldif", source.Attributs, ""); err != nil {
			t.Errorf("%s: LDIF: %v", tc.name, err)
		}
		if _, err := ExportVCards(entries, dest+".vcf", true); err != nil {
			t.Errorf("%s: vCard: %v", tc.name, err)
		}
	}
}
