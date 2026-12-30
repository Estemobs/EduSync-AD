package ad

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/go-ldap/ldap/v3"
)

// completeMembers fills the "member" attribute of large groups. Active
// Directory only returns the first 1500 members, under the name
// "member;range=0-1499"; the next slices have to be asked for one by one.
func completeMembers(conn ldap.Client, entries []*ldap.Entry) error {
	for _, e := range entries {
		slice, last := memberSlice(e)
		if slice == nil {
			continue
		}
		members := slice.Values
		for last >= 0 {
			next := last + 1
			res, err := conn.Search(ldap.NewSearchRequest(e.DN, ldap.ScopeBaseObject, ldap.NeverDerefAliases, 0, 0, false,
				"(objectClass=*)", []string{fmt.Sprintf("member;range=%d-*", next)}, nil))
			if err != nil {
				return fmt.Errorf("ad: lecture des membres de %s: %w", e.DN, err)
			}
			if len(res.Entries) == 0 {
				return fmt.Errorf("ad: groupe introuvable: %s", e.DN)
			}
			slice, last = memberSlice(res.Entries[0])
			if slice == nil {
				break // nothing left: members were removed in the meantime
			}
			if last >= 0 && last < next {
				return fmt.Errorf("ad: tranche de membres inattendue pour %s: %s", e.DN, slice.Name)
			}
			members = append(members, slice.Values...)
		}
		kept := e.Attributes[:0]
		for _, a := range e.Attributes {
			if !strings.EqualFold(a.Name, "member") {
				kept = append(kept, a)
			}
		}
		e.Attributes = append(kept, ldap.NewEntryAttribute("member", members))
	}
	return nil
}

// memberSlice returns the partial member attribute of an entry, nil if there is
// none, and the index of its last member, -1 for the final slice.
func memberSlice(e *ldap.Entry) (*ldap.EntryAttribute, int) {
	for _, a := range e.Attributes {
		bounds, ok := strings.CutPrefix(strings.ToLower(a.Name), "member;range=")
		if !ok {
			continue
		}
		_, end, _ := strings.Cut(bounds, "-")
		last, err := strconv.Atoi(end)
		if err != nil {
			last = -1
		}
		return a, last
	}
	return nil, -1
}
