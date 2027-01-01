// Package rbac implements the delegation of administration (M26).
//
// Five roles for the operators of the application:
//
//	super_admin     Everything, including managing the delegates and the settings.
//	admin_site      Every AD action of a site, without managing the delegation.
//	admin_classe    Create/migrate/reset/disable… in their OUs.
//	helpdesk        View, reset a password, enable or
//	                disable an account… in their OUs.
//	lecture_seule   View and export, without any write.
//
// Three building blocks:
//
//   - Permissions: vocabulary checked by the safeguard of the AD connection.
//   - Scopes (delegation by OU/group): a Grant ties an operator to a
//     role, to a possible site (M25) and to target DNs. The admin_classe
//     and helpdesk roles are *scoped*: without a scope they cannot write
//     anything, and every target must be included in their scopes.
//   - Resolution: ChargerPolitique reads delegations.json. No active delegate
//     means that everyone is super_admin (historical behaviour:
//     the tool runs on the administrator's computer). Delegates present but
//     unknown operator means a fallback to lecture_seule.
//
// The delegations.json file is in clear text (it holds no secret, unlike
// domaines.json) but it describes who may do what: it protects against
// the mistakes of an operator on a shared computer, not against a
// determined local user who owns the machine and the secret.key key.
package rbac

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/estemobs/EduSync-AD/internal/config"
)

// VersionFormat is the version of the delegations.json file.
const VersionFormat = 1

// NomFichier is the name of the delegates file, shared with Python.
const NomFichier = "delegations.json"

// Role identifies the role of an operator.
type Role string

// The five documented roles.
const (
	SuperAdmin   Role = "super_admin"
	AdminSite    Role = "admin_site"
	AdminClasse  Role = "admin_classe"
	Helpdesk     Role = "helpdesk"
	LectureSeule Role = "lecture_seule"
)

// RoleLabels ties each role to its French label.
var RoleLabels = map[Role]string{
	SuperAdmin:   "Super-admin",
	AdminSite:    "Admin site",
	AdminClasse:  "Admin classe",
	Helpdesk:     "Helpdesk",
	LectureSeule: "Lecture seule",
}

// RoleOrder lists the roles from the widest to the most restricted.
var RoleOrder = []Role{SuperAdmin, AdminSite, AdminClasse, Helpdesk, LectureSeule}

// Permissions is the permission vocabulary (taken from the plugin
// metadata): the keys are those checked by the AD connection.
var Permissions = map[string]string{
	"read_ad":         "Consulter l'annuaire (AD)",
	"read_user":       "Consulter les comptes",
	"read_audit":      "Consulter le journal d'actions",
	"export_data":     "Exporter des données",
	"create_user":     "Créer des comptes",
	"modify_user":     "Modifier des comptes",
	"move_user":       "Déplacer des comptes (migration)",
	"disable_account": "Activer / désactiver un compte",
	"delete_user":     "Supprimer définitivement un compte",
	"reset_password":  "Réinitialiser un mot de passe",
	"create_ou":       "Créer ou renommer une OU",
	"delete_ou":       "Supprimer une OU",
	"create_group":    "Créer un groupe",
	"modify_group":    "Modifier un groupe",
	"delete_group":    "Supprimer un groupe",
	"manage_groups":   "Gérer l'appartenance aux groupes",
	"modify_ad":       "Modifier l'annuaire (explorateur, scripts)",
	"admin":           "Administrer la délégation et les paramètres",
}

// ReadPermissions lists the read permissions: they ignore the scopes
// (every role can read), only the writes are limited to the delegated
// OUs/groups.
var ReadPermissions = []string{"read_ad", "read_user", "read_audit", "export_data"}

// ScopedRoles lists the roles whose writes are restricted to the scopes.
var ScopedRoles = []Role{AdminClasse, Helpdesk}

// RolePermissions is the role → permissions matrix.
var RolePermissions = construireMatrice()

