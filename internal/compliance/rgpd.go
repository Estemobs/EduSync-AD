package compliance

import (
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/estemobs/EduSync-AD/internal/audit"
	"github.com/estemobs/EduSync-AD/internal/portal"
)

// CompteRGPD is the projection of an account for the GDPR report.
type CompteRGPD struct {
	// Identifiant is the sAMAccountName.
	Identifiant string
	// NomComplet is the display name of the holder.
	NomComplet string
	// Mail is the e-mail address (may be empty).
	Mail string
	// OU is the organizational unit that holds the account.
	OU string
	// Actif tells whether the account is enabled.
	Actif bool
	// CreeLe is the creation timestamp (ISO 8601, empty if unknown).
	CreeLe string
}

// SourcesRGPD gathers the raw data the report needs.
type SourcesRGPD struct {
	// Comptes are the accounts of the directory analyzed.
	Comptes []CompteRGPD
	// Entrees is the action log.
	Entrees []audit.Entry
	// Demandes are the pre-registrations of the portal.
	Demandes []portal.Demande
	// Secrets lists the identifiers present in the local vault.
	Secrets []string
}

// OptionsRGPD sets up the generation of the report.
type OptionsRGPD struct {
	// Debut and Fin bound the period analyzed (zero = default period:
	// one year before the end).
	Debut time.Time
	Fin   time.Time
	// Personne is the identifier whose data is searched for (right to
	// erasure). Empty = no search by person.
	Personne string
	// ConservationJours is the retention period used (0 = 365).
	ConservationJours int
}

// InventaireDonnees quantifies the personal data stored.
type InventaireDonnees struct {
	// TotalComptes is the number of accounts in the directory.
	TotalComptes int `json:"total_comptes"`
	// ComptesActifs is the number of enabled accounts.
	ComptesActifs int `json:"comptes_actifs"`
	// ComptesDesactives is the number of disabled accounts.
	ComptesDesactives int `json:"comptes_desactives"`
	// ComptesSansMail is the number of accounts without an e-mail address.
	ComptesSansMail int `json:"comptes_sans_mail"`
	// ComptesAnciens is the number of accounts created before the retention
	// period.
	ComptesAnciens int `json:"comptes_anciens"`
	// EntreesJournal is the number of log entries analyzed.
	EntreesJournal int `json:"entrees_journal"`
	// EntreesSimulation is the number of simulated entries.
	EntreesSimulation int `json:"entrees_simulation"`
	// EntreesAnciennes is the number of entries older than the retention
	// period.
	EntreesAnciennes int `json:"entrees_anciennes"`
	// DemandesPortail is the number of pre-registrations recorded.
	DemandesPortail int `json:"demandes_portail"`
	// SecretsCoffre is the number of secrets kept in the local vault.
	SecretsCoffre int `json:"secrets_coffre"`
	// Operateurs is the number of distinct operators present in the log.
	Operateurs int `json:"operateurs"`
}

// SectionDonnees describes a category of personal data processed.
type SectionDonnees struct {
	// Categorie names the data set.
	Categorie string `json:"categorie"`
	// Source tells the file or directory of origin.
	Source string `json:"source"`
	// Champs lists the personal data concerned.
	Champs []string `json:"champs"`
	// Finalite recalls the reason for the processing.
	Finalite string `json:"finalite"`
	// ConservationJours is the retention period applied.
	ConservationJours int `json:"conservation_jours"`
}

// ReferencePersonne locates a piece of personal data in the local sources.
type ReferencePersonne struct {
	// Source is the data set ("journal", "portail", "coffre").
	Source string `json:"source"`
	// Reference identifies the record (entry id, request id…).
	Reference string `json:"reference"`
	// Champ is the field concerned.
	Champ string `json:"champ"`
	// Valeur is the value found (personal data).
	Valeur string `json:"valeur"`
}

// RecommandationRGPD is a compliance advice.
type RecommandationRGPD struct {
	// Type classifies the advice ("conservation", "anonymisation", "securite").
	Type string `json:"type"`
	// Niveau is NiveauInfo, NiveauAvertissement or NiveauCritique.
	Niveau string `json:"niveau"`
	// Message is the readable advice.
	Message string `json:"message"`
}

// PeriodeRGPD bounds the period analyzed.
type PeriodeRGPD struct {
	// Debut is the lower bound (ISO 8601, seconds).
	Debut string `json:"debut"`
	// Fin is the upper bound (ISO 8601, seconds).
	Fin string `json:"fin"`
}

