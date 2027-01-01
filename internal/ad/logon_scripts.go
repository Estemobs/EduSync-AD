// Package ad handles the logon scripts, M15 of the
// roadmap.
//
// Every operation follows the pattern: Validate() → Simulate() → Execute() → Audit()
// (ROADMAP_GO_MIGRATION.md §3). The simulation mode is the default path.
//
// The scriptPath attribute holds the name of a file of the NETLOGON share, not
// the content of the script. The name supports the variables %USERNAME%,
// %FULLNAME%, %OU%, %GROUP%, %EMAIL%.
package ad

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/go-ldap/ldap/v3"
)

// Sentinel errors for the logon scripts.
// ErrUserDNManquant is defined in profiles.go (same package).
var (
	// ErrScriptVide is returned when the name of the script file is empty.
	ErrScriptVide = errors.New("ad: nom du fichier de script obligatoire")
	// ErrScriptChemin is returned when the name is not a path relative to the
	// NETLOGON share.
	ErrScriptChemin = errors.New("ad: indiquer un nom de fichier du partage NETLOGON (exemple : connexion.bat), sans lecteur, « \\\\serveur » ni « .. »")
	// ErrScriptExtension is returned when Windows would not start this file.
	ErrScriptExtension = errors.New("ad: extension attendue : .bat, .cmd ou .vbs (un script PowerShell se lance depuis un .bat ou une GPO)")
)

// ScriptParams describes the parameters that set a logon script.
type ScriptParams struct {
	UserDN string // DN of the target user
	Script string // script file, relative to the NETLOGON share
}

// Validate checks that the parameters are consistent.
func (p *ScriptParams) Validate() error {
	if p.UserDN == "" {
		return ErrUserDNManquant
	}
	// Percent signs are checked once the variables are resolved.
	return validateScriptPath(strings.ReplaceAll(p.Script, "%", "_"))
}

// validateScriptPath checks that path names a script below the NETLOGON share.
func validateScriptPath(path string) error {
	if strings.TrimSpace(path) == "" {
		return ErrScriptVide
	}
	for _, r := range path {
		if r < ' ' || strings.ContainsRune(`<>:"/|?*%`, r) {
			return ErrScriptChemin
		}
	}
	parts := strings.Split(path, `\`)
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return ErrScriptChemin
		}
	}
	name := parts[len(parts)-1]
	dot := strings.LastIndex(name, ".")
	if dot < 0 {
		return ErrScriptExtension
	}
	switch strings.ToLower(name[dot:]) {
	case ".bat", ".cmd", ".vbs":
	default:
		return ErrScriptExtension
	}
	if strings.TrimSpace(name[:dot]) == "" {
		return ErrScriptVide
	}
	return nil
}

// ScriptResult describes the result of a script operation.
type ScriptResult struct {
	UserDN   string // DN of the user
	Script   string // file after the variables are resolved
	Statut   string // "succes" | "echec" | "skip"
	Detaille string // detail / error message
}

// resoudreVariablesScript replaces the variables %USERNAME%, %FULLNAME%, %OU%,
// %GROUP%, %EMAIL% with their values.
func resoudreVariablesScript(contenu string, u *User) string {
	contenu = strings.ReplaceAll(contenu, "%USERNAME%", u.SAMAccountName)
	contenu = strings.ReplaceAll(contenu, "%FULLNAME%", u.DisplayName)
	contenu = strings.ReplaceAll(contenu, "%OU%", config.DNOUName(u.OU))
	contenu = strings.ReplaceAll(contenu, "%EMAIL%", u.Email)

	// %GROUP%: the group of the account (ScriptSimulate refuses if there are several).
	groupe := ""
	if len(u.MemberOf) > 0 {
		groupe = config.DNName(u.MemberOf[0])
	}
	contenu = strings.ReplaceAll(contenu, "%GROUP%", groupe)

	return contenu
}

// ScriptSimulate simulates the change of a script (checks that the user exists,
// resolves the variables, does not change the AD).
func (p *Pool) ScriptSimulate(ctx context.Context, params ScriptParams) (*ScriptResult, error) {
	if err := params.Validate(); err != nil {
		return nil, err
	}

	u, err := p.UserGet(ctx, params.UserDN)
	if err != nil {
		return &ScriptResult{
			UserDN:   params.UserDN,
			Statut:   "echec",
			Detaille: fmt.Sprintf("utilisateur introuvable: %v", err),
		}, nil
	}

	script := resoudreVariablesScript(params.Script, u)
	err = validateScriptPath(script)
	if strings.Contains(params.Script, "%GROUP%") && len(u.MemberOf) != 1 {
		// With several groups, the first one is arbitrary: refuse to guess.
		err = fmt.Errorf("ad: %%GROUP%% demande un compte membre d'un seul groupe (ici : %d)", len(u.MemberOf))
	}
	if err != nil {
		return &ScriptResult{
			UserDN:   u.DN,
			Script:   script,
			Statut:   "echec",
			Detaille: err.Error(),
		}, nil
	}

	return &ScriptResult{
		UserDN:   u.DN,
		Script:   script,
		Statut:   "succes",
		Detaille: fmt.Sprintf("script %s à appliquer pour %s", script, u.SAMAccountName),
	}, nil
}

// ScriptExecute really applies the script (writes the scriptPath attribute).
func (p *Pool) ScriptExecute(ctx context.Context, params ScriptParams) (*ScriptResult, error) {
	if err := params.Validate(); err != nil {
		return nil, err
	}

	sim, err := p.ScriptSimulate(ctx, params)
	if err != nil {
		return nil, err
	}
	if sim.Statut == "echec" {
		return sim, fmt.Errorf("simulation échouée: %s", sim.Detaille)
	}

	conn, err := p.Get(ctx)
	if err != nil {
		return nil, err
	}
	defer p.Put(conn)

	modReq := ldap.NewModifyRequest(params.UserDN, nil)
	modReq.Replace("scriptPath", []string{sim.Script})
	if err := conn.Modify(modReq); err != nil {
		return &ScriptResult{
			UserDN:   sim.UserDN,
			Script:   sim.Script,
			Statut:   "echec",
			Detaille: fmt.Sprintf("écriture scriptPath: %v", err),
		}, nil
	}

	sim.Statut = "succes"
	sim.Detaille = fmt.Sprintf("script %s appliqué sur %s", sim.Script, sim.UserDN)
	return sim, nil
}