// construireMatrice computes the role → permissions matrix.
func construireMatrice() map[Role]map[string]bool {
	every := map[string]bool{}
	for cle := range Permissions {
		every[cle] = true
	}
	matrice := map[Role]map[string]bool{}

	matrice[SuperAdmin] = copie(every)
	matrice[AdminSite] = sans(every, "admin")
	matrice[AdminClasse] = ens(
		"read_ad", "read_user", "read_audit", "export_data", "modify_ad",
		"create_user", "modify_user", "move_user", "disable_account",
		"reset_password", "create_ou", "create_group", "modify_group",
		"manage_groups",
	)
	matrice[Helpdesk] = ens(
		"read_ad", "read_user", "read_audit", "export_data",
		"reset_password", "disable_account", "modify_user",
	)
	matrice[LectureSeule] = ens(ReadPermissions...)
	return matrice
}

// ens builds a set from keys.
func ens(cles ...string) map[string]bool {
	m := make(map[string]bool, len(cles))
	for _, cle := range cles {
		m[cle] = true
	}
	return m
}

// copie returns a copy of a set.
func copie(source map[string]bool) map[string]bool {
	m := make(map[string]bool, len(source))
	for cle := range source {
		m[cle] = true
	}
	return m
}

// sans returns a copy without the given keys.
func sans(source map[string]bool, cles ...string) map[string]bool {
	m := copie(source)
	for _, cle := range cles {
		delete(m, cle)
	}
	return m
}

// RoleLabel returns the French label of a role.
func RoleLabel(role Role) string {
	if libelle, ok := RoleLabels[role]; ok {
		return libelle
	}
	return string(role)
}

// estScope tells whether a role is subject to the scopes.
func estScope(role Role) bool {
	for _, r := range ScopedRoles {
		if r == role {
			return true
		}
	}
	return false
}

// rangRetourne returns the index of the role in RoleOrder (-1 if unknown).
func rangRetourne(role Role) int {
	for i, r := range RoleOrder {
		if r == role {
			return i
		}
	}
	return -1
}

// ─── Scopes ──────────────────────────────────────────────────────────────

var (
	espacesEgal    = regexp.MustCompile(`\s*=\s*`)
	espacesVirgule = regexp.MustCompile(`\s*,\s*`)
)

// NormalizeDN returns the DN in lowercase, without spaces around the "="
// and the commas.
func NormalizeDN(dn string) string {
	nettoye := espacesEgal.ReplaceAllString(dn, "=")
	nettoye = espacesVirgule.ReplaceAllString(nettoye, ",")
	return strings.ToLower(strings.TrimSpace(nettoye))
}

// DNInScopes tells whether dn is one of the scopes or lives inside one
// (subtree). A scope OU=3emeA,OU=eleves,DC=lycee,DC=local thus covers
// every account, sub-OU and group attached to it.
func DNInScopes(dn string, scopes []string) bool {
	cible := NormalizeDN(dn)
	if cible == "" {
		return false
	}
	for _, scope := range scopes {
		racine := NormalizeDN(scope)
		if racine == "" {
			continue
		}
		if cible == racine || strings.HasSuffix(cible, ","+racine) {
			return true
		}
	}
	return false
}

// UniqueGrantID returns a delegate identifier that does not clash
// with the existing identifiers.
func UniqueGrantID(existants []Grant) string {
	pris := map[string]bool{}
	for _, grant := range existants {
		pris[grant.ID] = true
	}
	for {
		buf := make([]byte, 4)
		if _, err := rand.Read(buf); err != nil {
			continue
		}
		candidat := hex.EncodeToString(buf)
		if !pris[candidat] {
			return candidat
		}
	}
}

// ─── Delegates ───────────────────────────────────────────────────────────

// Grant describes an operator, their role, the site concerned and their scopes.
type Grant struct {
	ID        string   `json:"id"`
	Operateur string   `json:"operateur"`
	Role      Role     `json:"role"`
	Site      string   `json:"site"`
	OUs       []string `json:"ous"`
	Groupes   []string `json:"groupes"`
	Actif     bool     `json:"actif"`
}

// RoleLabel returns the label of the delegate's role.
func (g Grant) RoleLabel() string { return RoleLabel(g.Role) }

// IsScoped tells whether the delegate's role is subject to the scopes.
func (g Grant) IsScoped() bool { return estScope(g.Role) }

