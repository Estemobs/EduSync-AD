package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/go-ldap/ldap/v3"

	"github.com/estemobs/EduSync-AD/internal/ad"
	"github.com/estemobs/EduSync-AD/internal/grouptemplates"
)

// AnnuaireAD adapts an Active Directory pool to the API's `Annuaire`
// interface. Every error of the `ad` package is translated into an API error
// (404 for a missing resource, 503 for an unavailable directory).
type AnnuaireAD struct {
	Pool *ad.Pool
	// ConfigDir holds the settings saved by the group templates; empty = none.
	ConfigDir string
	// Forget removes from the local vault the password of an account that the
	// API has just changed or deleted; nil = no vault.
	Forget func(sam string) error
}

// forget drops the vault entry of an account. The directory is already up to
// date, so a failure is logged instead of failing the request.
func (a *AnnuaireAD) forget(sam string) {
	if a.Forget == nil {
		return
	}
	if err := a.Forget(sam); err != nil {
		log.Printf("api: the vault may hold an old password for %s: %v", sam, err)
	}
}

// NewAnnuaireAD builds the adapter of an existing pool.
func NewAnnuaireAD(pool *ad.Pool) *AnnuaireAD {
	return &AnnuaireAD{Pool: pool}
}

// BaseDN returns the root of the connected domain.
func (a *AnnuaireAD) BaseDN() string {
	if a == nil || a.Pool == nil {
		return ""
	}
	return a.Pool.BaseDN()
}

// ─── Users ─────────────────────────────────────────────────────────────────

// ChercherUtilisateurs lists the accounts whose SAM, CN, display name or
// address contain the search text (empty `q` = every account).
func (a *AnnuaireAD) ChercherUtilisateurs(ctx context.Context, requete string,
	limite int) ([]Utilisateur, error) {
	if a == nil || a.Pool == nil {
		return nil, errAnnuaireIndisponible()
	}
	comptes, err := a.Pool.UserSearch(ctx, a.BaseDN(), filtreUtilisateurs(requete), nil, 0)
	if err != nil {
		return nil, traduireErreur(err)
	}
	if limite > 0 && len(comptes) > limite {
		comptes = comptes[:limite]
	}
	utilisateurs := make([]Utilisateur, 0, len(comptes))
	for _, compte := range comptes {
		utilisateurs = append(utilisateurs, versUtilisateur(compte))
	}
	return utilisateurs, nil
}

// ObtenirUtilisateur finds an account by its SAMAccountName.
func (a *AnnuaireAD) ObtenirUtilisateur(ctx context.Context, sam string) (*Utilisateur, error) {
	compte, err := a.chercherUtilisateur(ctx, sam)
	if err != nil || compte == nil {
		return nil, err
	}
	utilisateur := versUtilisateur(compte)
	return &utilisateur, nil
}

// CreerUtilisateur creates an account in the requested OU.
func (a *AnnuaireAD) CreerUtilisateur(ctx context.Context,
	params CreationUtilisateur) (*Utilisateur, error) {
	if a == nil || a.Pool == nil {
		return nil, errAnnuaireIndisponible()
	}
	// An existing account is never silently recreated: the creation fails.
	existant, err := a.chercherUtilisateur(ctx, params.SAM)
	if err != nil {
		return nil, err
	}
	if existant != nil {
		return nil, nouvelleErreurAPI(409, "conflict",
			fmt.Sprintf("The account '%s' already exists", params.SAM), nil)
	}

	domaine := a.Pool.BaseDN()
	upn := params.SAM + "@" + domaineDNS(domaine)
	cree, err := a.Pool.UserCreate(ctx, ad.UserCreateParams{
		SAMAccountName:    params.SAM,
		UserPrincipalName: upn,
		DisplayName:       params.CN,
		GivenName:         params.Prenom,
		SN:                params.Nom,
		InitialPassword:   params.MotDePasse,
		OU:                params.OU,
		Description:       params.Description,
		Email:             params.Mail,
		Enabled:           true,
	})
	if err != nil {
		return nil, traduireErreur(err)
	}
	// An account deleted outside the application may have left its password.
	a.forget(params.SAM)
	if a.ConfigDir != "" {
		// The account is usable without them: log instead of failing.
		if _, err := grouptemplates.ApplyToAccount(ctx, a.Pool, a.ConfigDir, cree.DN, params.SAM); err != nil {
			log.Printf("api: %s: %v", params.SAM, err)
		}
	}
	utilisateur := versUtilisateur(cree)
	return &utilisateur, nil
}