// RapportRGPD is the result of `GenererRapportRGPD`.
type RapportRGPD struct {
	// GenerationDate is the time of generation.
	GenerationDate string `json:"generation_date"`
	// Periode bounds the analysis.
	Periode PeriodeRGPD `json:"periode"`
	// Inventaire quantifies the personal data.
	Inventaire InventaireDonnees `json:"inventaire"`
	// Sections describes the data sets processed.
	Sections []SectionDonnees `json:"sections"`
	// DroitOubli locates the data of a person (search by person).
	DroitOubli []ReferencePersonne `json:"droit_oubli"`
	// Recommandations lists the compliance advice.
	Recommandations []RecommandationRGPD `json:"recommandations"`
}

// ConservationDefautJours is the default retention period.
const ConservationDefautJours = 365

// GenererRapportRGPD produces a compliance report on the personal data
// stored locally: directory accounts, action log, portal
// pre-registrations and password vault.
//
// The report is **read-only**: it neither deletes nor modifies any
// data. The action log is append-only (traceability requirement), so
// the right to erasure is exercised there through a documented manual
// pseudonymization, not through a deletion.
func GenererRapportRGPD(sources SourcesRGPD, options OptionsRGPD, maintenant time.Time) RapportRGPD {
	fin := options.Fin
	if fin.IsZero() {
		fin = maintenant
	}
	debut := options.Debut
	if debut.IsZero() {
		debut = fin.AddDate(-1, 0, 0)
	}
	conservation := options.ConservationJours
	if conservation <= 0 {
		conservation = ConservationDefautJours
	}
	limite := fin.AddDate(0, 0, -conservation)

	rapport := RapportRGPD{
		GenerationDate:  maintenant.Format(formatISO),
		Periode:         PeriodeRGPD{Debut: debut.Format(formatISO), Fin: fin.Format(formatISO)},
		Inventaire:      InventaireDonnees{},
		Sections:        sectionsRGPD(conservation),
		DroitOubli:      []ReferencePersonne{},
		Recommandations: []RecommandationRGPD{},
	}

	// Directory accounts.
	inventaire := rapport.Inventaire
	inventaire.TotalComptes = len(sources.Comptes)
	for _, compte := range sources.Comptes {
		if compte.Actif {
			inventaire.ComptesActifs++
		} else {
			inventaire.ComptesDesactives++
		}
		if strings.TrimSpace(compte.Mail) == "" {
			inventaire.ComptesSansMail++
		}
		if cree, err := time.Parse(time.RFC3339, compte.CreeLe); err == nil && cree.Before(limite) {
			inventaire.ComptesAnciens++
		}
	}

	// Action log.
	operateurs := map[string]bool{}
	inventaire.EntreesJournal = len(sources.Entrees)
	for _, entree := range sources.Entrees {
		if entree.Simulation {
			inventaire.EntreesSimulation++
		}
		if entree.Utilisateur != "" {
			operateurs[strings.ToLower(entree.Utilisateur)] = true
		}
		if moment, err := time.Parse(time.RFC3339, entree.Timestamp); err == nil && moment.Before(limite) {
			inventaire.EntreesAnciennes++
		}
	}
	inventaire.Operateurs = len(operateurs)

	inventaire.DemandesPortail = len(sources.Demandes)
	inventaire.SecretsCoffre = len(sources.Secrets)
	rapport.Inventaire = inventaire

	// Search by person (right to erasure).
	if strings.TrimSpace(options.Personne) != "" {
		rapport.DroitOubli = ChercherDroitOubli(sources, options.Personne)
	}

	rapport.Recommandations = recommandationsRGPD(rapport, conservation)
	return rapport
}