// ScopeCount returns the number of scopes (OUs + groups) of the delegate.
func (g Grant) ScopeCount() int { return len(g.OUs) + len(g.Groupes) }

// Validate returns the error messages (empty = valid delegate).
func (g Grant) Validate() []string {
	var erreurs []string
	if strings.TrimSpace(g.Operateur) == "" {
		erreurs = append(erreurs, "Le compte de l'opérateur est obligatoire.")
	}
	if _, ok := RolePermissions[g.Role]; !ok {
		erreurs = append(erreurs, fmt.Sprintf("Rôle inconnu : %s", g.Role))
	}
	if g.IsScoped() && len(g.OUs) == 0 && len(g.Groupes) == 0 {
		erreurs = append(erreurs, fmt.Sprintf(
			"Le rôle « %s » exige au moins une portée (OU ou groupe délégué).", g.RoleLabel()))
	}
	for _, dn := range append(append([]string{}, g.OUs...), g.Groupes...) {
		if !strings.Contains(dn, "=") {
			erreurs = append(erreurs, fmt.Sprintf("Portée invalide (DN attendu) : %s", dn))
		}
	}
	return erreurs
}

// grantDepuisDict decodes a delegate from a raw map (tolerant).
func grantDepuisDict(brut map[string]any) Grant {
	grant := Grant{
		ID:        chaine(brut["id"]),
		Operateur: chaine(brut["operateur"]),
		Role:      Role(chaine(brut["role"])),
		Site:      chaine(brut["site"]),
		OUs:       chaines(brut["ous"]),
		Groupes:   chaines(brut["groupes"]),
		Actif:     booleenDefaut(brut["actif"], true),
	}
	if grant.ID == "" {
		grant.ID = UniqueGrantID(nil)
	}
	if _, ok := RolePermissions[grant.Role]; !ok {
		grant.Role = LectureSeule
	}
	return grant
}

// chaine returns a value as a string (empty if missing).
func chaine(valeur any) string {
	if valeur == nil {
		return ""
	}
	if s, ok := valeur.(string); ok {
		return s
	}
	return fmt.Sprint(valeur)
}

// chaines returns a JSON value as a list of strings.
func chaines(valeur any) []string {
	liste, ok := valeur.([]any)
	if !ok {
		return []string{}
	}
	out := make([]string, 0, len(liste))
	for _, item := range liste {
		out = append(out, chaine(item))
	}
	return out
}

// booleenDefaut returns a boolean, with a default value if the key is
// missing; Python uses actif=True by default.
func booleenDefaut(valeur any, defaut bool) bool {
	if valeur == nil {
		return defaut
	}
	b, ok := valeur.(bool)
	if !ok {
		return defaut
	}
	return b
}

// DelegationsPath returns the default path of the delegates file.
func DelegationsPath() (string, error) {
	dir, err := config.ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, NomFichier), nil
}

// ChargerGrants loads the delegates from a file. An empty path uses the
// default path. An unreadable file is ignored (which means no delegate).
func ChargerGrants(chemin string) ([]Grant, error) {
	if chemin == "" {
		defaut, err := DelegationsPath()
		if err != nil {
			return nil, err
		}
		chemin = defaut
	}
	if _, err := os.Stat(chemin); err != nil {
		return []Grant{}, nil
	}
	donnees, err := os.ReadFile(chemin)
	if err != nil {
		return []Grant{}, nil
	}
	var payload struct {
		Grants []map[string]any `json:"grants"`
	}
	if err := json.Unmarshal(donnees, &payload); err != nil {
		return []Grant{}, nil
	}
	grants := make([]Grant, 0, len(payload.Grants))
	for _, brut := range payload.Grants {
		if brut == nil {
			continue
		}
		grants = append(grants, grantDepuisDict(brut))
	}
	return grants, nil
}

