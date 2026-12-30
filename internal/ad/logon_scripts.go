// Package ad fournit la gestion des scripts de connexion selon M15 de la
// roadmap.
//
// Chaque opération suit le pattern : Validate() → Simulate() → Execute() → Audit()
// (ROADMAP_GO_MIGRATION.md §3). Le mode simulation est le chemin par défaut.
//
// L'attribut scriptPath contient le nom d'un fichier du partage NETLOGON, pas
// le contenu du script. Le nom supporte les variables %USERNAME%, %FULLNAME%,
// %OU%, %GROUP%, %EMAIL%.
package ad

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/go-ldap/ldap/v3"
)

// Sentinelles d'erreur pour les scripts de connexion.
// ErrUserDNManquant est définie dans profiles.go (même package).
var (
	// ErrScriptVide est retournée quand le nom du fichier de script est vide.
	ErrScriptVide = errors.New("ad: nom du fichier de script obligatoire")
	// ErrScriptChemin est retournée quand le nom n'est pas un chemin relatif au
	// partage NETLOGON.
	ErrScriptChemin = errors.New("ad: indiquer un nom de fichier du partage NETLOGON (exemple : connexion.bat), sans lecteur, « \\\\serveur » ni « .. »")
	// ErrScriptExtension est retournée quand Windows ne lancerait pas ce fichier.
	ErrScriptExtension = errors.New("ad: extension attendue : .bat, .cmd ou .vbs (un script PowerShell se lance depuis un .bat ou une GPO)")
)

// ScriptParams décrit les paramètres de définition d'un script de connexion.
type ScriptParams struct {
	UserDN string // DN de l'utilisateur cible
	Script string // fichier du script, relatif au partage NETLOGON
}

// Validate vérifie la cohérence des paramètres.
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

// ScriptResult décrit le résultat d'une opération de script.
type ScriptResult struct {
	UserDN   string // DN de l'utilisateur
	Script   string // fichier après résolution des variables
	Statut   string // "succes" | "echec" | "skip"
	Detaille string // détail / message d'erreur
}

// resoudreVariablesScript remplace les variables %USERNAME%, %FULLNAME%, %OU%,
// %GROUP%, %EMAIL% par leurs valeurs.
func resoudreVariablesScript(contenu string, u *User) string {
	contenu = strings.ReplaceAll(contenu, "%USERNAME%", u.SAMAccountName)
	contenu = strings.ReplaceAll(contenu, "%FULLNAME%", u.DisplayName)
	contenu = strings.ReplaceAll(contenu, "%OU%", extraireNomOU(u.OU))
	contenu = strings.ReplaceAll(contenu, "%EMAIL%", u.Email)

	// %GROUP% : le groupe du compte (ScriptSimulate refuse s'il y en a plusieurs).
	groupe := ""
	if len(u.MemberOf) > 0 {
		groupe = extraireNomCN(u.MemberOf[0])
	}
	contenu = strings.ReplaceAll(contenu, "%GROUP%", groupe)

	return contenu
}

// extraireNomCN extrait le CN depuis un DN de groupe.
func extraireNomCN(dn string) string {
	parts := strings.Split(dn, ",")
	if len(parts) > 0 {
		premiere := strings.TrimSpace(parts[0])
		if strings.HasPrefix(strings.ToUpper(premiere), "CN=") {
			return strings.TrimPrefix(premiere, "CN=")
		}
	}
	return ""
}

// ScriptSimulate simule l'application d'un script (vérifie l'existence,
// résout les variables, ne modifie pas l'AD).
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

// ScriptExecute applique réellement le script (écrit l'attribut scriptPath).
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
