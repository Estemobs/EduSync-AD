// Package ad handles the departures (disabling + scheduled archiving) of the
// Active Directory user accounts.
//
// Every operation follows the pattern: Validate() → Simulate() → Execute() → Audit()
// (docs/ARCHITECTURE.md). The simulation mode is the default path.
package ad

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// DepartMode is the way a departure is processed.
type DepartMode string

const (
	DepartModeImmediat  DepartMode = "immediat"  // immediate disabling
	DepartModeDiffere   DepartMode = "differe"   // disabling + archive OU + planned deletion
	DepartModeRestaurer DepartMode = "restaurer" // an account is enabled again
)

// ErrNoArchiveOU is returned for a deferred departure without an archive OU.
var ErrNoArchiveOU = errors.New("ad: no archive OU is set")

// DepartParams describes the parameters of a single departure.
type DepartParams struct {
	UserDN     string     // DN of the user
	Mode       DepartMode // processing mode
	DelaiJours int        // delay before the purge (days, 0 = default 30)
	Motif      string     // reason of the departure (audit)
	ArchiveOU  string     // OU that receives the account in deferred mode
}

// Validate checks that the parameters are consistent.
func (p *DepartParams) Validate() error {
	if p.UserDN == "" {
		return errors.New("ad: user DN required for a departure")
	}
	switch p.Mode {
	case DepartModeImmediat, DepartModeDiffere, DepartModeRestaurer:
	default:
		return errors.New("ad: invalid departure mode")
	}
	if p.Mode == DepartModeDiffere && p.DelaiJours <= 0 {
		p.DelaiJours = 30 // default: 30 days
	}
	return nil
}

// DepartResult describes the result of a departure operation.
type DepartResult struct {
	UserDN         string
	SAMAccountName string
	DisplayName    string
	Mode           DepartMode
	DelaiJours     int
	ArchiveOU      string   // OU of the archive, as the directory writes it
	Groups         []string // groups to remove (simulation) or removed (execution)
	Statut         string   // "succes" | "echec" | "skip"
	Detail         string
}

// DepartSimulate simulates a departure (checks that the account exists, and its state).
func (p *Pool) DepartSimulate(ctx context.Context, params DepartParams) (*DepartResult, error) {
	if err := params.Validate(); err != nil {
		return nil, err
	}

	u, err := p.UserGet(ctx, params.UserDN)
	if err != nil {
		return &DepartResult{
			UserDN: params.UserDN,
			Statut: "echec",
			Detail: err.Error(),
		}, nil
	}

	res := &DepartResult{
		UserDN:         u.DN,
		SAMAccountName: u.SAMAccountName,
		DisplayName:    u.DisplayName,
		Mode:           params.Mode,
		Groups:         u.MemberOf,
		Statut:         "succes",
	}
	switch params.Mode {
	case DepartModeImmediat:
		// Groups left by an earlier departure can still be removed.
		if !u.Enabled && len(u.MemberOf) == 0 {
			res.Statut, res.Detail = "skip", "account already disabled, without groups"
			return res, nil
		}
		res.Detail = fmt.Sprintf("immediate deactivation, removal from %d group(s)", len(u.MemberOf))

	case DepartModeDiffere:
		// An account already disabled can still be archived.
		res.DelaiJours = params.DelaiJours
		if res.ArchiveOU, err = p.checkArchiveOU(ctx, u.DN, params.ArchiveOU); err != nil {
			res.Statut, res.Detail = "echec", err.Error()
			return res, nil
		}
		res.Detail = fmt.Sprintf("deactivation, removal from %d group(s), move to %s, deletion to confirm in %d days",
			len(u.MemberOf), res.ArchiveOU, params.DelaiJours)

	case DepartModeRestaurer:
		if u.Enabled {
			res.Statut, res.Detail = "skip", "account already active"
			return res, nil
		}
		res.Detail = "reactivation of the account"
	}
	return res, nil
}

// checkArchiveOU refuses an archiving that could only be half done. It returns
// the DN as the directory writes it, so that the planned deletions compare.
func (p *Pool) checkArchiveOU(ctx context.Context, userDN, archiveOU string) (string, error) {
	if archiveOU == "" {
		return "", ErrNoArchiveOU
	}
	ou, err := p.OUGet(ctx, archiveOU)
	if err != nil {
		return "", fmt.Errorf("archive OU: %w", err)
	}
	return ou.DN, p.verifier("move_user", userDN, ou.DN)
}