// SauvegarderGrants writes delegations.json in clear text (no secret).
func SauvegarderGrants(grants []Grant, chemin string) error {
	if chemin == "" {
		defaut, err := DelegationsPath()
		if err != nil {
			return err
		}
		chemin = defaut
	}
	nettoyes := make([]Grant, 0, len(grants))
	for _, grant := range grants {
		if grant.OUs == nil {
			grant.OUs = []string{}
		}
		if grant.Groupes == nil {
			grant.Groupes = []string{}
		}
		nettoyes = append(nettoyes, grant)
	}
	payload := map[string]any{"version": VersionFormat, "grants": nettoyes}
	donnees, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return fmt.Errorf("rbac: encodage des délégués: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(chemin), 0o700); err != nil {
		return fmt.Errorf("rbac: création du dossier: %w", err)
	}
	return os.WriteFile(chemin, donnees, 0o600)
}

// FindGrant returns the delegate whose identifier is grantID (nil if missing).
func FindGrant(grants []Grant, grantID string) *Grant {
	if grantID == "" {
		return nil
	}
	for i := range grants {
		if grants[i].ID == grantID {
			return &grants[i]
		}
	}
	return nil
}

// ─── Operator → role resolution ──────────────────────────────────────────

// normaliserOperateur accepts "admin", "LYCEE\admin" and
// "admin@lycee.local".
func normaliserOperateur(valeur string) string {
	nettoye := strings.ToLower(strings.TrimSpace(valeur))
	if i := strings.LastIndex(nettoye, "\\"); i >= 0 {
		nettoye = nettoye[i+1:]
	}
	if i := strings.Index(nettoye, "@"); i >= 0 {
		nettoye = nettoye[:i]
	}
	return nettoye
}

// MatchingGrants returns the active delegates of an operator for a site.
func MatchingGrants(grants []Grant, operateur, domain string) []Grant {
	voulu := normaliserOperateur(operateur)
	site := strings.ToLower(strings.TrimSpace(domain))
	var out []Grant
	for _, grant := range grants {
		if !grant.Actif {
			continue
		}
		if normaliserOperateur(grant.Operateur) != voulu {
			continue
		}
		if grant.Site != "" && strings.ToLower(strings.TrimSpace(grant.Site)) != site {
			continue
		}
		out = append(out, grant)
	}
	return out
}

// Policy is the decision for an operator connected to a given site.
type Policy struct {
	Operator string
	Domain   string
	Role     Role
	OUs      []string
	Groupes  []string
	Source   string
}

// PolicyForGrants builds the operator's policy from the delegates.
func PolicyForGrants(operator, domain string, grants []Grant) *Policy {
	actifs := make([]Grant, 0, len(grants))
	for _, grant := range grants {
		if grant.Actif {
			actifs = append(actifs, grant)
		}
	}
	if len(actifs) == 0 {
		return &Policy{Operator: operator, Domain: domain, Role: SuperAdmin,
			Source: "aucun délégué configuré (rôle complet)"}
	}

	correspondances := MatchingGrants(grants, operator, domain)
	if len(correspondances) == 0 {
		return &Policy{Operator: operator, Domain: domain, Role: LectureSeule,
			Source: "opérateur non référencé dans la délégation"}
	}

	// Combination: the widest role (lowest rank) is kept, with the union
	// of the scopes.
	meilleur := correspondances[0]
	for _, grant := range correspondances[1:] {
		if rangRetourne(grant.Role) < rangRetourne(meilleur.Role) {
			meilleur = grant
		}
	}
	var ous, groupes []string
	for _, grant := range correspondances {
		ous = ajouterUniques(ous, grant.OUs)
		groupes = ajouterUniques(groupes, grant.Groupes)
	}
	operateurs := make([]string, 0, len(correspondances))
	for _, grant := range correspondances {
		operateurs = append(operateurs, grant.Operateur)
	}
	sort.Strings(operateurs)
	return &Policy{
		Operator: operator,
		Domain:   domain,
		Role:     meilleur.Role,
		OUs:      ous,
		Groupes:  groupes,
		Source:   "délégation : " + strings.Join(operateurs, ", "),
	}
}

// ajouterUniques adds the values not already present.
func ajouterUniques(base []string, valeurs []string) []string {
	for _, valeur := range valeurs {
		dejaPresent := false
		for _, existant := range base {
			if existant == valeur {
				dejaPresent = true
				break
			}
		}
		if !dejaPresent {
			base = append(base, valeur)
		}
	}
	return base
}

