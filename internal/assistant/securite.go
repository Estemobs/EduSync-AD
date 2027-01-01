package assistant

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/estemobs/EduSync-AD/internal/audit"
	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/estemobs/EduSync-AD/internal/models"
	"github.com/estemobs/EduSync-AD/internal/rbac"
)

// Recommandation is a security advice produced by the analysis.
type Recommandation struct {
	// Type is the family of the advice (`mdp`, `rbac`, `annuaire`, `journal`).
	Type string `json:"type"`
	// Niveau is one of the `Gravite…` constants.
	Niveau string `json:"niveau"`
	// Message is the readable advice.
	Message string `json:"message"`
}

// RapportSecurite is the result of the security analysis.
type RapportSecurite struct {
	// Recommandations lists the advice, from the most to the least severe.
	Recommandations []Recommandation `json:"recommandations"`
	// Score is a mark from 0 to 100 (100 = nothing to watch).
	Score int `json:"score"`
}

// ContexteSecurite gathers the context of the security analysis.
type ContexteSecurite struct {
	// Role is the RBAC role of the connected operator ("" if unknown).
	Role string
	// PorteesVides tells that a delegation exists without any scope.
	PorteesVides bool
	// ComptesTotal is the number of accounts in the directory.
	ComptesTotal int
	// ComptesDesactives is the number of disabled accounts.
	ComptesDesactives int
}

// penalites applied to the score depending on the level of a recommendation.
const (
	penaliteCritique      = 15
	penaliteAvertissement = 8
	penaliteInfo          = 3
)

// AnalyserSecurite examines the password policy, the RBAC role and
// the state of the directory, then returns recommendations and a score.
func AnalyserSecurite(cfg config.AppConfig, contexte ContexteSecurite) RapportSecurite {
	recommandations := []Recommandation{}

	recommandations = append(recommandations,
		verifierPolitique("élèves", cfg.PolitiqueMDPEleve)...)
	recommandations = append(recommandations,
		verifierPolitique("personnels", cfg.PolitiqueMDPPersonnel)...)

	if contexte.Role == string(rbac.SuperAdmin) {
		recommandations = append(recommandations, Recommandation{
			Type:    "rbac",
			Niveau:  GraviteInfo,
			Message: "Opérateur en super-administrateur : revoir les portées de délégation.",
		})
	}
	if contexte.PorteesVides {
		recommandations = append(recommandations, Recommandation{
			Type:    "rbac",
			Niveau:  GraviteAvertissement,
			Message: "Une délégation ne définit aucune portée : elle est sans effet ou trop large.",
		})
	}

	if contexte.ComptesTotal > 0 {
		ratio := float64(contexte.ComptesDesactives) / float64(contexte.ComptesTotal)
		if ratio >= 0.2 {
			recommandations = append(recommandations, Recommandation{
				Type:   "annuaire",
				Niveau: GraviteInfo,
				Message: fmt.Sprintf("%d comptes désactivés sur %d (%.0f%%) : envisager un archivage.",
					contexte.ComptesDesactives, contexte.ComptesTotal, ratio*100),
			})
		}
	}

	trierRecommandations(recommandations)

	score := 100
	for _, recommandation := range recommandations {
		score -= penalitePour(recommandation.Niveau)
	}
	if score < 0 {
		score = 0
	}
	return RapportSecurite{Recommandations: recommandations, Score: score}
}

// verifierPolitique checks a password policy and returns the
// matching recommendations.
func verifierPolitique(cible string, politique models.PasswordPolicy) []Recommandation {
	recommandations := []Recommandation{}

	switch {
	case politique.Longueur < 8:
		recommandations = append(recommandations, Recommandation{
			Type:    "mdp",
			Niveau:  GraviteCritique,
			Message: fmt.Sprintf("La politique mot de passe des %s est trop courte (%d caractères).", cible, politique.Longueur),
		})
	case politique.Longueur < 12:
		recommandations = append(recommandations, Recommandation{
			Type:    "mdp",
			Niveau:  GraviteAvertissement,
			Message: fmt.Sprintf("La politique mot de passe des %s pourrait être allongée (%d caractères).", cible, politique.Longueur),
		})
	}

	if !politique.Majuscules {
		recommandations = append(recommandations, Recommandation{
			Type:    "mdp",
			Niveau:  GraviteAvertissement,
			Message: fmt.Sprintf("La politique mot de passe des %s n'exige pas de majuscules.", cible),
		})
	}
	if !politique.Chiffres {
		recommandations = append(recommandations, Recommandation{
			Type:    "mdp",
			Niveau:  GraviteAvertissement,
			Message: fmt.Sprintf("La politique mot de passe des %s n'exige pas de chiffres.", cible),
		})
	}
	if !politique.CaracteresSpeciaux {
		recommandations = append(recommandations, Recommandation{
			Type:    "mdp",
			Niveau:  GraviteInfo,
			Message: fmt.Sprintf("La politique mot de passe des %s n'exige pas de caractères spéciaux.", cible),
		})
	}
	return recommandations
}

// Compteur ties a value (action type, operator) to its number
// of occurrences.
type Compteur struct {
	// Cle is the counted value.
	Cle string `json:"cle"`
	// Nombre is the number of occurrences.
	Nombre int `json:"nombre"`
}

