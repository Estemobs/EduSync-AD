package grouptemplates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/estemobs/EduSync-AD/internal/ad"
	"github.com/estemobs/EduSync-AD/internal/classspaces"
	"github.com/estemobs/EduSync-AD/internal/config"
)

// GroupeExistant describes a group present in the directory.
type GroupeExistant struct {
	DN  string
	SAM string
}

// Annuaire exposes the AD operations needed to instantiate a template.
// The interface allows testing the orchestration without a domain controller;
// `PoolAnnuaire` connects the implementation to `internal/ad`.
type Annuaire interface {
	// ListerOUEnfants returns the DNs of the child OUs of parentDN.
	ListerOUEnfants(ctx context.Context, parentDN string) ([]string, error)
	// CreerOU creates the OU named rdn under parentDN.
	CreerOU(ctx context.Context, parentDN, rdn string) error
	// ListerGroupes returns the groups present in a container.
	ListerGroupes(ctx context.Context, conteneur string) ([]GroupeExistant, error)
	// CreerGroupe creates a security group with the requested scope
	// ("global", "domainlocal" or "universal").
	CreerGroupe(ctx context.Context, dn, sam, portee string) error
}

// ActionGroupe records the creation (or the existence) of a group.
type ActionGroupe struct {
	Nom    string
	DN     string
	Sam    string
	Portee string
	Cree   bool
}

// ToDict serializes the action to the Python format (`asdict`).
func (a ActionGroupe) ToDict() map[string]any {
	return map[string]any{
		"name":    a.Nom,
		"dn":      a.DN,
		"sam":     a.Sam,
		"scope":   a.Portee,
		"created": a.Cree,
	}
}

// ResultatInstantiation records the full result of an instantiation.
type ResultatInstantiation struct {
	IDModele      string
	NomModele     string
	Valeurs       map[string]string
	OUDN          string
	OUCreee       bool
	Groupes       []ActionGroupe
	Artefacts     []string
	Enregistres   []string
	Notes         []string
	CheminRapport string
}

// GroupesCrees returns the groups really created.
func (r *ResultatInstantiation) GroupesCrees() []ActionGroupe {
	var crees []ActionGroupe
	for _, groupe := range r.Groupes {
		if groupe.Cree {
			crees = append(crees, groupe)
		}
	}
	return crees
}

// Resume returns a readable report of the instantiation.
func (r *ResultatInstantiation) Resume() string {
	lignes := []string{fmt.Sprintf("Modèle « %s » instancié.", r.NomModele)}
	if r.OUDN != "" {
		etat := "existante"
		if r.OUCreee {
			etat = "créée"
		}
		lignes = append(lignes, fmt.Sprintf("OU : %s (%s).", r.OUDN, etat))
	}
	crees := len(r.GroupesCrees())
	existants := len(r.Groupes) - crees
	detail := fmt.Sprintf("%d groupe(s)", len(r.Groupes))
	if crees > 0 {
		detail += fmt.Sprintf(", %d créé(s)", crees)
	}
	if existants > 0 {
		detail += fmt.Sprintf(", %d déjà présent(s)", existants)
	}
	lignes = append(lignes, detail+".")
	if len(r.Artefacts) > 0 {
		lignes = append(lignes, fmt.Sprintf("%d artefact(s) généré(s).", len(r.Artefacts)))
	}
	for _, item := range r.Enregistres {
		lignes = append(lignes, "✓ "+item)
	}
	return strings.Join(lignes, "\n")
}

// ToDict serializes the result to the Python format.
func (r *ResultatInstantiation) ToDict() map[string]any {
	valeurs := map[string]any{}
	for cle, valeur := range r.Valeurs {
		valeurs[cle] = valeur
	}
	groupes := make([]any, 0, len(r.Groupes))
	for _, groupe := range r.Groupes {
		groupes = append(groupes, groupe.ToDict())
	}
	artefacts := make([]any, 0, len(r.Artefacts))
	for _, artefact := range r.Artefacts {
		artefacts = append(artefacts, artefact)
	}
	enregistres := make([]any, 0, len(r.Enregistres))
	for _, item := range r.Enregistres {
		enregistres = append(enregistres, item)
	}
	notes := make([]any, 0, len(r.Notes))
	for _, note := range r.Notes {
		notes = append(notes, note)
	}
	return map[string]any{
		"modele":      r.NomModele,
		"id":          r.IDModele,
		"valeurs":     valeurs,
		"ou_dn":       r.OUDN,
		"ou_creee":    r.OUCreee,
		"groupes":     groupes,
		"artefacts":   artefacts,
		"enregistres": enregistres,
		"notes":       notes,
		"horodatage":  time.Now().UTC().Format("2006-01-02T15:04:05+00:00"),
	}
}