// DepartExecute executes a departure: the account is disabled first, then
// loses its groups, then is archived, so that a failure on the way never
// leaves an active account behind.
func (p *Pool) DepartExecute(ctx context.Context, params DepartParams) (*DepartResult, error) {
	if err := params.Validate(); err != nil {
		return nil, err
	}

	sim, err := p.DepartSimulate(ctx, params)
	if err != nil {
		return nil, err
	}
	if sim.Statut == "skip" {
		sim.Groups = nil // nothing was removed
		return sim, nil
	}
	if sim.Statut == "echec" {
		return sim, fmt.Errorf("simulation failed: %s", sim.Detail)
	}

	groups := sim.Groups
	sim.Groups = nil
	if err := p.UserEnable(ctx, sim.UserDN, params.Mode == DepartModeRestaurer); err != nil {
		sim.Statut, sim.Detail = "echec", err.Error()
		return sim, nil
	}
	if params.Mode == DepartModeRestaurer {
		return sim, nil
	}

	var kept []string
	for _, group := range groups {
		if err := p.GroupRemoveMember(ctx, group, sim.UserDN); err != nil {
			kept = append(kept, err.Error())
			continue
		}
		sim.Groups = append(sim.Groups, group)
	}
	sim.Detail = fmt.Sprintf("account disabled, removed from %d group(s)", len(sim.Groups))

	if params.Mode == DepartModeDiffere && !strings.EqualFold(parentDN(sim.UserDN), sim.ArchiveOU) {
		if err := p.UserMove(ctx, sim.UserDN, sim.ArchiveOU); err != nil {
			sim.Statut = "echec"
			sim.Detail += ", but not archived: " + err.Error()
			return sim, nil
		}
		sim.UserDN = rdnFromDN(sim.UserDN) + "," + sim.ArchiveOU
		sim.Detail += ", moved to " + sim.ArchiveOU
	}
	if len(kept) > 0 {
		sim.Detail += fmt.Sprintf(" ; %d group(s) kept: %s", len(kept), strings.Join(kept, " ; "))
	}
	return sim, nil
}

// DeletionCheck tells whether the account of a planned deletion can be deleted
// now: it must still be at this DN, with the same username, and disabled.
func (p *Pool) DeletionCheck(ctx context.Context, userDN, sam string) error {
	u, err := p.UserGet(ctx, userDN)
	if err != nil {
		return err
	}
	if !strings.EqualFold(u.SAMAccountName, sam) {
		return fmt.Errorf("ad: %s is now the account %s, not %s", userDN, u.SAMAccountName, sam)
	}
	if u.Enabled {
		return fmt.Errorf("ad: the account %s is active again", sam)
	}
	return p.verifier("delete_user", userDN)
}

// DepartBulkParams describes a bulk departure operation (by OU or list of DNs).
type DepartBulkParams struct {
	UserDNs    []string // DNs of the users (empty = everyone in the OU)
	OU         string   // OU used to select all its users
	Mode       DepartMode
	DelaiJours int
	Motif      string
	ArchiveOU  string
}

// Validate checks the bulk parameters.
func (p *DepartBulkParams) Validate() error {
	if len(p.UserDNs) == 0 && p.OU == "" {
		return errors.New("ad: at least one user DN or one OU is required")
	}
	switch p.Mode {
	case DepartModeImmediat, DepartModeDiffere, DepartModeRestaurer:
	default:
		return errors.New("ad: invalid departure mode")
	}
	if p.Mode == DepartModeDiffere && p.DelaiJours <= 0 {
		p.DelaiJours = 30
	}
	return nil
}

// DepartBulkExecute processes several departures in one operation.
func (p *Pool) DepartBulkExecute(ctx context.Context, params DepartBulkParams) ([]DepartResult, error) {
	if err := params.Validate(); err != nil {
		return nil, err
	}

	var users []*User
	var err error

	if len(params.UserDNs) > 0 {
		for _, dn := range params.UserDNs {
			u, e := p.UserGet(ctx, dn)
			if e == nil {
				users = append(users, u)
			}
		}
	} else {
		users, err = p.UserSearch(ctx, params.OU,
			"(&(objectClass=user)(objectCategory=person))",
			[]string{"dn", "sAMAccountName", "displayName", "userAccountControl"}, 0)
		if err != nil {
			return nil, fmt.Errorf("searching for users in %s: %w", params.OU, err)
		}
	}

	results := make([]DepartResult, 0, len(users))
	for _, u := range users {
		// Skip the accounts that are already in the target state
		alreadyDisabled := !u.Enabled
		if params.Mode == DepartModeImmediat && alreadyDisabled {
			results = append(results, DepartResult{
				UserDN:         u.DN,
				SAMAccountName: u.SAMAccountName,
				DisplayName:    u.DisplayName,
				Mode:           params.Mode,
				Statut:         "skip",
				Detail:         "already disabled",
			})
			continue
		}
		if params.Mode == DepartModeRestaurer && !alreadyDisabled {
			results = append(results, DepartResult{
				UserDN:         u.DN,
				SAMAccountName: u.SAMAccountName,
				DisplayName:    u.DisplayName,
				Mode:           params.Mode,
				Statut:         "skip",
				Detail:         "already active",
			})
			continue
		}

		simParams := DepartParams{
			UserDN:     u.DN,
			Mode:       params.Mode,
			DelaiJours: params.DelaiJours,
			Motif:      params.Motif,
			ArchiveOU:  params.ArchiveOU,
		}
		result, err := p.DepartExecute(ctx, simParams)
		if err != nil {
			result = &DepartResult{
				UserDN:         u.DN,
				SAMAccountName: u.SAMAccountName,
				DisplayName:    u.DisplayName,
				Mode:           params.Mode,
				Statut:         "echec",
				Detail:         err.Error(),
			}
		}
		results = append(results, *result)
	}

	return results, nil
}
