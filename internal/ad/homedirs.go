// Package ad handles the home directories (M17 of the
// roadmap).
//
// Every operation follows the pattern: Validate() → Simulate() → Execute() → Audit()
// (ROADMAP_GO_MIGRATION.md §3). The simulation mode is the default path.
//
// The home directory is stored in the LDAP attributes homeDirectory
// (UNC path) and homeDrive (drive letter).
package ad

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/go-ldap/ldap/v3"
)

// HomeDirType is the type of home directory.
type HomeDirType string

const (
	// HomeDirTypeStandard dossier personnel standard.
	HomeDirTypeStandard HomeDirType = "standard"
	// HomeDirTypePersonnalise dossier personnel personnalise.
	HomeDirTypePersonnalise HomeDirType = "personnalise"
)

// Valide checks that the type of home directory is known.
func (t HomeDirType) Valide() bool {
	switch t {
	case HomeDirTypeStandard, HomeDirTypePersonnalise:
		return true
	}
	return false
}

// Sentinel errors for the home directories.
// ErrUserDNManquant is defined in profiles.go (same package).
var (
	// ErrHomeDirTypeInvalide is returned when the directory type is unknown.
	ErrHomeDirTypeInvalide = errors.New("ad: type de dossier personnel invalide")
	// ErrCheminHomeDirManquant is returned when the path is required but missing.
	ErrCheminHomeDirManquant = errors.New("ad: chemin de dossier personnel obligatoire")
	// ErrLettreLecteurInvalide is returned when the drive letter is invalid.
	ErrLettreLecteurInvalide = errors.New("ad: lettre de lecteur invalide")
)

// HomeDirParams describes the parameters that set a home directory.
type HomeDirParams struct {
	UserDN        string      // DN of the target user
	Type          HomeDirType // type de dossier (standard, personnalise)
	Chemin        string      // chemin UNC (ex: \\srv\homes\%USERNAME%)
	LettreLecteur string      // lettre de lecteur (ex: H)
}

// Validate checks that the parameters are consistent.
func (p *HomeDirParams) Validate() error {
	if p.UserDN == "" {
		return ErrUserDNManquant
	}
	if !p.Type.Valide() {
		return ErrHomeDirTypeInvalide
	}
	if p.Chemin == "" {
		return ErrCheminHomeDirManquant
	}
	if p.LettreLecteur != "" && len(p.LettreLecteur) != 1 {
		return ErrLettreLecteurInvalide
	}
	return nil
}

// HomeDirResult describes the result of a home directory operation.
type HomeDirResult struct {
	UserDN         string      // DN of the user
	SAMAccountName string      // identifier of the user
	Type           HomeDirType // type applique
	Chemin         string      // chemin resolu
	LettreLecteur  string      // lettre de lecteur
	Statut         string      // "succes" | "echec" | "skip"
	Detaille       string      // detail / error message
}

// resoudreVariablesHomeDir replaces the variables %USERNAME%, %SAM%, %FULLNAME%
// with their values.
func resoudreVariablesHomeDir(chemin string, u *User) string {
	chemin = strings.ReplaceAll(chemin, "%USERNAME%", u.SAMAccountName)
	chemin = strings.ReplaceAll(chemin, "%SAM%", u.SAMAccountName)
	chemin = strings.ReplaceAll(chemin, "%FULLNAME%", u.DisplayName)
	return chemin
}

// HomeDirSimulate simulates the change of a home directory (checks that the
// user exists, resolves the variables, does not change the AD).
func (p *Pool) HomeDirSimulate(ctx context.Context, params HomeDirParams) (*HomeDirResult, error) {
	if err := params.Validate(); err != nil {
		return nil, err
	}

	u, err := p.UserGet(ctx, params.UserDN)
	if err != nil {
		return &HomeDirResult{
			UserDN:   params.UserDN,
			Type:     params.Type,
			Statut:   "echec",
			Detaille: fmt.Sprintf("utilisateur introuvable: %v", err),
		}, nil
	}

	cheminResolve := resoudreVariablesHomeDir(params.Chemin, u)

	return &HomeDirResult{
		UserDN:         u.DN,
		SAMAccountName: u.SAMAccountName,
		Type:           params.Type,
		Chemin:         cheminResolve,
		LettreLecteur:  params.LettreLecteur,
		Statut:         "succes",
		Detaille:       fmt.Sprintf("dossier personnel a appliquer pour %s (%s)", u.SAMAccountName, cheminResolve),
	}, nil
}