// OptionsInstantiation drives the instantiation. The zero value reproduces the
// Python defaults (`register_scoped=True`, `apply_home_globally=False`,
// no artifact, parent OU of the template).
type OptionsInstantiation struct {
	// OUParente replaces the parent OU of the template (nil = that of the template).
	OUParente *string
	// DossierArtefacts is the generation folder ("" = no artifact).
	DossierArtefacts string
	// SansScope disables recording the profile and home folder of the OU.
	SansScope bool
	// DossierPersoGlobal replaces the general configuration of the home folders.
	DossierPersoGlobal bool
	// Apercu lists the settings that would be saved, without saving them.
	Apercu bool
	// Domaine prefixes the identifiers of the ACEs in the spaces script.
	Domaine string
	// DossierConfig is the folder of the shared configs ("" = config).
	DossierConfig string
}

// Instancier creates the OU and the groups of the template then generates the
// artifacts (logon script, spaces script, JSON report).
//
// The operation is idempotent: an OU or a group already present is not
// recreated. The validation and the computation of the targets come before any
// write to the AD.
func Instancier(
	ctx context.Context,
	annuaire Annuaire,
	modele ModeleGroupe,
	valeurs map[string]string,
	opts OptionsInstantiation,
) (*ResultatInstantiation, error) {
	erreurs := append(modele.Validate(), ValiderValeurs(modele, valeurs)...)
	if len(erreurs) > 0 {
		return nil, errors.New(strings.Join(erreurs, "; "))
	}

	parent := modele.OUParenteDN
	if opts.OUParente != nil {
		parent = *opts.OUParente
	}
	parent = strings.TrimSpace(parent)
	if parent == "" {
		return nil, errors.New("Aucune OU parente (à renseigner dans le modèle ou à l'instanciation).")
	}

	resultat := &ResultatInstantiation{
		IDModele:  modele.ID,
		NomModele: modele.Nom,
		Valeurs:   map[string]string{},
	}
	for cle, valeur := range valeurs {
		resultat.Valeurs[cle] = valeur
	}

	// 0. Target computed + re-scoped script validated BEFORE any write to the AD.
	conteneur := parent
	ouDN := ""
	rdn := ""
	if modele.MotifOU != "" {
		rendu, err := RendreMotif(modele.MotifOU, valeurs)
		if err != nil {
			return nil, err
		}
		rdn = rendu
		ouDN = fmt.Sprintf("ou=%s,%s", EchapperRDN(rdn), parent)
		conteneur = ouDN
	}
	var script *ScriptLogon
	if modele.ScriptLogon != nil {
		copie := *modele.ScriptLogon
		script = &copie
		if ouDN != "" {
			script.Portee = "ou"
			script.PorteeDN = ouDN
		}
		if erreursScript := script.Validate(); len(erreursScript) > 0 {
			return nil, fmt.Errorf("Script de connexion : %s", strings.Join(erreursScript, "; "))
		}
	}

	// 1. Dedicated OU (if there is a pattern), idempotent.
	if ouDN != "" {
		enfants, err := annuaire.ListerOUEnfants(ctx, parent)
		if err != nil {
			return nil, err
		}
		existe := false
		cible := strings.ToLower(ouDN)
		for _, enfant := range enfants {
			if strings.ToLower(strings.TrimSpace(enfant)) == cible {
				existe = true
				break
			}
		}
		if !existe {
			if err := annuaire.CreerOU(ctx, parent, rdn); err != nil {
				return nil, err
			}
		}
		resultat.OUDN = ouDN
		resultat.OUCreee = !existe
		conteneur = ouDN
	}

	// 2. Groupes auto — idempotents.
	existants, err := annuaire.ListerGroupes(ctx, conteneur)
	if err != nil {
		return nil, err
	}
	connus := map[string]bool{}
	for _, groupe := range existants {
		connus[strings.ToLower(strings.TrimSpace(groupe.DN))] = true
	}
	for _, spec := range modele.Groupes {
		nom, err := RendreMotif(spec.MotifNom, valeurs)
		if err != nil {
			return nil, err
		}
		dn := fmt.Sprintf("cn=%s,%s", EchapperRDN(nom), conteneur)
		sam := SamGroupe(nom)
		cree := !connus[strings.ToLower(dn)]
		if cree {
			if err := annuaire.CreerGroupe(ctx, dn, sam, spec.Portee); err != nil {
				return nil, err
			}
			connus[strings.ToLower(dn)] = true
		}
		resultat.Groupes = append(resultat.Groupes, ActionGroupe{
			Nom: nom, DN: dn, Sam: sam, Portee: spec.Portee, Cree: cree,
		})
	}

	// 3. OU-scoped configs (M13 profile, M17 home folder).
	dossierConfig := opts.DossierConfig
	if dossierConfig == "" {
		resolu, err := config.ConfigDir()
		if err != nil {
			return nil, err
		}
		dossierConfig = resolu
	}
	if err := saveSettings(dossierConfig, modele, opts, resultat); err != nil {
		return nil, err
	}

	// 4. Artefacts.
	if opts.DossierArtefacts != "" {
		if err := os.MkdirAll(opts.DossierArtefacts, 0o750); err != nil {
			return nil, fmt.Errorf("grouptemplates: création du dossier d'artefacts: %w", err)
		}
		if script != nil {
			chemin, err := deployerScript(*script, opts.DossierArtefacts)
			if err != nil {
				return nil, err
			}
			resultat.Artefacts = append(resultat.Artefacts, chemin)
		}

		if modele.Espace != nil {
			var plansEspaces []classspaces.Plan
			for _, action := range resultat.Groupes {
				plansEspaces = append(plansEspaces, classspaces.Plan{
					GroupDN:   action.DN,
					GroupName: action.Nom,
					Path:      modele.Espace.CheminPour(action.Nom),
				})
			}
			contenu := classspaces.ScriptCreation(plansEspaces, opts.Domaine)
			chemin := filepath.Join(opts.DossierArtefacts, "espaces_classes.ps1")
			if err := ecrireScriptPS(chemin, contenu); err != nil {
				return nil, err
			}
			resultat.Artefacts = append(resultat.Artefacts, chemin)
		}

		rapport := resultat.ToDict()
		rapport["heures_connexion"] = rapportHeures(modele)
		if modele.Politique != nil {
			rapport["politique_mdp"] = PolitiqueVersDict(*modele.Politique)
		} else {
			rapport["politique_mdp"] = nil
		}
		rapport["licences_o365"] = listesChaines(modele.Licences)
		if modele.Dossier != nil {
			rapport["dossier_personnel"] = modele.Dossier.ToDict()
		} else {
			rapport["dossier_personnel"] = nil
		}
		rapport["ou_parente"] = parent

		nom := fmt.Sprintf("instantiation-%s.json", nomSûr(modele.ID, valeurs))
		cheminRapport := filepath.Join(opts.DossierArtefacts, nom)
		donnees, err := json.MarshalIndent(rapport, "", "  ")
		if err != nil {
			return nil, fmt.Errorf("grouptemplates: sérialisation du rapport: %w", err)
		}
		if err := os.WriteFile(cheminRapport, donnees, 0o600); err != nil {
			return nil, fmt.Errorf("grouptemplates: écriture du rapport: %w", err)
		}
		resultat.Artefacts = append(resultat.Artefacts, cheminRapport)
		resultat.CheminRapport = cheminRapport
	}

	// 5. Notes about deferred application (fields recorded, not applied here).
	if modele.Politique != nil {
		resultat.Notes = append(resultat.Notes,
			"Politique de mot de passe : appliquée à la génération lors de la "+
				"création des comptes (réglage MDP de la création de comptes).")
	}
	if modele.PrereglageHeure != "" {
		resultat.Notes = append(resultat.Notes, fmt.Sprintf(
			"Heures de connexion « %s » : à appliquer aux comptes depuis l'onglet "+
				"Heures de connexion (M16).", modele.PrereglageHeure))
	}
	if len(modele.Licences) > 0 {
		resultat.Notes = append(resultat.Notes,
			"Licences O365 : à assigner via le module Microsoft 365 (M19) — "+
				"usage_location requis avant assignation.")
	}
	if resultat.OUDN != "" && opts.SansScope {
		var ignored []string
		if modele.Profil != nil {
			ignored = append(ignored, "profil")
		}
		if modele.Dossier != nil && !opts.DossierPersoGlobal {
			ignored = append(ignored, "dossier personnel")
		}
		if len(ignored) > 0 {
			resultat.Notes = append(resultat.Notes, fmt.Sprintf(
				"Réglages du modèle non enregistrés (%s) : cocher « Appliquer le profil et le "+
					"dossier personnel » pour les donner aux comptes créés dans cette OU.",
				strings.Join(ignored, ", ")))
		}
	}
	if modele.Dossier != nil && (!opts.SansScope || opts.DossierPersoGlobal) {
		resultat.Notes = append(resultat.Notes,
			"Dossier personnel : le chemin est écrit sur le compte, le dossier lui-même "+
				"doit être créé sur le serveur de fichiers.")
	}
	return resultat, nil
}

