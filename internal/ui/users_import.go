package ui

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/go-ldap/ldap/v3"

	"github.com/estemobs/EduSync-AD/internal/ad"
	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/estemobs/EduSync-AD/internal/models"
)

// classOU returns the DN of the OU of a class: under the parent OU of the
// settings, or under OU=Eleves of the domain when none is set.
func classOU(class, parent, baseDN string) string {
	if parent = normaliserOU(parent, baseDN); parent == "" {
		parent = "OU=Eleves," + baseDN
	}
	return "OU=" + config.SanitizeDNPart(class) + "," + parent
}

// errProtectedGroup means that the class is named like a protected group.
var errProtectedGroup = errors.New("protected group")

// classGroupDN returns the DN of the automatic group of a class. In order: the
// group of that name beside the accounts, the one found elsewhere (group names
// are unique in a domain), a new group in OU=Groupes when the domain has one, a
// new group in the OU of the class like the Python version.
func classGroupDN(class, targetOU, baseDN string, ouExists func(dn string) bool, find func(name string) ([]string, error)) (string, error) {
	groups, err := find(class)
	if err != nil {
		return "", err
	}
	cn := "CN=" + config.SanitizeDNPart(class) + ","
	for _, dn := range groups {
		if strings.EqualFold(dn, cn+targetOU) {
			return dn, nil
		}
	}
	if len(groups) > 0 {
		return groups[0], nil
	}
	if shared := "OU=Groupes," + baseDN; ouExists(shared) {
		return cn + shared, nil
	}
	return cn + targetOU, nil
}

// findClassGroups returns a cached search of the groups with a given name. It
// fails with errProtectedGroup when one of them is an administration group or
// is in a system container: a class called "Domain Admins" in a CSV file must
// not give access to the real group, whatever the OU of the row is.
func findClassGroups(ctx context.Context, pool *ad.Pool, baseDN string) func(string) ([]string, error) {
	type answer struct {
		dns []string
		err error
	}
	seen := map[string]answer{}
	search := func(name string) ([]string, error) {
		escaped := ldap.EscapeFilter(name)
		named := "(objectClass=group)(|(sAMAccountName=" + escaped + ")(cn=" + escaped + "))"
		protected, err := pool.GroupSearch(ctx, baseDN, "(&"+named+"(|(adminCount=1)(isCriticalSystemObject=TRUE)))", []string{"cn"}, 1)
		if err != nil {
			return nil, err
		}
		groups, err := pool.GroupSearch(ctx, baseDN, "(&"+named+")", []string{"cn"}, 1)
		if err != nil {
			return nil, err
		}
		if len(protected) > 0 {
			return nil, errProtectedGroup
		}
		var dns []string
		for _, g := range groups {
			if inSystemContainer(g.DN, baseDN) {
				return nil, errProtectedGroup
			}
			dns = append(dns, g.DN)
		}
		return dns, nil
	}
	return func(name string) ([]string, error) {
		key := strings.ToLower(name)
		a, ok := seen[key]
		if !ok {
			a.dns, a.err = search(name)
			seen[key] = a
		}
		return a.dns, a.err
	}
}

// inSystemContainer reports whether dn is under CN=Users or CN=Builtin.
func inSystemContainer(dn, baseDN string) bool {
	dn = strings.ToLower(dn)
	for _, container := range []string{",cn=users,", ",cn=builtin,"} {
		if strings.HasSuffix(dn, container+strings.ToLower(baseDN)) {
			return true
		}
	}
	return false
}

// ouExists returns a cached existence check for OUs.
func ouExists(ctx context.Context, pool *ad.Pool) func(string) bool {
	seen := map[string]bool{}
	return func(dn string) bool {
		key := strings.ToLower(dn)
		found, ok := seen[key]
		if !ok {
			_, err := pool.OUGet(ctx, dn)
			found = err == nil
			seen[key] = found
		}
		return found
	}
}

// applyRowEdits returns gu with the values typed in row i of the simulation
// table. A field missing from the form keeps its simulated value.
func applyRowEdits(form url.Values, i int, gu models.GeneratedUser) models.GeneratedUser {
	for name, target := range map[string]*string{
		"identifiant": &gu.Identifiant, "mail": &gu.AdresseMail, "mdp": &gu.MotDePasse,
		"ou": &gu.OUCible, "groupe": &gu.Groupe,
	} {
		value, ok := form[fmt.Sprintf("lignes[%d].%s", i, name)]
		if !ok || len(value) == 0 {
			continue
		}
		if name == "mdp" {
			*target = value[0]
		} else {
			*target = strings.TrimSpace(value[0])
		}
	}
	return gu
}
