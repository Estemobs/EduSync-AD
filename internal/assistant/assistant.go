// Package assistant provides the assistance features of M29: detection of
// anomalies in the directory, end-of-year cleanup suggestions, "smart"
// generation of identifiers and security/log analysis.
//
// The analyses work on an `Inventaire`, a snapshot of the directory,
// and not directly on an LDAP connection: they can thus be tested without
// Active Directory, and the real collection is isolated in `adapter.go`.
package assistant

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/estemobs/EduSync-AD/internal/models"
)

// Severity levels of the anomalies, suggestions and recommendations.
const (
	// GraviteInfo marks an observation without urgency.
	GraviteInfo = "info"
	// GraviteAvertissement marks a point to fix.
	GraviteAvertissement = "avertissement"
	// GraviteCritique marks a problem to handle without delay.
	GraviteCritique = "critique"
)

// Types of anomalies (same keys as the Python version).
const (
	AnomalieIdentifiantsDoubles = "identifiants_en_double"
	AnomalieComptesOrphelins    = "comptes_orphelins"
	AnomalieOUsVides            = "ou_vides"
	AnomalieGroupesSansMembres  = "groupes_sans_membres"
)

// Compte is a user account as seen by the assistant.
type Compte struct {
	// DN is the full DN of the account.
	DN string
	// Identifiant is the sAMAccountName.
	Identifiant string
	// NomComplet is the displayName (fallback: CN).
	NomComplet string
	// Mail is the e-mail address (may be empty).
	Mail string
	// Actif tells whether the account is enabled (userAccountControl).
	Actif bool
	// OU is the DN of the parent OU (derived from the DN if missing).
	OU string
	// Groupes is the list of the DNs of the groups the account belongs to.
	Groupes []string
	// CreeLe is the creation date (zero if unknown).
	CreeLe time.Time
}

// CreeLeISO returns the creation date in ISO 8601, empty if unknown.
func (c Compte) CreeLeISO() string {
	if c.CreeLe.IsZero() {
		return ""
	}
	return c.CreeLe.Format(time.RFC3339)
}

// Groupe is a security or distribution group as seen by the assistant.
type Groupe struct {
	// DN is the full DN of the group.
	DN string
	// Nom is the common name (CN) of the group.
	Nom string
	// Identifiant is the sAMAccountName.
	Identifiant string
	// Description is the description of the group (may be empty).
	Description string
	// Membres is the list of the DNs of the direct members.
	Membres []string
	// OU is the DN of the parent OU.
	OU string
}

// Unite is an organizational unit (OU) as seen by the assistant.
type Unite struct {
	// DN is the full DN of the OU.
	DN string
	// Nom is the name of the OU (`ou` attribute, fallback on the RDN).
	Nom string
	// ParentDN is the DN of the parent OU.
	ParentDN string
}

// Inventaire is the snapshot of the directory the analyses
// work on.
type Inventaire struct {
	// BaseDN is the root of the queried domain.
	BaseDN string
	// Comptes lists the user accounts.
	Comptes []Compte
	// Groupes lists the groups.
	Groupes []Groupe
	// Unites lists the organizational units.
	Unites []Unite
	// Occupees lists the DNs (lowercase) that hold any object,
	// including those the inventory does not detail (computers, printers…).
	Occupees map[string]bool
}

// dansUneOU tells whether the object sits in an OU. System accounts and
// groups (krbtgt, Administrators…) live in the CN=Users and CN=Builtin
// containers: moving or deleting them must never be suggested.
func dansUneOU(parent string) bool {
	return strings.HasPrefix(strings.ToUpper(parent), "OU=")
}

// Anomalie describes a problem detected in the directory.
type Anomalie struct {
	// Type is one of the `Anomalie…` constants.
	Type string `json:"type"`
	// Gravite is one of the `Gravite…` constants.
	Gravite string `json:"gravite"`
	// Message is a readable text describing the problem.
	Message string `json:"message"`
	// Objets lists the DNs concerned.
	Objets []string `json:"objets"`
}