// EchapperRDN escapes a relative DN name like `ldap3.utils.dn.escape_rdn`.
// The implementation lives in the ad package (shared with the M27 portal).
func EchapperRDN(valeur string) string {
	return ad.EchapperRDN(valeur)
}

// deployerScript writes a logon script to a folder (M15
// convention: `.bat`/`.vbs` without BOM, `.ps1` with BOM) and returns its path.
func deployerScript(script ScriptLogon, dossier string) (string, error) {
	chemin := filepath.Join(dossier, script.NomFichierScript())
	if script.Type == "ps1" {
		if err := ecrireScriptPS(chemin, script.Contenu); err != nil {
			return "", err
		}
		return chemin, nil
	}
	if err := os.WriteFile(chemin, []byte(script.Contenu), 0o600); err != nil {
		return "", fmt.Errorf("grouptemplates: écriture du script: %w", err)
	}
	return chemin, nil
}

// ecrireScriptPS writes a PowerShell script in UTF-8 with BOM.
func ecrireScriptPS(chemin, contenu string) error {
	donnees := append([]byte{0xEF, 0xBB, 0xBF}, []byte(contenu)...)
	if err := os.WriteFile(chemin, donnees, 0o600); err != nil {
		return fmt.Errorf("grouptemplates: écriture du script: %w", err)
	}
	return nil
}

