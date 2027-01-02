// Package ad provides the operations on Active Directory OUs (organisational units).
package ad

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/go-ldap/ldap/v3"
)

// OU is an organisational unit.
type OU struct {
	DN          string
	Name        string
	Description string
	ParentDN    string
	GPOLinks    []string
}

// OUCreateParams describes the parameters of an OU creation.
type OUCreateParams struct {
	Name        string
	Description string
	ParentDN    string
	GPOLinks    []string // DNs of the GPOs to link
}

// Validate checks the consistency.
func (p *OUCreateParams) Validate() error {
	if p.Name == "" {
		return errors.New("ad: OU name required")
	}
	if p.ParentDN == "" {
		return errors.New("ad: parent DN required")
	}
	return nil
}

// OUCreateSimulate simulates the creation of an OU.
func (p *Pool) OUCreateSimulate(ctx context.Context, params OUCreateParams) (*SimulateResult, error) {
	if err := params.Validate(); err != nil {
		return nil, err
	}

	conn, err := p.Get(ctx)
	if err != nil {
		return nil, err
	}
	defer p.Put(conn)

	filter := fmt.Sprintf("(&(objectClass=organizationalUnit)(ou=%s))", ldap.EscapeFilter(params.Name))
	req := ldap.NewSearchRequest(params.ParentDN, ldap.ScopeSingleLevel, ldap.NeverDerefAliases, 1, 0, false, filter, []string{"dn"}, nil)
	res, err := conn.Search(req)
	if err != nil {
		return &SimulateResult{
			Action:       "create_ou",
			TargetDN:     "",
			WouldSucceed: false,
			Error:        fmt.Sprintf("checking existence: %v", err),
		}, nil
	}

	changes := []string{
		fmt.Sprintf("Create OU: OU=%s,%s", params.Name, params.ParentDN),
		fmt.Sprintf("  description: %s", params.Description),
	}
	for _, gpo := range params.GPOLinks {
		changes = append(changes, fmt.Sprintf("  Link GPO: %s", gpo))
	}

	if len(res.Entries) > 0 {
		return &SimulateResult{
			Action:       "create_ou",
			TargetDN:     res.Entries[0].DN,
			Changes:      changes,
			WouldSucceed: false,
			Error:        "an OU with this name already exists at this location",
		}, nil
	}

	return &SimulateResult{
		Action:       "create_ou",
		TargetDN:     fmt.Sprintf("OU=%s,%s", EchapperRDN(params.Name), params.ParentDN),
		Changes:      changes,
		WouldSucceed: true,
	}, nil
}

// OUCreate really creates the OU.
func (p *Pool) OUCreate(ctx context.Context, params OUCreateParams) (*OU, error) {
	if err := params.Validate(); err != nil {
		return nil, err
	}
	if err := p.verifier("create_ou", fmt.Sprintf("OU=%s,%s", EchapperRDN(params.Name), params.ParentDN), params.ParentDN); err != nil {
		return nil, err
	}

	sim, err := p.OUCreateSimulate(ctx, params)
	if err != nil {
		return nil, err
	}
	if !sim.WouldSucceed {
		return nil, errors.New(sim.Error)
	}

	conn, err := p.Get(ctx)
	if err != nil {
		return nil, err
	}
	defer p.Put(conn)

	dn := fmt.Sprintf("OU=%s,%s", EchapperRDN(params.Name), params.ParentDN)

	attrs := map[string][]string{
		"objectClass": {"top", "organizationalUnit"},
		"ou":          {params.Name},
	}
	if params.Description != "" {
		attrs["description"] = []string{params.Description}
	}

	addReq := ldap.NewAddRequest(dn, nil)
	for k, v := range attrs {
		addReq.Attribute(k, v)
	}

	if err := conn.Add(addReq); err != nil {
		return nil, fmt.Errorf("ad: creating OU %s: %w", dn, err)
	}

	// Link the GPOs if given
	for _, gpoDN := range params.GPOLinks {
		modReq := ldap.NewModifyRequest(dn, nil)
		modReq.Add("gPLink", []string{gpoDN})
		if err := conn.Modify(modReq); err != nil {
			fmt.Printf("ad: warning: linking GPO %s to OU %s: %v\n", gpoDN, dn, err)
		}
	}

	return p.OUGet(ctx, dn)
}