// Label returns the label of the role.
func (p *Policy) Label() string { return RoleLabel(p.Role) }

// Permissions returns the permissions of the role.
func (p *Policy) Permissions() map[string]bool {
	return RolePermissions[p.Role]
}

// IsScoped tells whether the role is subject to the scopes.
func (p *Policy) IsScoped() bool { return estScope(p.Role) }

// Readonly tells whether the role is read-only.
func (p *Policy) Readonly() bool { return p.Role == LectureSeule }

// CanManageDelegation tells whether the role may manage the delegation.
func (p *Policy) CanManageDelegation() bool { return p.Has("admin") }

// Has tells whether the role has a permission.
func (p *Policy) Has(permission string) bool { return p.Permissions()[permission] }

// HasAny tells whether the role has at least one of the permissions.
func (p *Policy) HasAny(permissions ...string) bool {
	for _, permission := range permissions {
		if p.Has(permission) {
			return true
		}
	}
	return false
}

// May tells whether the action is allowed: permission and, for a scoped role,
// inclusion of the targets in the scopes.
func (p *Policy) May(permission string, dns ...string) bool {
	if !p.Has(permission) {
		return false
	}
	var cibles []string
	for _, dn := range dns {
		if dn != "" {
			cibles = append(cibles, dn)
		}
	}
	if len(cibles) == 0 || estPermissionLecture(permission) {
		return true
	}
	if !p.IsScoped() {
		return true
	}
	if len(p.OUs) == 0 && len(p.Groupes) == 0 {
		return false
	}
	for _, dn := range cibles {
		if !DNInScopes(dn, p.OUs) && !DNInScopes(dn, p.Groupes) {
			return false
		}
	}
	return true
}

// estPermissionLecture tells whether a permission is a read.
func estPermissionLecture(permission string) bool {
	for _, lecture := range ReadPermissions {
		if lecture == permission {
			return true
		}
	}
	return false
}

// ErrInsufficientRights reports a refusal of the RBAC safeguard.
var ErrInsufficientRights = errors.New("droits insuffisants")

// Check returns an error (ErrInsufficientRights) if the action is refused.
func (p *Policy) Check(permission string, dns ...string) error {
	libelle := Permissions[permission]
	if permission == "" || libelle == "" {
		return fmt.Errorf("%w : Action refusée « %s » : cette action n'a pas de permission RBAC déclarée (verrouillage de sécurité).",
			ErrInsufficientRights, permission)
	}
	if !p.Has(permission) {
		return fmt.Errorf("%w : Action refusée « %s » : le rôle « %s » de « %s » ne l'autorise pas.",
			ErrInsufficientRights, libelle, p.Label(), operateurOuInconnu(p.Operator))
	}
	if !p.May(permission, dns...) {
		return fmt.Errorf("%w : Action refusée « %s » : la cible est hors des OU/groupes délégués à « %s » (%s).",
			ErrInsufficientRights, libelle, p.Operator, porteesJointes(p))
	}
	return nil
}

// operateurOuInconnu returns the operator or "opérateur inconnu".
func operateurOuInconnu(operateur string) string {
	if operateur == "" {
		return "opérateur inconnu"
	}
	return operateur
}

// porteesJointes joins the scopes of the policy (or "aucune portée").
func porteesJointes(p *Policy) string {
	toutes := append(append([]string{}, p.OUs...), p.Groupes...)
	if len(toutes) == 0 {
		return "aucune portée"
	}
	return strings.Join(toutes, ", ")
}

// Describe returns the summary shown in the interface (role + scopes).
func (p *Policy) Describe() string {
	texte := p.Label() + " — " + p.Source
	if p.IsScoped() && (len(p.OUs) > 0 || len(p.Groupes) > 0) {
		texte += fmt.Sprintf(" · %d OU, %d groupe(s)", len(p.OUs), len(p.Groupes))
	}
	return texte
}

// BuildPolicy returns the policy of the current operator. An empty path
// uses the default delegations.json.
func BuildPolicy(operator, domain, chemin string) (*Policy, error) {
	grants, err := ChargerGrants(chemin)
	if err != nil {
		return nil, err
	}
	return PolicyForGrants(operator, domain, grants), nil
}