// -- Logon hours (summary for the report) -----------------------------------

// joursAffichage lists the days in display order (Monday → Sunday).
var joursAffichage = []string{"Lundi", "Mardi", "Mercredi", "Jeudi", "Vendredi", "Samedi", "Dimanche"}

// PrereglageHeures describes a logon hours preset.
type PrereglageHeures struct {
	Nom         string
	Description string
	Plages      []PlageHeures
}

// PlageHeures describes a range (days displayed, start hour, end hour excluded).
type PlageHeures struct {
	Jours []int
	Debut int
	Fin   int
}

// prereglagesHeures returns the built-in presets (mirror of
// `LogonHoursPreset.builtin()`).
func prereglagesHeures() []PrereglageHeures {
	semaine := []int{0, 1, 2, 3, 4}
	return []PrereglageHeures{
		{
			Nom:         "Heures cours",
			Description: "Lun–Ven 8h–18h, Sam 8h–12h (rythme scolaire)",
			Plages: []PlageHeures{
				{Jours: semaine, Debut: 8, Fin: 18},
				{Jours: []int{5}, Debut: 8, Fin: 12},
			},
		},
		{
			Nom:         "Heures admin",
			Description: "Lun–Ven 7h–20h, Sam 9h–13h (personnel encadrant)",
			Plages: []PlageHeures{
				{Jours: semaine, Debut: 7, Fin: 20},
				{Jours: []int{5}, Debut: 9, Fin: 13},
			},
		},
		{
			Nom:         "Personnalisé",
			Description: "Conserver la grille éditée manuellement (aucun modèle)",
			Plages:      []PlageHeures{},
		},
	}
}

// nomsPrereglages returns the names of the built-in presets.
func nomsPrereglages() []string {
	noms := make([]string, 0, 3)
	for _, prereglage := range prereglagesHeures() {
		noms = append(noms, prereglage.Nom)
	}
	return noms
}