// OptionsAnomalies selects the checks to run.
type OptionsAnomalies struct {
	// Doublons checks the identifiers assigned several times.
	Doublons bool
	// ComptesOrphelins checks the accounts whose parent OU is gone.
	ComptesOrphelins bool
	// OUsVides checks the OUs without a user, a group or a sub-OU.
	OUsVides bool
	// GroupesSansMembres checks the groups without members.
	GroupesSansMembres bool
}

// OptionsAnomaliesToutes enables the four checks.
func OptionsAnomaliesToutes() OptionsAnomalies {
	return OptionsAnomalies{
		Doublons:           true,
		ComptesOrphelins:   true,
		OUsVides:           true,
		GroupesSansMembres: true,
	}
}

// DetecterAnomalies analyzes the inventory and returns the anomalies found.
// The result is sorted (type, severity, first object) to stay stable from one
// call to the next: the tests and the JSON output rely on it.
func DetecterAnomalies(inventaire Inventaire, options OptionsAnomalies) []Anomalie {
	var anomalies []Anomalie

	if options.Doublons {
		anomalies = append(anomalies, detecterIdentifiantsDoubles(inventaire)...)
	}
	if options.ComptesOrphelins {
		anomalies = append(anomalies, detecterComptesOrphelins(inventaire)...)
	}
	if options.OUsVides {
		anomalies = append(anomalies, detecterOUsVides(inventaire)...)
	}
	if options.GroupesSansMembres {
		anomalies = append(anomalies, detecterGroupesSansMembres(inventaire)...)
	}

	trierAnomalies(anomalies)
	return anomalies
}

// detecterIdentifiantsDoubles looks for the sAMAccountNames assigned several
// times (case-insensitive comparison, like Active Directory, which refuses an
// exact duplicate but not a mere case difference depending on the version).
func detecterIdentifiantsDoubles(inventaire Inventaire) []Anomalie {
	parIdentifiant := map[string][]string{}
	for _, compte := range inventaire.Comptes {
		identifiant := strings.TrimSpace(compte.Identifiant)
		if identifiant == "" {
			continue
		}
		cle := strings.ToLower(identifiant)
		parIdentifiant[cle] = append(parIdentifiant[cle], compte.DN)
	}

	anomalies := []Anomalie{}
	for identifiant, dns := range parIdentifiant {
		if len(dns) < 2 {
			continue
		}
		sort.Strings(dns)
		anomalies = append(anomalies, Anomalie{
			Type:    AnomalieIdentifiantsDoubles,
			Gravite: GraviteCritique,
			Message: fmt.Sprintf("The identifier \"%s\" is used by %d accounts.", identifiant, len(dns)),
			Objets:  dns,
		})
	}
	return anomalies
}

// detecterComptesOrphelins looks for the accounts whose parent OU is gone.
//
// Only the parents that look like an OU (`OU=…`) are examined: an
// account placed in a default container (`CN=Users`, `CN=Computers`) is
// perfectly valid. The check is skipped if the inventory holds no
// OU, so as not to flag the whole directory when a partial collection
// has failed.
func detecterComptesOrphelins(inventaire Inventaire) []Anomalie {
	if len(inventaire.Unites) == 0 {
		return nil
	}
	connues := map[string]bool{}
	for _, unite := range inventaire.Unites {
		connues[strings.ToLower(unite.DN)] = true
	}
	if inventaire.BaseDN != "" {
		connues[strings.ToLower(inventaire.BaseDN)] = true
	}

	dns := []string{}
	for _, compte := range inventaire.Comptes {
		parent := parentDN(compte.DN)
		if parent == "" || !strings.HasPrefix(strings.ToUpper(parent), "OU=") {
			continue
		}
		if !connues[strings.ToLower(parent)] {
			dns = append(dns, compte.DN)
		}
	}
	if len(dns) == 0 {
		return nil
	}
	sort.Strings(dns)
	return []Anomalie{{
		Type:    AnomalieComptesOrphelins,
		Gravite: GraviteAvertissement,
		Message: fmt.Sprintf("%d account(s) whose parent OU no longer exists.", len(dns)),
		Objets:  dns,
	}}
}

