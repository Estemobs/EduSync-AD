package ad

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/go-ldap/ldap/v3"
)

// TestPoolCompleteMembersReadsEverySlice asks for a first slice of 3 members, as
// Active Directory does by itself after 1500, and expects the whole list.
func TestPoolCompleteMembersReadsEverySlice(t *testing.T) {
	skipIfNoSamba(t)
	p, err := NewPool(Config{
		Domain: "EDUSYNC.LOCAL", Controller: "localhost", Port: 636, UseLDAPS: true,
		BindDN: "CN=Administrator,CN=Users,DC=EDUSYNC,DC=LOCAL", BindPassword: "TestPass123",
		BaseDN: "DC=EDUSYNC,DC=LOCAL", TLSSkipVerify: true, Timeout: 10 * time.Second, MaxConns: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	conn, err := p.Get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Put(conn)
	prefix := fmt.Sprintf("rng%d", time.Now().UnixNano()%1_000_000)
	ou := "OU=" + prefix + ",DC=EDUSYNC,DC=LOCAL"
	var dns []string
	defer func() {
		for i := len(dns) - 1; i >= 0; i-- {
			_ = conn.Del(ldap.NewDelRequest(dns[i], nil))
		}
	}()
	add := func(dn, class, sam string, members []string) {
		t.Helper()
		req := ldap.NewAddRequest(dn, nil)
		req.Attribute("objectClass", []string{class})
		if sam != "" {
			req.Attribute("sAMAccountName", []string{sam})
		}
		if len(members) > 0 {
			req.Attribute("member", members)
		}
		if err := conn.Add(req); err != nil {
			t.Fatalf("create %s: %v", dn, err)
		}
		dns = append(dns, dn)
	}
	add(ou, "organizationalUnit", "", nil)
	var members []string
	for i := range 8 {
		name := fmt.Sprintf("%s-%d", prefix, i)
		members = append(members, "CN="+name+","+ou)
		add(members[i], "group", name, nil)
	}
	group := "CN=" + prefix + "," + ou
	add(group, "group", prefix, members)

	res, err := conn.Search(ldap.NewSearchRequest(group, ldap.ScopeBaseObject, ldap.NeverDerefAliases, 0, 0, false,
		"(objectClass=*)", []string{"cn", "member;range=0-2"}, nil))
	if err != nil || len(res.Entries) != 1 {
		t.Fatalf("read the group: %v", err)
	}
	if slice, last := memberSlice(res.Entries[0]); slice == nil || last != 2 {
		t.Fatalf("the server did not return the slice asked for: %+v", res.Entries[0].Attributes)
	}
	if err := completeMembers(conn, res.Entries); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, m := range res.Entries[0].GetAttributeValues("member") {
		got[strings.ToLower(m)] = true
	}
	for _, m := range members {
		if !got[strings.ToLower(m)] {
			t.Errorf("%s is missing", m)
		}
	}
	if len(got) != len(members) || res.Entries[0].GetAttributeValue("cn") != prefix {
		t.Errorf("got %d members, want %d", len(got), len(members))
	}
}