// construireGrille builds a 7×24 grid in display order.
func construireGrille(prereglage PrereglageHeures) [7][24]bool {
	var grille [7][24]bool
	for _, plage := range prereglage.Plages {
		for _, jour := range plage.Jours {
			if jour < 0 || jour > 6 {
				continue
			}
			debut := max(plage.Debut, 0)
			fin := min(plage.Fin, 24)
			for heure := debut; heure < fin; heure++ {
				grille[jour][heure] = true
			}
		}
	}
	return grille
}

// resumeGrille produces a compact summary of a grid (mirror of `grid_summary`).
func resumeGrille(grille [7][24]bool) string {
	sansRestriction := true
	vide := true
	for jour := 0; jour < 7; jour++ {
		for heure := 0; heure < 24; heure++ {
			if grille[jour][heure] {
				vide = false
			} else {
				sansRestriction = false
			}
		}
	}
	if sansRestriction {
		return "Toutes heures (sans restriction)"
	}
	if vide {
		return "Aucune heure autorisée"
	}

	type groupeJours struct {
		jours   []int
		horaire []int
	}
	var groupes []groupeJours
	for jour := 0; jour < 7; jour++ {
		var horaire []int
		for heure := 0; heure < 24; heure++ {
			if grille[jour][heure] {
				horaire = append(horaire, heure)
			}
		}
		if len(groupes) > 0 {
			dernier := groupes[len(groupes)-1]
			if egalHoraire(dernier.horaire, horaire) && dernier.jours[len(dernier.jours)-1] == jour-1 {
				groupes[len(groupes)-1].jours = append(groupes[len(groupes)-1].jours, jour)
				continue
			}
		}
		groupes = append(groupes, groupeJours{jours: []int{jour}, horaire: horaire})
	}

	var parties []string
	for _, groupe := range groupes {
		libelle := joursAffichage[groupe.jours[0]]
		if len(groupe.jours) > 1 {
			libelle = fmt.Sprintf("%s–%s", joursAffichage[groupe.jours[0]], joursAffichage[groupe.jours[len(groupe.jours)-1]])
		}
		if len(groupe.horaire) == 0 {
			parties = append(parties, libelle+" fermé")
		} else {
			parties = append(parties, libelle+" "+plagesHoraire(groupe.horaire))
		}
	}
	return strings.Join(parties, " ; ")
}

// plagesHoraire formats allowed hours as "08:00-12:00" ranges.
func plagesHoraire(heures []int) string {
	if len(heures) == 0 {
		return "fermé"
	}
	var plages []string
	debut := heures[0]
	precedent := heures[0]
	for _, heure := range heures[1:] {
		if heure == precedent+1 {
			precedent = heure
			continue
		}
		plages = append(plages, fmt.Sprintf("%s-%s", etiquetteHeure(debut), etiquetteHeure(precedent+1)))
		debut = heure
		precedent = heure
	}
	plages = append(plages, fmt.Sprintf("%s-%s", etiquetteHeure(debut), etiquetteHeure(precedent+1)))
	return strings.Join(plages, ", ")
}

func etiquetteHeure(heure int) string {
	return fmt.Sprintf("%02d:00", heure)
}

func egalHoraire(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// rapportHeures builds the "heures_connexion" section of the report.
func rapportHeures(modele ModeleGroupe) map[string]any {
	if modele.PrereglageHeure == "" {
		return nil
	}
	for _, prereglage := range prereglagesHeures() {
		if prereglage.Nom == modele.PrereglageHeure {
			return map[string]any{
				"preset": prereglage.Nom,
				"resume": resumeGrille(construireGrille(prereglage)),
			}
		}
	}
	return nil
}

// nomSûr computes the name of the instantiation report.
func nomSûr(idModele string, valeurs map[string]string) string {
	cles := make([]string, 0, len(valeurs))
	for cle := range valeurs {
		cles = append(cles, cle)
	}
	sort.Strings(cles)
	premier := ""
	for _, cle := range cles {
		if strings.TrimSpace(valeurs[cle]) != "" {
			premier = valeurs[cle]
			break
		}
	}
	if premier == "" {
		premier = idModele
	}
	netoye := strings.Trim(reNomSur.ReplaceAllString(premier, "-"), "-.")
	if netoye == "" {
		return idModele
	}
	return netoye
}

func listesChaines(source []string) []any {
	liste := make([]any, 0, len(source))
	for _, item := range source {
		liste = append(liste, item)
	}
	return liste
}
