// Package ad handles the user profiles (roaming, local, mandatory),
// M13 of the roadmap.
//
// Every operation follows the pattern: Validate() → Simulate() → Execute() → Audit()
// (ROADMAP_GO_MIGRATION.md §3). The simulation mode is the default path.
package ad

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/go-ldap/ldap/v3"
)

// ProfileType is the type of user profile.
type ProfileType string

const (
	// ProfileTypeItinerant: roaming profile stored on a server.
	ProfileTypeItinerant ProfileType = "itinérant"
	// ProfileTypeLocal: profile stored locally on the computer.
	ProfileTypeLocal ProfileType = "local"
	// ProfileTypeObligatoire: mandatory profile (.man), cannot be changed.
	ProfileTypeObligatoire ProfileType = "obligatoire"
)

// Valide checks that the profile type is known.
func (t ProfileType) Valide() bool {
	switch t {
	case ProfileTypeItinerant, ProfileTypeLocal, ProfileTypeObligatoire:
		return true
	}
	return false
}

// Sentinel errors for the profiles.
var (
	// ErrUserDNManquant is returned when the DN of the user is missing.
	ErrUserDNManquant = errors.New("ad: DN de l'utilisateur obligatoire pour le profil")
	// ErrProfileTypeInvalide is returned when the profile type is unknown.
	ErrProfileTypeInvalide = errors.New("ad: type de profil invalide")
	// ErrCheminProfilManquant is returned when the path is required but missing.
	ErrCheminProfilManquant = errors.New("ad: chemin de profil obligatoire pour ce type")
)

// ProfileParams describes the parameters that set a user profile.
type ProfileParams struct {
	UserDN string      // DN of the target user
	Type   ProfileType // profile type (roaming, local, mandatory)
	Chemin string      // profile path (e.g. \\srv\profil\%USERNAME%)
}

// Validate checks that the parameters are consistent.
func (p *ProfileParams) Validate() error {
	if p.UserDN == "" {
		return ErrUserDNManquant
	}
	if !p.Type.Valide() {
		return ErrProfileTypeInvalide
	}
	// The path is required for roaming and mandatory profiles.
	if (p.Type == ProfileTypeItinerant || p.Type == ProfileTypeObligatoire) && p.Chemin == "" {
		return ErrCheminProfilManquant
	}
	return nil
}

// ProfileResult describes the result of a profile operation.
type ProfileResult struct {
	UserDN         string      // DN of the user
	SAMAccountName string      // identifier of the user
	Type           ProfileType // applied type
	CheminResolve  string      // path after the variables are resolved
	Statut         string      // "succes" | "echec" | "skip"
	Detaille       string      // detail / error message
}

// resoudreVariables replaces %USERNAME%, %SAM% and %OU% with their values.
func resoudreVariables(chemin, samAccountName, ouNom string) string {
	chemin = strings.ReplaceAll(chemin, "%USERNAME%", samAccountName)
	chemin = strings.ReplaceAll(chemin, "%SAM%", samAccountName)
	chemin = strings.ReplaceAll(chemin, "%OU%", ouNom)
	return chemin
}

// ProfileSimulate simulates the change of a profile (checks that the user exists, resolves the variables).
func (p *Pool) ProfileSimulate(ctx context.Context, params ProfileParams) (*ProfileResult, error) {
	if err := params.Validate(); err != nil {
		return nil, err
	}

	u, err := p.UserGet(ctx, params.UserDN)
	if err != nil {
		return &ProfileResult{
			UserDN:   params.UserDN,
			Type:     params.Type,
			Statut:   "echec",
			Detaille: fmt.Sprintf("utilisateur introuvable: %v", err),
		}, nil
	}

	cheminResolve := resoudreVariables(params.Chemin, u.SAMAccountName, config.DNOUName(u.DN))

	return &ProfileResult{
		UserDN:         u.DN,
		SAMAccountName: u.SAMAccountName,
		Type:           params.Type,
		CheminResolve:  cheminResolve,
		Statut:         "succes",
		Detaille:       fmt.Sprintf("profil %s à appliquer: %s", params.Type, cheminResolve),
	}, nil
}

// ProfileExecute really applies the profile (writes the profilePath attribute on the user).
func (p *Pool) ProfileExecute(ctx context.Context, params ProfileParams) (*ProfileResult, error) {
	if err := params.Validate(); err != nil {
		return nil, err
	}

	sim, err := p.ProfileSimulate(ctx, params)
	if err != nil {
		return nil, err
	}
	if sim.Statut == "echec" {
		return sim, fmt.Errorf("simulation échouée: %s", sim.Detaille)
	}

	// Work out the value to write to the profilePath attribute.
	var profilePath string
	switch params.Type {
	case ProfileTypeLocal:
		profilePath = "" // local profile: no profile path
	case ProfileTypeObligatoire:
		// The path must end with .man to be mandatory.
		if !strings.HasSuffix(strings.ToLower(sim.CheminResolve), ".man") {
			sim.CheminResolve += ".man"
		}
		profilePath = sim.CheminResolve
	default: // ProfileTypeItinerant
		profilePath = sim.CheminResolve
	}

	conn, err := p.Get(ctx)
	if err != nil {
		return nil, err
	}
	defer p.Put(conn)

	modReq := ldap.NewModifyRequest(params.UserDN, nil)
	// AD refuses an empty value: a replace without any value clears the attribute.
	var values []string
	if profilePath != "" {
		values = []string{profilePath}
	}
	modReq.Replace("profilePath", values)
	if err := conn.Modify(modReq); err != nil {
		return &ProfileResult{
			UserDN:         params.UserDN,
			SAMAccountName: sim.SAMAccountName,
			Type:           params.Type,
			CheminResolve:  sim.CheminResolve,
			Statut:         "echec",
			Detaille:       fmt.Sprintf("écriture profilePath: %v", err),
		}, nil
	}

	sim.Statut = "succes"
	sim.Detaille = fmt.Sprintf("profil %s appliqué: %s", params.Type, profilePath)
	return sim, nil
}

// ProfileBulkParams describes a bulk profile operation (by OU or list of DNs).
type ProfileBulkParams struct {
	UserDNs []string // DNs of the users (empty = everyone in the OU)
	OU      string   // OU used to select all its users
	Type    ProfileType
	Chemin  string
}

// Validate checks the bulk parameters.
func (p *ProfileBulkParams) Validate() error {
	if len(p.UserDNs) == 0 && p.OU == "" {
		return errors.New("ad: au moins un user DN ou une OU est obligatoire")
	}
	if !p.Type.Valide() {
		return errors.New("ad: type de profil invalide")
	}
	if (p.Type == ProfileTypeItinerant || p.Type == ProfileTypeObligatoire) && p.Chemin == "" {
		return errors.New("ad: chemin de profil obligatoire pour ce type")
	}
	return nil
}

// ProfileBulkExecute applies the profile to several users.
func (p *Pool) ProfileBulkExecute(ctx context.Context, params ProfileBulkParams) ([]ProfileResult, error) {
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

	results := make([]ProfileResult, 0, len(users))
	for _, u := range users {
		simParams := ProfileParams{
			UserDN: u.DN,
			Type:   params.Type,
			Chemin: params.Chemin,
		}
		result, err := p.ProfileExecute(ctx, simParams)
		if err != nil {
			result = &ProfileResult{
				UserDN:         u.DN,
				SAMAccountName: u.SAMAccountName,
				Type:           params.Type,
				Statut:         "echec",
				Detaille:       err.Error(),
			}
		}
		results = append(results, *result)
	}

	return results, nil
}

var _ = ldap.EscapeFilter // kept for consistency with the other files of the package
