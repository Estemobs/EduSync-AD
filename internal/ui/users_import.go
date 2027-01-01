package ui

import (
	"context"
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

// classGroupDN returns the DN of the automatic group of a class. In order: the
// group beside the accounts, the group of that name found elsewhere (group
// names are unique in a domain), a new group in OU=Groupes when the domain has
// one, a new group in the OU of the class like the Python version.
func classGroupDN(class, targetOU, baseDN string, exists func(dn string) bool, find func(name string) string) string {
	cn := "CN=" + config.SanitizeDNPart(class) + ","
	if exists(cn + targetOU) {
		return cn + targetOU
	}
	if dn := find(class); dn != "" {
		return dn
	}
	if shared := "OU=Groupes," + baseDN; exists(shared) {
		return cn + shared
	}
	return cn + targetOU
}

// findClassGroup returns a cached search of a group by name. Protected groups
// and those of the system containers are never returned: a class called
// "Domain Admins" in a CSV file must not give access to the real group.
func findClassGroup(ctx context.Context, pool *ad.Pool, baseDN string) func(string) string {
	seen := map[string]string{}
	return func(name string) string {
		key := strings.ToLower(name)
		if dn, ok := seen[key]; ok {
			return dn
		}
		groups, err := pool.GroupSearch(ctx, baseDN, "(&(objectClass=group)(sAMAccountName="+ldap.EscapeFilter(name)+
			")(!(adminCount=1))(!(isCriticalSystemObject=TRUE)))", []string{"cn"}, 1)
		seen[key] = ""
		if err == nil && len(groups) == 1 && !inSystemContainer(groups[0].DN, baseDN) {
			seen[key] = groups[0].DN
		}
		return seen[key]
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

// dnExists returns a cached existence check for groups (CN=) and OUs.
func dnExists(ctx context.Context, pool *ad.Pool) func(string) bool {
	seen := map[string]bool{}
	return func(dn string) bool {
		key := strings.ToLower(dn)
		if found, ok := seen[key]; ok {
			return found
		}
		var err error
		if strings.HasPrefix(key, "cn=") {
			_, err = pool.GroupGet(ctx, dn)
		} else {
			_, err = pool.OUGet(ctx, dn)
		}
		seen[key] = err == nil
		return err == nil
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