// detecterOUsVides looks for the OUs that hold no account, no group and no
// sub-OU.
func detecterOUsVides(inventaire Inventaire) []Anomalie {
	occupees := map[string]bool{}
	for _, compte := range inventaire.Comptes {
		occupees[strings.ToLower(ouDuCompte(compte))] = true
	}
	for _, groupe := range inventaire.Groupes {
		occupees[strings.ToLower(ouDuGroupe(groupe))] = true
	}
	parentes := map[string]bool{}
	for _, unite := range inventaire.Unites {
		if unite.ParentDN != "" {
			parentes[strings.ToLower(unite.ParentDN)] = true
		}
	}

	dns := []string{}
	for _, unite := range inventaire.Unites {
		cle := strings.ToLower(unite.DN)
		if occupees[cle] || parentes[cle] || inventaire.Occupees[cle] {
			continue
		}
		dns = append(dns, unite.DN)
	}
	if len(dns) == 0 {
		return nil
	}
	sort.Strings(dns)
	return []Anomalie{{
		Type:    AnomalieOUsVides,
		Gravite: GraviteInfo,
		Message: fmt.Sprintf("%d organizational unit(s) without any object.", len(dns)),
		Objets:  dns,
	}}
}

// detecterGroupesSansMembres looks for the groups without a direct member.
func detecterGroupesSansMembres(inventaire Inventaire) []Anomalie {
	dns := []string{}
	for _, groupe := range inventaire.Groupes {
		if len(groupe.Membres) == 0 && dansUneOU(ouDuGroupe(groupe)) {
			dns = append(dns, groupe.DN)
		}
	}
	if len(dns) == 0 {
		return nil
	}
	sort.Strings(dns)
	return []Anomalie{{
		Type:    AnomalieGroupesSansMembres,
		Gravite: GraviteAvertissement,
		Message: fmt.Sprintf("%d group(s) without members.", len(dns)),
		Objets:  dns,
	}}
}

// Suggestion describes an end-of-year cleanup action.
type Suggestion struct {
	// Type is the family of the suggestion.
	Type string `json:"type"`
	// Action is the suggested action (`archiver`, `supprimer`, `deplacer`, `verifier`).
	Action string `json:"action"`
	// Gravite is one of the `Gravite…` constants.
	Gravite string `json:"gravite"`
	// Message is a readable text.
	Message string `json:"message"`
	// Objets lists the DNs concerned.
	Objets []string `json:"objets"`
}

// Types de suggestions de nettoyage.
const (
	SuggestionComptesDesactives = "comptes_desactives"
	SuggestionGroupesVides      = "groupes_vides"
	SuggestionOUsVides          = "ou_vides"
	SuggestionComptesOrphelins  = "comptes_orphelins"
)

// OptionsNettoyage selects the families of suggestions to produce.
type OptionsNettoyage struct {
	// ComptesDesactives suggests archiving the disabled accounts.
	ComptesDesactives bool
	// GroupesVides suggests deleting the groups without members.
	GroupesVides bool
	// OUsVides suggests deleting the empty OUs.
	OUsVides bool
	// ComptesOrphelins suggests moving the orphan accounts back in place.
	ComptesOrphelins bool
}

// OptionsNettoyageToutes enables the four families of suggestions.
func OptionsNettoyageToutes() OptionsNettoyage {
	return OptionsNettoyage{
		ComptesDesactives: true,
		GroupesVides:      true,
		OUsVides:          true,
		ComptesOrphelins:  true,
	}
}