// ModifierUtilisateur applies the given fields (cn, mail, description,
// given_name, sn, ou, active).
func (a *AnnuaireAD) ModifierUtilisateur(ctx context.Context, sam string,
	champs map[string]string) (*Utilisateur, error) {
	compte, err := a.chercherUtilisateur(ctx, sam)
	if err != nil {
		return nil, err
	}
	if compte == nil {
		return nil, ErrIntrouvable("User", sam)
	}

	if nouvelleOU := champs["ou"]; nouvelleOU != "" && nouvelleOU != compte.OU {
		if err := a.Pool.UserMove(ctx, compte.DN, nouvelleOU); err != nil {
			return nil, traduireErreur(err)
		}
		// The DN changed: read the account again before the next steps.
		if compte, err = a.chercherUtilisateur(ctx, sam); err != nil {
			return nil, err
		}
		if compte == nil {
			return nil, ErrIntrouvable("User", sam)
		}
	}

	majs := make([]ad.AttributeUpdate, 0, 4)
	for _, cle := range []struct{ api, ldap string }{
		{"cn", "displayName"},
		{"mail", "mail"},
		{"description", "description"},
		{"given_name", "givenName"},
		{"sn", "sn"},
	} {
		if valeur, ok := champs[cle.api]; ok {
			maj := ad.AttributeUpdate{Nom: cle.ldap}
			if valeur != "" { // the directory refuses empty values: clear instead
				maj.Valeurs = []string{valeur}
			}
			majs = append(majs, maj)
		}
	}
	if len(majs) > 0 {
		if err := a.Pool.UserSetAttributes(ctx, compte.DN, majs); err != nil {
			return nil, traduireErreur(err)
		}
	}
	if valeur, ok := champs["active"]; ok {
		if err := a.Pool.UserEnable(ctx, compte.DN, valeur == "true"); err != nil {
			return nil, traduireErreur(err)
		}
	}

	// Read the real state again rather than composing an approximate answer.
	compte, err = a.Pool.UserGet(ctx, compte.DN)
	if err != nil {
		return nil, traduireErreur(err)
	}
	if compte == nil {
		return nil, ErrIntrouvable("User", sam)
	}
	utilisateur := versUtilisateur(compte)
	return &utilisateur, nil
}

// SupprimerUtilisateur deletes an account.
func (a *AnnuaireAD) SupprimerUtilisateur(ctx context.Context, sam string) error {
	compte, err := a.chercherUtilisateur(ctx, sam)
	if err != nil {
		return err
	}
	if compte == nil {
		return ErrIntrouvable("User", sam)
	}
	if err := a.Pool.UserDelete(ctx, compte.DN); err != nil {
		return traduireErreur(err)
	}
	a.forget(compte.SAMAccountName)
	return nil
}

// ReinitialiserMotDePasse applies a new password without requiring
// the old one (reset right).
func (a *AnnuaireAD) ReinitialiserMotDePasse(ctx context.Context, sam, motDePasse string) error {
	compte, err := a.chercherUtilisateur(ctx, sam)
	if err != nil {
		return err
	}
	if compte == nil {
		return ErrIntrouvable("User", sam)
	}
	if err := a.Pool.UserResetPassword(ctx, compte.DN, motDePasse); err != nil {
		return traduireErreur(err)
	}
	a.forget(compte.SAMAccountName)
	return nil
}

// chercherUtilisateur finds an account by SAM (nil if missing).
func (a *AnnuaireAD) chercherUtilisateur(ctx context.Context, sam string) (*ad.User, error) {
	if a == nil || a.Pool == nil {
		return nil, errAnnuaireIndisponible()
	}
	if strings.TrimSpace(sam) == "" {
		return nil, ErrValidation("sam required", nil)
	}
	comptes, err := a.Pool.UserSearch(ctx, a.BaseDN(),
		fmt.Sprintf("(&(objectClass=user)(sAMAccountName=%s))", ldap.EscapeFilter(sam)), nil, 0)
	if err != nil {
		return nil, traduireErreur(err)
	}
	if len(comptes) == 0 {
		return nil, nil
	}
	return comptes[0], nil
}

// ─── Groups ────────────────────────────────────────────────────────────────

