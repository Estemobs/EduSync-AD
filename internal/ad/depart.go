// Package ad handles the departures (disabling + scheduled archiving) of the
// Active Directory user accounts.
//
// Every operation follows the pattern: Validate() → Simulate() → Execute() → Audit()
// (ROADMAP_GO_MIGRATION.md §3). The simulation mode is the default path.
package ad

import (
	"context"
	"errors"
	"fmt"
)

// DepartMode is the way a departure is processed.
type DepartMode string

const (
	DepartModeImmediat  DepartMode = "immediat"  // immediate disabling
	DepartModeDiffere   DepartMode = "differe"   // disabling + scheduled purge
	DepartModeRestaurer DepartMode = "restaurer" // an account is enabled again
)

// DepartParams describes the parameters of a single departure.
type DepartParams struct {
	UserDN     string     // DN of the user
	Mode       DepartMode // mode de traitement
	DelaiJours int        // delay before the purge (days, 0 = default 30)
	Motif      string     // reason of the departure (audit)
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
	Statut         string // "succes" | "echec" | "skip"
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

	alreadyDisabled := !u.Enabled

	switch params.Mode {
	case DepartModeImmediat:
		if alreadyDisabled {
			return &DepartResult{
				UserDN:         u.DN,
				SAMAccountName: u.SAMAccountName,
				DisplayName:    u.DisplayName,
				Mode:           params.Mode,
				Statut:         "skip",
				Detail:         "account already disabled",
			}, nil
		}
		return &DepartResult{
			UserDN:         u.DN,
			SAMAccountName: u.SAMAccountName,
			DisplayName:    u.DisplayName,
			Mode:           params.Mode,
			Statut:         "succes",
			Detail:         "immediate deactivation",
		}, nil

	case DepartModeDiffere:
		if alreadyDisabled {
			return &DepartResult{
				UserDN:         u.DN,
				SAMAccountName: u.SAMAccountName,
				DisplayName:    u.DisplayName,
				Mode:           params.Mode,
				DelaiJours:     params.DelaiJours,
				Statut:         "skip",
				Detail:         "account already disabled",
			}, nil
		}
		return &DepartResult{
			UserDN:         u.DN,
			SAMAccountName: u.SAMAccountName,
			DisplayName:    u.DisplayName,
			Mode:           params.Mode,
			DelaiJours:     params.DelaiJours,
			Statut:         "succes",
			Detail:         fmt.Sprintf("deactivation + purge in %d days", params.DelaiJours),
		}, nil

	case DepartModeRestaurer:
		if !alreadyDisabled {
			return &DepartResult{
				UserDN:         u.DN,
				SAMAccountName: u.SAMAccountName,
				DisplayName:    u.DisplayName,
				Mode:           params.Mode,
				Statut:         "skip",
				Detail:         "account already active",
			}, nil
		}
		return &DepartResult{
			UserDN:         u.DN,
			SAMAccountName: u.SAMAccountName,
			DisplayName:    u.DisplayName,
			Mode:           params.Mode,
			Statut:         "succes",
			Detail:         "reactivation of the account",
		}, nil
	}

	return &DepartResult{
		UserDN: params.UserDN,
		Statut: "echec",
		Detail: "mode not handled",
	}, nil
}

// DepartExecute executes a departure (disabling / enabling again).
func (p *Pool) DepartExecute(ctx context.Context, params DepartParams) (*DepartResult, error) {
	if err := params.Validate(); err != nil {
		return nil, err
	}

	sim, err := p.DepartSimulate(ctx, params)
	if err != nil {
		return nil, err
	}
	if sim.Statut == "skip" {
		return sim, nil
	}
	if sim.Statut == "echec" {
		return sim, fmt.Errorf("simulation failed: %s", sim.Detail)
	}

	switch params.Mode {
	case DepartModeImmediat:
		if err := p.UserEnable(ctx, params.UserDN, false); err != nil {
			return &DepartResult{
				UserDN: params.UserDN,
				Statut: "echec",
				Detail: err.Error(),
			}, nil
		}

	case DepartModeDiffere:
		if err := p.UserEnable(ctx, params.UserDN, false); err != nil {
			return &DepartResult{
				UserDN: params.UserDN,
				Statut: "echec",
				Detail: err.Error(),
			}, nil
		}

	case DepartModeRestaurer:
		if err := p.UserEnable(ctx, params.UserDN, true); err != nil {
			return &DepartResult{
				UserDN: params.UserDN,
				Statut: "echec",
				Detail: err.Error(),
			}, nil
		}
	}

	sim.Statut = "succes"
	return sim, nil
}

// DepartBulkParams describes a bulk departure operation (by OU or list of DNs).
type DepartBulkParams struct {
	UserDNs    []string // DNs of the users (empty = everyone in the OU)
	OU         string   // OU used to select all its users
	Mode       DepartMode
	DelaiJours int
	Motif      string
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