// OUGet gets an OU by its DN.
func (p *Pool) OUGet(ctx context.Context, dn string) (*OU, error) {
	conn, err := p.Get(ctx)
	if err != nil {
		return nil, err
	}
	defer p.Put(conn)

	req := ldap.NewSearchRequest(dn, ldap.ScopeBaseObject, ldap.NeverDerefAliases, 1, 0, false,
		"(objectClass=organizationalUnit)",
		[]string{"dn", "ou", "description", "gPLink", "distinguishedName"},
		nil)
	res, err := conn.Search(req)
	if err != nil {
		return nil, fmt.Errorf("ad: reading OU %s: %w", dn, err)
	}
	if len(res.Entries) == 0 {
		return nil, fmt.Errorf("ad: OU not found: %s", dn)
	}
	return entryToOU(res.Entries[0])
}

// entryToOU converts an LDAP entry to an OU.
func entryToOU(e *ldap.Entry) (*OU, error) {
	return &OU{
		DN:          e.DN,
		Name:        e.GetAttributeValue("ou"),
		Description: e.GetAttributeValue("description"),
		ParentDN:    parentDN(e.DN),
		GPOLinks:    e.GetAttributeValues("gPLink"),
	}, nil
}

// OUDelete deletes an OU (it must be empty).
func (p *Pool) OUDelete(ctx context.Context, dn string) error {
	if err := p.verifier("delete_ou", dn); err != nil {
		return err
	}
	conn, err := p.Get(ctx)
	if err != nil {
		return err
	}
	defer p.Put(conn)

	delReq := ldap.NewDelRequest(dn, nil)
	if err := conn.Del(delReq); err != nil {
		return fmt.Errorf("ad: deleting OU %s: %w", dn, err)
	}
	return nil
}

// OUSearch lists the OUs under a parent.
func (p *Pool) OUSearch(ctx context.Context, parentDN, filter string) ([]*OU, error) {
	conn, err := p.Get(ctx)
	if err != nil {
		return nil, err
	}
	defer p.Put(conn)

	if filter == "" {
		filter = "(objectClass=organizationalUnit)"
	}

	req := ldap.NewSearchRequest(parentDN, ldap.ScopeSingleLevel, ldap.NeverDerefAliases, 0, 0, false, filter,
		[]string{"dn", "ou", "description", "gPLink"}, nil)
	res, err := conn.Search(req)
	if err != nil {
		return nil, fmt.Errorf("ad: searching for OUs under %s: %w", parentDN, err)
	}

	var ous []*OU
	for _, entry := range res.Entries {
		o, err := entryToOU(entry)
		if err != nil {
			continue
		}
		ous = append(ous, o)
	}
	return ous, nil
}

// OUSubtree returns the DNs of every OU under base, at any depth.
func (p *Pool) OUSubtree(ctx context.Context, base string) ([]string, error) {
	conn, err := p.Get(ctx)
	if err != nil {
		return nil, err
	}
	defer p.Put(conn)

	req := ldap.NewSearchRequest(base, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 0, 0, false,
		"(objectClass=organizationalUnit)", []string{"1.1"}, nil)
	res, err := conn.SearchWithPaging(req, 500)
	if err != nil {
		return nil, fmt.Errorf("ad: searching for OUs under %s: %w", base, err)
	}
	dns := make([]string, 0, len(res.Entries))
	for _, e := range res.Entries {
		dns = append(dns, e.DN)
	}
	return dns, nil
}

// OccupiedParents returns the DNs (lowercase) that directly hold an object other
// than an OU: account, group, computer, printer…
func (p *Pool) OccupiedParents(ctx context.Context, base string) (map[string]bool, error) {
	conn, err := p.Get(ctx)
	if err != nil {
		return nil, err
	}
	defer p.Put(conn)

	req := ldap.NewSearchRequest(base, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 0, 0, false,
		"(!(objectClass=organizationalUnit))", []string{"1.1"}, nil)
	res, err := conn.SearchWithPaging(req, 500)
	if err != nil {
		return nil, fmt.Errorf("ad: searching for objects under %s: %w", base, err)
	}
	occupied := map[string]bool{}
	for _, e := range res.Entries {
		occupied[strings.ToLower(parentDN(e.DN))] = true
	}
	return occupied, nil
}

// OUMove moves an OU to another parent.
func (p *Pool) OUMove(ctx context.Context, dn, newParentDN string) error {
	if err := p.verifier("create_ou", dn, newParentDN); err != nil {
		return err
	}
	conn, err := p.Get(ctx)
	if err != nil {
		return err
	}
	defer p.Put(conn)

	modDNReq := ldap.NewModifyDNRequest(dn, rdnFromDN(dn), true, newParentDN)
	if err := conn.ModifyDN(modDNReq); err != nil {
		return fmt.Errorf("ad: moving OU %s to %s: %w", dn, newParentDN, err)
	}
	return nil
}
