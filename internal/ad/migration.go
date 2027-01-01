// Package ad provides the migration/restructuring logic (end of the school year).
package ad

import (
	"context"
	"fmt"
	"strings"

	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/go-ldap/ldap/v3"
)

// MigrationRow is a migration row (same as internal/models).
type MigrationRow struct {
	SAMAccountName string
	SourceOU       string
	TargetOU       string
	UserDN         string
	DisplayName    string
	Error          string
}

// MigrationPlan describes a full migration plan.
type MigrationPlan struct {
	Rows     []MigrationRow
	Total    int
	WillMove int
	WillSkip int
	Errors   []string
}

// MigrationPlanFromCSV builds a migration plan from CSV data
// (first name, last name, target class/team). The resolution uses the
// sAMAccountName (more reliable than first/last name).
func (p *Pool) MigrationPlanFromCSV(ctx context.Context, rows []MigrationRow) (*MigrationPlan, error) {
	plan := &MigrationPlan{Rows: rows, Total: len(rows)}

	for i := range plan.Rows {
		row := &plan.Rows[i]

		// If UserDN is already given, use it directly
		if row.UserDN != "" {
			if _, err := p.UserGet(ctx, row.UserDN); err != nil {
				row.Error = fmt.Sprintf("utilisateur DN introuvable: %v", err)
				plan.Errors = append(plan.Errors, fmt.Sprintf("%s: %s", row.SAMAccountName, row.Error))
				plan.WillSkip++
				continue
			}
			if row.SourceOU == "" {
				row.SourceOU = parentDN(row.UserDN)
			}
			if row.SourceOU != row.TargetOU {
				plan.WillMove++
			} else {
				plan.WillSkip++
			}
			continue
		}

		// Otherwise resolve by sAMAccountName
		if row.SAMAccountName == "" {
			row.Error = "sAMAccountName manquant"
			plan.Errors = append(plan.Errors, row.Error)
			plan.WillSkip++
			continue
		}

		filter := fmt.Sprintf("(&(objectClass=user)(sAMAccountName=%s))", ldap.EscapeFilter(row.SAMAccountName))
		req := ldap.NewSearchRequest(p.cfg.BaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 1, 0, false, filter,
			[]string{"dn", "displayName", "distinguishedName"}, nil)

		conn, err := p.Get(ctx)
		if err != nil {
			return nil, err
		}

		res, err := conn.Search(req)
		p.Put(conn)
		if err != nil {
			row.Error = fmt.Sprintf("recherche: %v", err)
			plan.Errors = append(plan.Errors, fmt.Sprintf("%s: %s", row.SAMAccountName, row.Error))
			plan.WillSkip++
			continue
		}

		if len(res.Entries) == 0 {
			row.Error = "utilisateur introuvable dans l'AD"
			plan.Errors = append(plan.Errors, fmt.Sprintf("%s: %s", row.SAMAccountName, row.Error))
			plan.WillSkip++
			continue
		}

		entry := res.Entries[0]
		row.UserDN = entry.DN
		row.DisplayName = entry.GetAttributeValue("displayName")
		row.SourceOU = parentDN(entry.DN)

		if row.SourceOU != row.TargetOU {
			plan.WillMove++
		} else {
			plan.WillSkip++
		}
	}

	return plan, nil
}

// MigrationSimulate simulates the execution of a migration plan.
func (p *Pool) MigrationSimulate(ctx context.Context, plan *MigrationPlan) (*SimulateResult, error) {
	var changes []string
	for _, row := range plan.Rows {
		if row.Error != "" || row.SourceOU == row.TargetOU {
			continue
		}
		changes = append(changes,
			fmt.Sprintf("Déplacer %s (%s) de %s vers %s",
				row.SAMAccountName, row.DisplayName, row.SourceOU, row.TargetOU))
	}

	return &SimulateResult{
		Action:       "migration",
		TargetDN:     "",
		Changes:      changes,
		WouldSucceed: len(changes) > 0,
		Error:        "",
	}, nil
}

// MigrationExecute executes the migration plan.
func (p *Pool) MigrationExecute(ctx context.Context, plan *MigrationPlan) error {
	for i := range plan.Rows {
		row := &plan.Rows[i]

		if row.Error != "" {
			continue // already in error
		}
		if row.SourceOU == row.TargetOU {
			continue // already in the right place
		}
		if row.UserDN == "" {
			row.Error = "UserDN manquant"
			continue
		}

		if err := p.UserMove(ctx, row.UserDN, row.TargetOU); err != nil {
			row.Error = fmt.Sprintf("déplacement: %v", err)
			continue
		}

		// Update the class group memberships if needed
		// (the exact logic depends on how the groups are named)
		// For now, only log
		fmt.Printf("ad: migration %s -> %s OK\n", row.SAMAccountName, row.TargetOU)
	}

	return nil
}

// MigrationGroupsByOU updates the group memberships based on the OU
// (e.g. the group "Classe_6e_A" holds all the students of the matching OU).
func (p *Pool) MigrationGroupsByOU(ctx context.Context, ou string, groupPrefix string) error {
	users, err := p.UserSearch(ctx, ou, "(&(objectClass=user)(objectCategory=person))", []string{"dn", "sAMAccountName"}, 0)
	if err != nil {
		return fmt.Errorf("recherche élèves: %w", err)
	}

	// Build the name of the expected group
	ouName := config.DNName(ou)
	groupCN := groupPrefix + "_" + ouName

	// Find the group
	conn, err := p.Get(ctx)
	if err != nil {
		return err
	}
	defer p.Put(conn)

	filter := fmt.Sprintf("(&(objectClass=group)(cn=%s))", ldap.EscapeFilter(groupCN))
	req := ldap.NewSearchRequest(p.cfg.BaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 1, 0, false, filter, []string{"dn"}, nil)
	res, err := conn.Search(req)
	if err != nil || len(res.Entries) == 0 {
		return fmt.Errorf("groupe %s introuvable", groupCN)
	}
	groupDN := res.Entries[0].DN

	// Get the current members
	req = ldap.NewSearchRequest(groupDN, ldap.ScopeBaseObject, ldap.NeverDerefAliases, 1, 0, false,
		"(objectClass=group)", []string{"member"}, nil)
	res, err = conn.Search(req)
	if err != nil {
		return fmt.Errorf("lecture membres groupe: %w", err)
	}
	if len(res.Entries) == 0 {
		return fmt.Errorf("groupe %s introuvable", groupCN)
	}
	if err := completeMembers(conn, res.Entries); err != nil {
		return err
	}
	currentMembers := map[string]bool{}
	for _, m := range res.Entries[0].GetAttributeValues("member") {
		currentMembers[strings.ToLower(m)] = true
	}

	// Wanted members
	desiredMembers := map[string]bool{}
	for _, u := range users {
		desiredMembers[strings.ToLower(u.DN)] = true
	}

	// Add the missing ones
	for dn := range desiredMembers {
		if !currentMembers[dn] {
			if err := p.GroupAddMember(ctx, groupDN, dn); err != nil {
				fmt.Printf("ad: avertissement: ajout %s à %s: %v\n", dn, groupCN, err)
			}
		}
	}

	// Remove the extra ones
	for dn := range currentMembers {
		if !desiredMembers[dn] {
			if err := p.GroupRemoveMember(ctx, groupDN, dn); err != nil {
				fmt.Printf("ad: avertissement: retrait %s de %s: %v\n", dn, groupCN, err)
			}
		}
	}

	return nil
}
