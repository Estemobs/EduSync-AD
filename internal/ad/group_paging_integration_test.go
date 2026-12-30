package ad

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/go-ldap/ldap/v3"
)

// TestPoolGroupSearchReadsEveryPage: with more groups than one page holds, the
// search used to read the first page forever.
func TestPoolGroupSearchReadsEveryPage(t *testing.T) {
	skipIfNoSamba(t)
	const count = 130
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
	conn, err := p.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	prefix := fmt.Sprintf("page%d", time.Now().UnixNano()%1_000_000)
	ou := "OU=" + prefix + ",DC=EDUSYNC,DC=LOCAL"
	dns := []string{ou}
	defer func() {
		for i := len(dns) - 1; i >= 0; i-- {
			_ = conn.Del(ldap.NewDelRequest(dns[i], nil))
		}
		p.Put(conn)
	}()
	add := func(dn, class, sam string) {
		req := ldap.NewAddRequest(dn, nil)
		req.Attribute("objectClass", []string{class})
		if sam != "" {
			req.Attribute("sAMAccountName", []string{sam})
		}
		if err := conn.Add(req); err != nil {
			t.Fatalf("create %s: %v", dn, err)
		}
	}
	add(ou, "organizationalUnit", "")
	for i := range count {
		name := fmt.Sprintf("%s-%03d", prefix, i)
		dn := "CN=" + name + "," + ou
		add(dn, "group", name)
		dns = append(dns, dn)
	}

	type result struct {
		groups []*Group
		err    error
	}
	done := make(chan result, 1)
	go func() {
		groups, err := p.GroupSearch(ctx, ou, "", nil, 0)
		done <- result{groups, err}
	}()
	select {
	case r := <-done:
		if r.err != nil || len(r.groups) != count {
			t.Errorf("got %d groups, want %d (%v)", len(r.groups), count, r.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the search never ends")
	}
}