// ChercherDroitOubli locates every occurrence of a person in the local
// sources (log, pre-registrations, vault). No data is modified:
// the result serves as a basis for a manual pseudonymization.
func ChercherDroitOubli(sources SourcesRGPD, personne string) []ReferencePersonne {
	cible := strings.ToLower(strings.TrimSpace(personne))
	if cible == "" {
		return []ReferencePersonne{}
	}

	references := []ReferencePersonne{}
	for _, compte := range sources.Comptes {
		if correspond(cible, compte.Identifiant, compte.Mail, compte.NomComplet) {
			references = append(references, ReferencePersonne{
				Source: "annuaire", Reference: compte.Identifiant, Champ: "compte",
				Valeur: strings.TrimSpace(compte.NomComplet + " " + compte.Mail),
			})
		}
	}
	for _, entree := range sources.Entrees {
		if correspond(cible, entree.Compte, entree.Utilisateur, entree.Detail) {
			references = append(references, ReferencePersonne{
				Source: "journal", Reference: fmt.Sprintf("%d", entree.ID),
				Champ: entree.ActionType, Valeur: entree.Compte,
			})
		}
	}
	for _, demande := range sources.Demandes {
		if correspond(cible, demande.Mail, demande.NomComplet(), demande.Prenom, demande.Nom) {
			references = append(references, ReferencePersonne{
				Source: "portail", Reference: demande.ID, Champ: "demande",
				Valeur: strings.TrimSpace(demande.NomComplet() + " " + demande.Mail),
			})
		}
	}
	for _, secret := range sources.Secrets {
		if strings.ToLower(strings.TrimSpace(secret)) == cible {
			references = append(references, ReferencePersonne{
				Source: "coffre", Reference: secret, Champ: "mot_de_passe",
				Valeur: "(secret chiffré)",
			})
		}
	}

	sort.SliceStable(references, func(i, j int) bool {
		if references[i].Source != references[j].Source {
			return references[i].Source < references[j].Source
		}
		return references[i].Reference < references[j].Reference
	})
	return references
}

// correspond tests whether one of the fields equals the target (case-insensitive)
// or holds it as a whole delimited word (for the `detail` of the log).
func correspond(cible string, champs ...string) bool {
	for _, champ := range champs {
		valeur := strings.ToLower(strings.TrimSpace(champ))
		if valeur == "" {
			continue
		}
		if valeur == cible || strings.Contains(valeur, cible) {
			return true
		}
	}
	return false
}

// sectionsRGPD describes the sets of personal data processed by the
// application. These sheets are static: they document the processing.
func sectionsRGPD(conservation int) []SectionDonnees {
	return []SectionDonnees{
		{
			Categorie: "comptes annuaire", Source: "Active Directory",
			Champs:            []string{"nom", "prénom", "identifiant", "adresse mail", "OU", "appartenances aux groupes"},
			Finalite:          "gestion du cycle de vie des comptes scolaires",
			ConservationJours: conservation,
		},
		{
			Categorie: "journal d'actions", Source: "journal.db",
			Champs:            []string{"opérateur", "compte visé", "horodatage", "détail"},
			Finalite:          "traçabilité des opérations et sécurité (append-only)",
			ConservationJours: conservation,
		},
		{
			Categorie: "pré-inscriptions portail", Source: "portail.db",
			Champs:            []string{"nom", "prénom", "adresse mail", "classe", "motif"},
			Finalite:          "demande de création de compte par l'usager",
			ConservationJours: conservation,
		},
		{
			Categorie: "coffre de mots de passe", Source: "password_vault.sqlite3",
			Champs:            []string{"identifiant", "mot de passe (chiffré AES-256)"},
			Finalite:          "restitution des mots de passe positionnés par l'application",
			ConservationJours: conservation,
		},
		{
			Categorie: "sites et secrets locaux", Source: "domaines.json, secret.key, api_keys.json",
			Champs:            []string{"contrôleurs", "identifiants techniques", "empreintes de clés"},
			Finalite:          "connexions multi-domaine et accès à l'API",
			ConservationJours: conservation,
		},
	}
}