// SuggererNettoyage produces the end-of-year cleanup suggestions.
//
// A suggestion is never an automatic deletion: it is offered to the
// operator, who approves it in the interface (same principle as the
// simulation before execution in the rest of the application).
func SuggererNettoyage(inventaire Inventaire, options OptionsNettoyage) []Suggestion {
	suggestions := []Suggestion{}

	if options.ComptesDesactives {
		dns := []string{}
		for _, compte := range inventaire.Comptes {
			if !compte.Actif && dansUneOU(ouDuCompte(compte)) {
				dns = append(dns, compte.DN)
			}
		}
		if len(dns) > 0 {
			sort.Strings(dns)
			suggestions = append(suggestions, Suggestion{
				Type:    SuggestionComptesDesactives,
				Action:  "archiver",
				Gravite: GraviteInfo,
				Message: fmt.Sprintf("%d disabled account(s) to archive.", len(dns)),
				Objets:  dns,
			})
		}
	}

	if options.GroupesVides {
		dns := []string{}
		for _, groupe := range inventaire.Groupes {
			if len(groupe.Membres) == 0 && dansUneOU(ouDuGroupe(groupe)) {
				dns = append(dns, groupe.DN)
			}
		}
		if len(dns) > 0 {
			sort.Strings(dns)
			suggestions = append(suggestions, Suggestion{
				Type:    SuggestionGroupesVides,
				Action:  "supprimer",
				Gravite: GraviteAvertissement,
				Message: fmt.Sprintf("%d group(s) without members to delete.", len(dns)),
				Objets:  dns,
			})
		}
	}

	if options.OUsVides {
		for _, anomalie := range detecterOUsVides(inventaire) {
			suggestions = append(suggestions, Suggestion{
				Type:    SuggestionOUsVides,
				Action:  "supprimer",
				Gravite: GraviteInfo,
				Message: anomalie.Message,
				Objets:  anomalie.Objets,
			})
		}
	}

	if options.ComptesOrphelins {
		for _, anomalie := range detecterComptesOrphelins(inventaire) {
			suggestions = append(suggestions, Suggestion{
				Type:    SuggestionComptesOrphelins,
				Action:  "deplacer",
				Gravite: GraviteAvertissement,
				Message: anomalie.Message,
				Objets:  anomalie.Objets,
			})
		}
	}

	return suggestions
}

// GenererIdentifiantIntelligent generates a unique identifier following the
// school's naming rules. If `format` is empty, the format configured for a
// student is used; otherwise it replaces that format (preset or free pattern).
//
// The second return value tells that a duplicate was resolved (the base
// identifier was already taken).
func GenererIdentifiantIntelligent(cfg config.AppConfig, prenom, nom, format string,
	existants map[string]bool) (string, bool, error) {
	moteur := cfg.MoteurIdentifiants(models.AccountEleve)
	if strings.TrimSpace(format) != "" {
		moteur.Format = strings.TrimSpace(format)
	}
	return moteur.GenererUnique(prenom, nom, existants)
}

// parentDN returns the parent DN (the DN without its first RDN), and
// respects the escaped commas (`\,`) of an RDN.
func parentDN(dn string) string {
	for i := 0; i < len(dn); i++ {
		if dn[i] != ',' {
			continue
		}
		if i > 0 && dn[i-1] == '\\' {
			continue
		}
		return strings.TrimSpace(dn[i+1:])
	}
	return ""
}

// ouDuCompte returns the OU of an account: the explicit field if it is set,
// otherwise the parent derived from the DN.
func ouDuCompte(compte Compte) string {
	if compte.OU != "" {
		return compte.OU
	}
	return parentDN(compte.DN)
}

// ouDuGroupe returns the OU of a group.
func ouDuGroupe(groupe Groupe) string {
	if groupe.OU != "" {
		return groupe.OU
	}
	return parentDN(groupe.DN)
}

// trierAnomalies sorts the anomalies for a stable output.
func trierAnomalies(anomalies []Anomalie) {
	sort.SliceStable(anomalies, func(i, j int) bool {
		if anomalies[i].Type != anomalies[j].Type {
			return anomalies[i].Type < anomalies[j].Type
		}
		if rangGravite(anomalies[i].Gravite) != rangGravite(anomalies[j].Gravite) {
			return rangGravite(anomalies[i].Gravite) > rangGravite(anomalies[j].Gravite)
		}
		premierI, premierJ := "", ""
		if len(anomalies[i].Objets) > 0 {
			premierI = anomalies[i].Objets[0]
		}
		if len(anomalies[j].Objets) > 0 {
			premierJ = anomalies[j].Objets[0]
		}
		return premierI < premierJ
	})
}

// rangGravite returns a numeric rank (higher = more severe).
func rangGravite(gravite string) int {
	switch gravite {
	case GraviteCritique:
		return 3
	case GraviteAvertissement:
		return 2
	case GraviteInfo:
		return 1
	}
	return 0
}
