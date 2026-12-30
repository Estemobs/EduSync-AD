package ad

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/go-ldap/ldap/v3"
)

// TestPoolCreatedNamesStayInTheirOU: a comma in the name of a new OU or group
// is part of the name. Unescaped, the server refused the creation.
func TestPoolCreatedNamesStayInTheirOU(t *testing.T) {
	skipIfNoSamba(t)
	p, err := NewPool(Config{
		Domain: "EDUSYNC.LOCAL", Controller: "localhost", Port: 636, UseLDAPS: true,
		BindDN: "CN=Administrator,CN=Users,DC=EDUSYNC,DC=LOCAL", BindPassword: "TestPass123",
		BaseDN: "DC=EDUSYNC,DC=LOCAL", TLSSkipVerify: true, Timeout: 10 * time.Second, MaxConns: 2,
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

	prefix := fmt.Sprintf("name%d", time.Now().UnixNano()%1_000_000)
	root, err := p.OUCreate(ctx, OUCreateParams{Name: prefix, ParentDN: "DC=EDUSYNC,DC=LOCAL"})
	if err != nil {
		t.Fatal(err)
	}
	dns = append(dns, root.DN)
	inner, err := p.OUCreate(ctx, OUCreateParams{Name: "inner", ParentDN: root.DN})
	if err != nil {
		t.Fatal(err)
	}
	dns = append(dns, inner.DN)

	ou, err := p.OUCreate(ctx, OUCreateParams{Name: "a,OU=inner", ParentDN: root.DN})
	if err != nil {
		t.Fatalf("create the OU: %v", err)
	}
	dns = append(dns, ou.DN)
	group, err := p.GroupCreate(ctx, GroupCreateParams{CN: "b,OU=inner", SAMAccountName: prefix, OU: root.DN, GroupType: "security"})
	if err != nil {
		t.Fatalf("create the group: %v", err)
	}
	dns = append(dns, group.DN)

	conn, err := p.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Put(conn)
	res, err := conn.Search(ldap.NewSearchRequest(root.DN, ldap.ScopeSingleLevel, ldap.NeverDerefAliases, 0, 0, false,
		"(objectClass=*)", []string{"name"}, nil))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range res.Entries {
		names = append(names, e.GetAttributeValue("name"))
	}
	for _, want := range []string{"a,OU=inner", "b,OU=inner"} {
		if !strings.Contains(strings.Join(names, "|"), want) {
			t.Errorf("%q is not in its OU: %q", want, names)
		}
	}
}
