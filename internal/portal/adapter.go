package portal

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/estemobs/EduSync-AD/internal/ad"
	"github.com/estemobs/EduSync-AD/internal/grouptemplates"
	"github.com/go-ldap/ldap/v3"
)

// errAnnuaireAbsent is returned when no LDAP pool is provided.
var errAnnuaireAbsent = errors.New("portal: aucun annuaire configuré")

// attributsUtilisateur lists the attributes read to identify an account
// (same attributes as `core/portal.py::AdDirectory`).
var attributsUtilisateur = []string{
	"cn", "sAMAccountName", "displayName", "mail", "userAccountControl",
}

// PoolAnnuaire adapts an LDAP pool of the ad package to the Annuaire interface.
//
// All the writes go through the pool: the RBAC safeguard
// (`Pool.SetPolicy`) therefore applies automatically, as for the other
// modules. This is the directory injected in production; the tests use an
// in-memory implementation.
type PoolAnnuaire struct {
	// Pool is the LDAP pool shared with the application.
	Pool *ad.Pool
	// BaseDN restricts the searches; empty = configured root of the pool.
	BaseDN string
	// ConfigDir holds the settings saved by the group templates; empty = none.
	ConfigDir string
	// Contexte is the context of the LDAP calls; nil = context.Background().
	Contexte context.Context
}

// contexte returns the context to use.
func (a *PoolAnnuaire) contexte() context.Context {
	if a.Contexte != nil {
		return a.Contexte
	}
	return context.Background()
}

// racine returns the search base.
func (a *PoolAnnuaire) racine() string {
	if a.BaseDN != "" {
		return a.BaseDN
	}
	if a.Pool != nil {
		return a.Pool.BaseDN()
	}
	return ""
}

// nomComplet returns the cn of the account, or else its displayName.
func nomComplet(u *ad.User) string {
	if u.CN != "" {
		return u.CN
	}
	return u.DisplayName
}

// TrouverUtilisateur resolves an identifier or a mail address.
//
// A value holding "@" is searched on the mail attribute, otherwise on
// sAMAccountName, like `find_user` on the Python side.
func (a *PoolAnnuaire) TrouverUtilisateur(requete string) (*Utilisateur, error) {
	if a.Pool == nil {
		return nil, errAnnuaireAbsent
	}
	valeur := strings.TrimSpace(requete)
	if valeur == "" {
		return nil, nil
	}

	attribut := "sAMAccountName"
	if strings.Contains(valeur, "@") {
		attribut = "mail"
	}
	filtre := fmt.Sprintf("(&(objectClass=user)(objectCategory=person)(%s=%s))",
		attribut, ldap.EscapeFilter(valeur))

	utilisateurs, err := a.Pool.UserSearch(a.contexte(), a.racine(), filtre,
		attributsUtilisateur, 2)
	if err != nil {
		return nil, err
	}
	if len(utilisateurs) == 0 {
		return nil, nil
	}
	utilisateur := utilisateurs[0]
	if utilisateur.SAMAccountName == "" {
		return nil, nil
	}
	return &Utilisateur{
		DN:        utilisateur.DN,
		SAM:       utilisateur.SAMAccountName,
		CN:        nomComplet(utilisateur),
		Mail:      utilisateur.Email,
		Desactive: !utilisateur.Enabled,
	}, nil
}

// DefinirMotDePasse resets the password of an account.
func (a *PoolAnnuaire) DefinirMotDePasse(dn, motDePasse string) error {
	if a.Pool == nil {
		return errAnnuaireAbsent
	}
	return a.Pool.UserResetPassword(a.contexte(), dn, motDePasse)
}

// IdentifiantsExistants returns the sAMAccountName values already assigned, in
// lowercase (case-insensitive comparison).
func (a *PoolAnnuaire) IdentifiantsExistants() (map[string]bool, error) {
	if a.Pool == nil {
		return nil, errAnnuaireAbsent
	}
	utilisateurs, err := a.Pool.UserSearch(a.contexte(), a.racine(), "",
		[]string{"sAMAccountName"}, 0)
	if err != nil {
		return nil, err
	}
	existants := make(map[string]bool, len(utilisateurs))
	for _, utilisateur := range utilisateurs {
		if utilisateur.SAMAccountName != "" {
			existants[strings.ToLower(utilisateur.SAMAccountName)] = true
		}
	}
	return existants, nil
}

// CreerCompte creates the approved account then requires a password change at
// the first login (pwdLastSet = 0), like
// `create_user(..., force_password_change=True)` on the Python side.
//
// If the account was created but the next steps fail, it is deleted:
// a clear failure is better than an orphan account without a password.
func (a *PoolAnnuaire) CreerCompte(compte CompteCreation, motDePasse string) error {
	if a.Pool == nil {
		return errAnnuaireAbsent
	}
	utilisateur, err := a.Pool.UserCreate(a.contexte(), ad.UserCreateParams{
		SAMAccountName:    compte.Identifiant,
		UserPrincipalName: compte.UPN,
		DisplayName:       compte.Nom,
		GivenName:         compte.Prenom,
		SN:                compte.Famille,
		Email:             compte.Mail,
		InitialPassword:   motDePasse,
		OU:                compte.OU,
		Enabled:           true,
	})
	if err != nil {
		return err
	}
	if err := a.Pool.PasswordExpire(a.contexte(), utilisateur.DN); err != nil {
		// Deletion of the orphan account (may fail if the delegated role does not
		// allow deletion: the log will report it).
		_ = a.Pool.UserDelete(a.contexte(), utilisateur.DN)
		return err
	}
	if a.ConfigDir != "" {
		// The account is usable without them: log instead of failing.
		if _, err := grouptemplates.ApplyToAccount(a.contexte(), a.Pool, a.ConfigDir, utilisateur.DN, compte.Identifiant); err != nil {
			log.Printf("portal: %s: %v", compte.Identifiant, err)
		}
	}
	return nil
}