// recommandationsRGPD produces the compliance advice from the
// inventory.
func recommandationsRGPD(rapport RapportRGPD, conservation int) []RecommandationRGPD {
	recommandations := []RecommandationRGPD{}
	inventaire := rapport.Inventaire

	if inventaire.ComptesAnciens > 0 {
		recommandations = append(recommandations, RecommandationRGPD{
			Type: "conservation", Niveau: NiveauAvertissement,
			Message: fmt.Sprintf(
				"%d compte(s) créés il y a plus de %d jours : vérifier leur utilité et archiver les comptes inactifs.",
				inventaire.ComptesAnciens, conservation),
		})
	}
	if inventaire.ComptesDesactives > 0 {
		recommandations = append(recommandations, RecommandationRGPD{
			Type: "anonymisation", Niveau: NiveauInfo,
			Message: fmt.Sprintf(
				"%d compte(s) désactivé(s) : planifier leur anonymisation ou leur suppression après le délai de conservation.",
				inventaire.ComptesDesactives),
		})
	}
	if inventaire.EntreesAnciennes > 0 {
		recommandations = append(recommandations, RecommandationRGPD{
			Type: "conservation", Niveau: NiveauAvertissement,
			Message: fmt.Sprintf(
				"%d entrée(s) de journal dépassent la durée de conservation : exporter puis purger (`audit purge`).",
				inventaire.EntreesAnciennes),
		})
	}
	if inventaire.ComptesSansMail > 0 {
		recommandations = append(recommandations, RecommandationRGPD{
			Type: "securite", Niveau: NiveauInfo,
			Message: fmt.Sprintf(
				"%d compte(s) sans adresse de messagerie : la notification aux usagers ne peut pas être assurée.",
				inventaire.ComptesSansMail),
		})
	}
	if inventaire.SecretsCoffre > 0 {
		recommandations = append(recommandations, RecommandationRGPD{
			Type: "securite", Niveau: NiveauInfo,
			Message: fmt.Sprintf(
				"%d secret(s) conservés localement : le coffre ne doit pas quitter la machine d'administration (chiffrement AES-256, permissions 0600).",
				inventaire.SecretsCoffre),
		})
	}
	if len(recommandations) == 0 {
		recommandations = append(recommandations, RecommandationRGPD{
			Type: "conservation", Niveau: NiveauInfo,
			Message: "Aucun écart de conservation détecté sur la période analysée.",
		})
	}
	return recommandations
}

// ExporterRapportRGPDCSV writes the report in CSV format (columns
// `categorie;cle;valeur`). The file is created with 0600 permissions because
// it holds personal data.
func ExporterRapportRGPDCSV(rapport RapportRGPD, chemin string) (string, error) {
	if strings.TrimSpace(chemin) == "" {
		return "", fmt.Errorf("compliance: chemin d'export vide")
	}
	if dir := filepath.Dir(chemin); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", fmt.Errorf("compliance: création du dossier d'export: %w", err)
		}
	}

	fichier, err := os.OpenFile(chemin, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return "", fmt.Errorf("compliance: création de %s: %w", chemin, err)
	}
	defer fichier.Close() //nolint:errcheck // the close error brings nothing here

	writer := csv.NewWriter(fichier)
	lignes := [][]string{{"categorie", "cle", "valeur"}}
	lignes = append(lignes,
		[]string{"rapport", "generation_date", rapport.GenerationDate},
		[]string{"periode", "debut", rapport.Periode.Debut},
		[]string{"periode", "fin", rapport.Periode.Fin},
	)
	inventaire := rapport.Inventaire
	lignes = append(lignes,
		[]string{"inventaire", "total_comptes", fmt.Sprintf("%d", inventaire.TotalComptes)},
		[]string{"inventaire", "comptes_actifs", fmt.Sprintf("%d", inventaire.ComptesActifs)},
		[]string{"inventaire", "comptes_desactives", fmt.Sprintf("%d", inventaire.ComptesDesactives)},
		[]string{"inventaire", "comptes_sans_mail", fmt.Sprintf("%d", inventaire.ComptesSansMail)},
		[]string{"inventaire", "comptes_anciens", fmt.Sprintf("%d", inventaire.ComptesAnciens)},
		[]string{"inventaire", "entrees_journal", fmt.Sprintf("%d", inventaire.EntreesJournal)},
		[]string{"inventaire", "entrees_simulation", fmt.Sprintf("%d", inventaire.EntreesSimulation)},
		[]string{"inventaire", "entrees_anciennes", fmt.Sprintf("%d", inventaire.EntreesAnciennes)},
		[]string{"inventaire", "demandes_portail", fmt.Sprintf("%d", inventaire.DemandesPortail)},
		[]string{"inventaire", "secrets_coffre", fmt.Sprintf("%d", inventaire.SecretsCoffre)},
		[]string{"inventaire", "operateurs", fmt.Sprintf("%d", inventaire.Operateurs)},
	)
	for _, section := range rapport.Sections {
		lignes = append(lignes, []string{"section", section.Categorie, section.Source})
	}
	for _, reference := range rapport.DroitOubli {
		lignes = append(lignes, []string{"droit_oubli", reference.Source + "/" + reference.Reference, reference.Valeur})
	}
	for _, recommandation := range rapport.Recommandations {
		lignes = append(lignes, []string{"recommandation", recommandation.Type + "/" + recommandation.Niveau, recommandation.Message})
	}

	if err := writer.WriteAll(lignes); err != nil {
		return "", fmt.Errorf("compliance: écriture de %s: %w", chemin, err)
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		return "", fmt.Errorf("compliance: écriture de %s: %w", chemin, err)
	}
	return chemin, nil
}