// ChercherGroupes lists the groups whose CN or SAM contains the search text.
func (a *AnnuaireAD) ChercherGroupes(ctx context.Context, requete string,
	limite int) ([]Groupe, error) {
	if a == nil || a.Pool == nil {
		return nil, errAnnuaireIndisponible()
	}
	groupes, err := a.Pool.GroupSearch(ctx, a.BaseDN(), filtreGroupes(requete), nil, 0)
	if err != nil {
		return nil, traduireErreur(err)
	}
	if limite > 0 && len(groupes) > limite {
		groupes = groupes[:limite]
	}
	resultat := make([]Groupe, 0, len(groupes))
	for _, groupe := range groupes {
		resultat = append(resultat, versGroupe(groupe, false))
	}
	return resultat, nil
}

// ObtenirGroupe finds a group by its CN (members included).
func (a *AnnuaireAD) ObtenirGroupe(ctx context.Context, cn string) (*Groupe, error) {
	groupe, err := a.chercherGroupe(ctx, cn)
	if err != nil || groupe == nil {
		return nil, err
	}
	resultat := versGroupe(groupe, true)
	return &resultat, nil
}

// CreerGroupe creates a group in the requested OU.
func (a *AnnuaireAD) CreerGroupe(ctx context.Context, params CreationGroupe) (*Groupe, error) {
	if a == nil || a.Pool == nil {
		return nil, errAnnuaireIndisponible()
	}
	existant, err := a.chercherGroupe(ctx, params.CN)
	if err != nil {
		return nil, err
	}
	if existant != nil {
		return nil, nouvelleErreurAPI(409, "conflict",
			fmt.Sprintf("The group '%s' already exists", params.CN), nil)
	}
	sam := params.SAM
	if sam == "" {
		sam = params.CN
	}
	cree, err := a.Pool.GroupCreate(ctx, ad.GroupCreateParams{
		CN:             params.CN,
		SAMAccountName: sam,
		Description:    params.Description,
		OU:             params.OU,
		GroupType:      params.Type,
		Scope:          params.Portee,
	})
	if err != nil {
		return nil, traduireErreur(err)
	}
	resultat := versGroupe(cree, true)
	return &resultat, nil
}

// chercherGroupe finds a group by CN (nil if missing).
func (a *AnnuaireAD) chercherGroupe(ctx context.Context, cn string) (*ad.Group, error) {
	if a == nil || a.Pool == nil {
		return nil, errAnnuaireIndisponible()
	}
	if strings.TrimSpace(cn) == "" {
		return nil, ErrValidation("cn required", nil)
	}
	groupes, err := a.Pool.GroupSearch(ctx, a.BaseDN(),
		fmt.Sprintf("(&(objectClass=group)(cn=%s))", ldap.EscapeFilter(cn)), nil, 0)
	if err != nil {
		return nil, traduireErreur(err)
	}
	if len(groupes) == 0 {
		return nil, nil
	}
	return groupes[0], nil
}

// ─── Organizational units ──────────────────────────────────────────────────

// ChercherOUs lists the OUs under the domain root (one level).
func (a *AnnuaireAD) ChercherOUs(ctx context.Context, requete string, limite int) ([]Unite, error) {
	if a == nil || a.Pool == nil {
		return nil, errAnnuaireIndisponible()
	}
	unites, err := a.Pool.OUSearch(ctx, a.BaseDN(), filtreOUs(requete))
	if err != nil {
		return nil, traduireErreur(err)
	}
	if limite > 0 && len(unites) > limite {
		unites = unites[:limite]
	}
	resultat := make([]Unite, 0, len(unites))
	for _, unite := range unites {
		resultat = append(resultat, versUnite(unite))
	}
	return resultat, nil
}

// ObtenirOU finds an OU by its DN.
func (a *AnnuaireAD) ObtenirOU(ctx context.Context, dn string) (*Unite, error) {
	if a == nil || a.Pool == nil {
		return nil, errAnnuaireIndisponible()
	}
	if strings.TrimSpace(dn) == "" {
		return nil, ErrValidation("dn required", nil)
	}
	unite, err := a.Pool.OUGet(ctx, dn)
	if err != nil {
		return nil, traduireErreur(err)
	}
	if unite == nil {
		return nil, nil
	}
	resultat := versUnite(unite)
	return &resultat, nil
}

// CreerOU creates an organizational unit under a parent OU.
func (a *AnnuaireAD) CreerOU(ctx context.Context, nom, description, parentDN string) (*Unite, error) {
	if a == nil || a.Pool == nil {
		return nil, errAnnuaireIndisponible()
	}
	if parentDN == "" {
		parentDN = a.BaseDN()
	}
	creee, err := a.Pool.OUCreate(ctx, ad.OUCreateParams{
		Name:        nom,
		Description: description,
		ParentDN:    parentDN,
	})
	if err != nil {
		return nil, traduireErreur(err)
	}
	resultat := versUnite(creee)
	return &resultat, nil
}