// HomeDirExecute really applies the home directory (writes homeDirectory
// and homeDrive on the user).
func (p *Pool) HomeDirExecute(ctx context.Context, params HomeDirParams) (*HomeDirResult, error) {
	if err := params.Validate(); err != nil {
		return nil, err
	}

	sim, err := p.HomeDirSimulate(ctx, params)
	if err != nil {
		return nil, err
	}
	if sim.Statut == "echec" {
		return sim, fmt.Errorf("simulation echouee: %s", sim.Detaille)
	}

	conn, err := p.Get(ctx)
	if err != nil {
		return nil, err
	}
	defer p.Put(conn)

	modReq := ldap.NewModifyRequest(params.UserDN, nil)
	modReq.Replace("homeDirectory", []string{sim.Chemin})
	if err := conn.Modify(modReq); err != nil {
		return &HomeDirResult{
			UserDN:         sim.UserDN,
			SAMAccountName: sim.SAMAccountName,
			Type:           params.Type,
			Chemin:         sim.Chemin,
			LettreLecteur:  params.LettreLecteur,
			Statut:         "echec",
			Detaille:       fmt.Sprintf("ecriture homeDirectory: %v", err),
		}, nil
	}

	// Drive letter (homeDrive) if given.
	if params.LettreLecteur != "" {
		modReq = ldap.NewModifyRequest(params.UserDN, nil)
		modReq.Replace("homeDrive", []string{params.LettreLecteur + ":"})
		if err := conn.Modify(modReq); err != nil {
			return &HomeDirResult{
				UserDN:         sim.UserDN,
				SAMAccountName: sim.SAMAccountName,
				Type:           params.Type,
				Chemin:         sim.Chemin,
				LettreLecteur:  params.LettreLecteur,
				Statut:         "echec",
				Detaille:       fmt.Sprintf("ecriture homeDrive: %v", err),
			}, nil
		}
	}

	sim.Statut = "succes"
	sim.Detaille = fmt.Sprintf("dossier personnel applique pour %s (%s, lecteur %s)",
		sim.SAMAccountName, sim.Chemin, params.LettreLecteur)
	return sim, nil
}

// HomeDirBulkParams describes a bulk home directory operation.
type HomeDirBulkParams struct {
	UserDNs       []string    // DNs of the users (empty = everyone in the OU)
	OU            string      // OU used to select all its users
	Type          HomeDirType // type de dossier
	Chemin        string      // chemin UNC
	LettreLecteur string      // lettre de lecteur
}

// Validate checks the bulk parameters.
func (p *HomeDirBulkParams) Validate() error {
	if len(p.UserDNs) == 0 && p.OU == "" {
		return errors.New("ad: au moins un user DN ou une OU est obligatoire")
	}
	if !p.Type.Valide() {
		return ErrHomeDirTypeInvalide
	}
	if p.Chemin == "" {
		return ErrCheminHomeDirManquant
	}
	return nil
}

// HomeDirBulkExecute applies the home directory to several users.
func (p *Pool) HomeDirBulkExecute(ctx context.Context, params HomeDirBulkParams) ([]HomeDirResult, error) {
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
			[]string{"dn", "sAMAccountName", "displayName"}, 0)
		if err != nil {
			return nil, fmt.Errorf("recherche utilisateurs dans %s: %w", params.OU, err)
		}
	}

	results := make([]HomeDirResult, 0, len(users))
	for _, u := range users {
		simParams := HomeDirParams{
			UserDN:        u.DN,
			Type:          params.Type,
			Chemin:        params.Chemin,
			LettreLecteur: params.LettreLecteur,
		}
		result, err := p.HomeDirExecute(ctx, simParams)
		if err != nil {
			result = &HomeDirResult{
				UserDN:         u.DN,
				SAMAccountName: u.SAMAccountName,
				Type:           params.Type,
				Chemin:         params.Chemin,
				LettreLecteur:  params.LettreLecteur,
				Statut:         "echec",
				Detaille:       err.Error(),
			}
		}
		results = append(results, *result)
	}

	return results, nil
}

var _ = ldap.EscapeFilter // kept for consistency with the other files of the package