// RapportJournal is the result of the action log analysis.
type RapportJournal struct {
	// Total is the number of entries analyzed.
	Total int `json:"total"`
	// Simulations is the number of simulated entries.
	Simulations int `json:"simulations"`
	// Echecs is the number of entries whose result is not a success.
	Echecs int `json:"echecs"`
	// ParType ranks the actions by type (descending).
	ParType []Compteur `json:"par_type"`
	// ParOperateur ranks the actions by operator (descending).
	ParOperateur []Compteur `json:"par_operateur"`
	// HorsHoraires counts the actions outside working hours (before 7:00, after 20:00).
	HorsHoraires int `json:"hors_horaires"`
	// Recommandations lists the advice drawn from the log.
	Recommandations []Recommandation `json:"recommandations"`
}

// HeureDebutJournee and HeureFinJournee bound the normal working hours.
const (
	HeureDebutJournee = 7
	HeureFinJournee   = 20
)

// AnalyserJournal sums up the action log and flags the points to
// watch (failures, deletions, activity outside working hours).
func AnalyserJournal(entrees []audit.Entry) RapportJournal {
	rapport := RapportJournal{Total: len(entrees), Recommandations: []Recommandation{}}
	parType := map[string]int{}
	parOperateur := map[string]int{}
	suppressions := 0

	for _, entree := range entrees {
		if entree.Simulation {
			rapport.Simulations++
		}
		if !resultatPositif(entree.Resultat) {
			rapport.Echecs++
		}
		if entree.ActionType != "" {
			parType[entree.ActionType]++
		}
		if entree.Utilisateur != "" {
			parOperateur[entree.Utilisateur]++
		}
		if strings.Contains(strings.ToLower(entree.ActionType), "suppress") ||
			strings.Contains(strings.ToLower(entree.ActionType), "suppression") {
			suppressions++
		}
		if horsHoraires(entree.Timestamp) {
			rapport.HorsHoraires++
		}
	}

	rapport.ParType = compteursTries(parType)
	rapport.ParOperateur = compteursTries(parOperateur)

	if rapport.Total > 0 && rapport.Echecs*10 > rapport.Total {
		rapport.Recommandations = append(rapport.Recommandations, Recommandation{
			Type:   "journal",
			Niveau: GraviteAvertissement,
			Message: fmt.Sprintf("%d échecs sur %d actions récentes : vérifier les droits et l'annuaire.",
				rapport.Echecs, rapport.Total),
		})
	}
	if suppressions > 0 {
		rapport.Recommandations = append(rapport.Recommandations, Recommandation{
			Type:   "journal",
			Niveau: GraviteInfo,
			Message: fmt.Sprintf("%d suppression(s) enregistrée(s) : revoir les justificatifs.",
				suppressions),
		})
	}
	if rapport.HorsHoraires > 0 {
		rapport.Recommandations = append(rapport.Recommandations, Recommandation{
			Type:   "journal",
			Niveau: GraviteInfo,
			Message: fmt.Sprintf("%d action(s) hors horaires ouvrés (avant %dh, après %dh).",
				rapport.HorsHoraires, HeureDebutJournee, HeureFinJournee),
		})
	}

	trierRecommandations(rapport.Recommandations)
	return rapport
}

// resultatPositif tells whether the result of an action is a success.
// An empty entry counts as a success (old entries).
func resultatPositif(resultat string) bool {
	switch strings.ToLower(strings.TrimSpace(resultat)) {
	case "", "succes", "succès", "ok", "success":
		return true
	}
	return false
}

// horsHoraires tells whether an ISO 8601 timestamp falls outside working hours.
// An unreadable timestamp is ignored (returns false).
func horsHoraires(horodatage string) bool {
	for _, disposition := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05"} {
		moment, err := time.Parse(disposition, horodatage)
		if err == nil {
			return moment.Hour() < HeureDebutJournee || moment.Hour() >= HeureFinJournee
		}
	}
	return false
}

// compteursTries converts a table to a list sorted by descending number
// then by ascending key (stable output).
func compteursTries(table map[string]int) []Compteur {
	compteurs := make([]Compteur, 0, len(table))
	for cle, nombre := range table {
		compteurs = append(compteurs, Compteur{Cle: cle, Nombre: nombre})
	}
	sort.Slice(compteurs, func(i, j int) bool {
		if compteurs[i].Nombre != compteurs[j].Nombre {
			return compteurs[i].Nombre > compteurs[j].Nombre
		}
		return compteurs[i].Cle < compteurs[j].Cle
	})
	return compteurs
}

// trierRecommandations sorts the recommendations by descending severity.
func trierRecommandations(recommandations []Recommandation) {
	sort.SliceStable(recommandations, func(i, j int) bool {
		if rangGravite(recommandations[i].Niveau) != rangGravite(recommandations[j].Niveau) {
			return rangGravite(recommandations[i].Niveau) > rangGravite(recommandations[j].Niveau)
		}
		return recommandations[i].Message < recommandations[j].Message
	})
}

// penalitePour returns the score penalty tied to a level.
func penalitePour(niveau string) int {
	switch niveau {
	case GraviteCritique:
		return penaliteCritique
	case GraviteAvertissement:
		return penaliteAvertissement
	case GraviteInfo:
		return penaliteInfo
	}
	return 0
}