// ─── Conversions ───────────────────────────────────────────────────────────

// versUtilisateur converts an AD account to its API view.
func versUtilisateur(compte *ad.User) Utilisateur {
	if compte == nil {
		return Utilisateur{}
	}
	return Utilisateur{
		SAM:   compte.SAMAccountName,
		CN:    compte.CN,
		Mail:  compte.Email,
		DN:    compte.DN,
		UPN:   compte.UserPrincipalName,
		OU:    compte.OU,
		Actif: compte.Enabled,
	}
}

// versGroupe converts an AD group to its API view.
func versGroupe(groupe *ad.Group, avecMembres bool) Groupe {
	if groupe == nil {
		return Groupe{}
	}
	resultat := Groupe{
		CN:          groupe.CN,
		SAM:         groupe.SAMAccountName,
		DN:          groupe.DN,
		Description: groupe.Description,
		OU:          groupe.OU,
	}
	if avecMembres {
		resultat.Membres = append([]string{}, groupe.Members...)
	}
	return resultat
}

// versUnite converts an AD OU to its API view.
func versUnite(unite *ad.OU) Unite {
	if unite == nil {
		return Unite{}
	}
	return Unite{DN: unite.DN, Nom: unite.Name, Description: unite.Description}
}

// ─── Filters ───────────────────────────────────────────────────────────────

// filtreUtilisateurs builds the LDAP filter of a text search.
func filtreUtilisateurs(requete string) string {
	base := "(&(objectClass=user)(objectCategory=person)"
	if strings.TrimSpace(requete) == "" {
		return base + ")"
	}
	motif := "*" + ldap.EscapeFilter(requete) + "*"
	return fmt.Sprintf("%s(|(sAMAccountName=%s)(cn=%s)(displayName=%s)(mail=%s)(givenName=%s)(sn=%s)))",
		base, motif, motif, motif, motif, motif, motif)
}

// filtreGroupes builds the LDAP filter of the groups.
func filtreGroupes(requete string) string {
	if strings.TrimSpace(requete) == "" {
		return "(objectClass=group)"
	}
	motif := "*" + ldap.EscapeFilter(requete) + "*"
	return fmt.Sprintf("(&(objectClass=group)(|(cn=%s)(sAMAccountName=%s)(description=%s)))",
		motif, motif, motif)
}

// filtreOUs builds the LDAP filter of the organizational units.
func filtreOUs(requete string) string {
	if strings.TrimSpace(requete) == "" {
		return "(objectClass=organizationalUnit)"
	}
	motif := "*" + ldap.EscapeFilter(requete) + "*"
	return fmt.Sprintf("(&(objectClass=organizationalUnit)(|(ou=%s)(description=%s)))", motif, motif)
}

// domaineDNS converts a DN (`DC=edusync,DC=local`) to a DNS name
// (`edusync.local`).
func domaineDNS(baseDN string) string {
	var morceaux []string
	for _, element := range strings.Split(baseDN, ",") {
		element = strings.TrimSpace(element)
		if len(element) > 3 && strings.EqualFold(element[:3], "DC=") {
			morceaux = append(morceaux, element[3:])
		}
	}
	return strings.Join(morceaux, ".")
}

// ─── Errors ────────────────────────────────────────────────────────────────

// errAnnuaireIndisponible reports that the directory is not connected.
func errAnnuaireIndisponible() error {
	return nouvelleErreurAPI(503, "annuaire_indisponible",
		"No directory connection is configured.", nil)
}

// traduireErreur converts an error of the `ad` package to an API error.
//
// A search error on a missing object becomes a 404: the directory's own
// message (`no such object`) must not leak as is through the API.
func traduireErreur(err error) error {
	if err == nil {
		return nil
	}
	var apiErr *ErreurAPI
	if errors.As(err, &apiErr) {
		return err
	}
	message := strings.ToLower(err.Error())
	switch {
	case strings.Contains(message, "no such object"),
		strings.Contains(message, "not found"):
		return ErrIntrouvable("Resource", err.Error())
	case strings.Contains(message, "unavailable"),
		strings.Contains(message, "connection"),
		strings.Contains(message, "timeout"):
		return nouvelleErreurAPI(503, "annuaire_indisponible", err.Error(), nil)
	default:
		return nouvelleErreurAPI(500, "annuaire_error", err.Error(), nil)
	}
}
