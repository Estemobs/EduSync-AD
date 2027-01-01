package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/estemobs/EduSync-AD/internal/grouptemplates"
)

// cmdGroupTemplates handles the group templates (M23).
func cmdGroupTemplates(args []string, stdout, _ io.Writer) error {
	if len(args) == 0 {
		return &codeSortie{code: 2, err: errors.New("missing subcommand: list, show, validate, duplicate, remove, export, import, builtins or plan")}
	}
	switch args[0] {
	case "list":
		return cmdGroupTemplatesList(args[1:], stdout)
	case "show":
		return cmdGroupTemplatesShow(args[1:], stdout)
	case "validate":
		return cmdGroupTemplatesValidate(args[1:], stdout)
	case "duplicate":
		return cmdGroupTemplatesDuplicate(args[1:], stdout)
	case "remove":
		return cmdGroupTemplatesRemove(args[1:], stdout)
	case "export":
		return cmdGroupTemplatesExport(args[1:], stdout)
	case "import":
		return cmdGroupTemplatesImport(args[1:], stdout)
	case "builtins":
		return cmdGroupTemplatesBuiltins(args[1:], stdout)
	case "plan":
		return cmdGroupTemplatesPlan(args[1:], stdout)
	default:
		return &codeSortie{code: 2, err: fmt.Errorf("unknown subcommand %q", args[0])}
	}
}

// chargerModelesGT loads the templates from the configuration folder.
func chargerModelesGT() (string, []grouptemplates.ModeleGroupe, error) {
	dossier, err := config.ConfigDir()
	if err != nil {
		return "", nil, err
	}
	return dossier, grouptemplates.ChargerModeles(grouptemplates.CheminParDefaut(dossier)), nil
}

// trouverModeleGT returns the template with the given identifier.
func trouverModeleGT(modeles []grouptemplates.ModeleGroupe, id string) (grouptemplates.ModeleGroupe, bool) {
	for _, modele := range modeles {
		if modele.ID == id {
			return modele, true
		}
	}
	return grouptemplates.ModeleGroupe{}, false
}

// analyserValeurs turns "cle=valeur" into a dictionary of patterns.
func analyserValeurs(entrees []string) (map[string]string, error) {
	valeurs := map[string]string{}
	for _, entree := range entrees {
		parties := strings.SplitN(entree, "=", 2)
		if len(parties) != 2 || strings.TrimSpace(parties[0]) == "" {
			return nil, fmt.Errorf("grouptemplates: value expected in the champ=valeur format (got %q)", entree)
		}
		valeurs[strings.TrimSpace(parties[0])] = parties[1]
	}
	return valeurs, nil
}

func cmdGroupTemplatesList(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("group-templates list", flag.ContinueOnError)
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	_, modeles, err := chargerModelesGT()
	if err != nil {
		return err
	}

	type resumeModele struct {
		ID       string   `json:"id"`
		Nom      string   `json:"name"`
		Type     string   `json:"kind"`
		Groupes  int      `json:"groups"`
		Champs   []string `json:"placeholders"`
		Heures   string   `json:"hours_preset"`
		Licences int      `json:"licenses"`
		OUMotif  string   `json:"ou_rdn_pattern"`
	}
	resumes := make([]resumeModele, 0, len(modeles))
	for _, modele := range modeles {
		resumes = append(resumes, resumeModele{
			ID:       modele.ID,
			Nom:      modele.Nom,
			Type:     modele.Type,
			Groupes:  len(modele.Groupes),
			Champs:   modele.Placeholders(),
			Heures:   modele.PrereglageHeure,
			Licences: len(modele.Licences),
			OUMotif:  modele.MotifOU,
		})
	}

	if *jsonOut {
		return ecrireJSON(stdout, resumes)
	}
	for _, resume := range resumes {
		fmt.Fprintf(stdout, "%s\t%s\t%d group(s)\tOU pattern: %s\n",
			resume.ID, resume.Nom, resume.Groupes, resume.OUMotif)
	}
	return nil
}

func cmdGroupTemplatesShow(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("group-templates show", flag.ContinueOnError)
	id := fs.String("id", "", "identifier of the template (required)")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if *id == "" {
		return &codeSortie{code: 2, err: errors.New("the --id option is required")}
	}

	_, modeles, err := chargerModelesGT()
	if err != nil {
		return err
	}
	modele, ok := trouverModeleGT(modeles, *id)
	if !ok {
		return &codeSortie{code: 2, err: fmt.Errorf("unknown template %q", *id)}
	}
	if *jsonOut {
		return ecrireJSON(stdout, modele.ToDict())
	}
	fmt.Fprintf(stdout, "%s — %s (%s)\n", modele.ID, modele.Nom, modele.Type)
	fmt.Fprintf(stdout, "OU: %s\n", modele.MotifOU)
	for _, groupe := range modele.Groupes {
		fmt.Fprintf(stdout, "  group: %s (%s)\n", groupe.MotifNom, groupe.Portee)
	}
	fmt.Fprintf(stdout, "Fields: %s\n", strings.Join(modele.Placeholders(), ", "))
	return nil
}

func cmdGroupTemplatesValidate(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("group-templates validate", flag.ContinueOnError)
	id := fs.String("id", "", "identifier of the template (otherwise all)")
	var valeursFlag listeDrapeau
	fs.Var(&valeursFlag, "value", "pattern value champ=valeur (repeatable)")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	valeurs, err := analyserValeurs(valeursFlag)
	if err != nil {
		return &codeSortie{code: 2, err: err}
	}

	_, modeles, err := chargerModelesGT()
	if err != nil {
		return err
	}
	if *id != "" {
		modele, ok := trouverModeleGT(modeles, *id)
		if !ok {
			return &codeSortie{code: 2, err: fmt.Errorf("unknown template %q", *id)}
		}
		modeles = []grouptemplates.ModeleGroupe{modele}
	}

	type resultatValidation struct {
		ID      string   `json:"id"`
		Valide  bool     `json:"valid"`
		Erreurs []string `json:"errors"`
	}
	resultats := make([]resultatValidation, 0, len(modeles))
	valideGlobal := true
	for _, modele := range modeles {
		erreurs := append([]string{}, modele.Validate()...)
		erreurs = append(erreurs, grouptemplates.ValiderValeurs(modele, valeurs)...)
		if len(erreurs) > 0 {
			valideGlobal = false
		}
		resultats = append(resultats, resultatValidation{
			ID: modele.ID, Valide: len(erreurs) == 0, Erreurs: erreurs,
		})
	}

	var erreurSortie error
	if !valideGlobal {
		erreurSortie = errors.New("grouptemplates: at least one template is invalid")
	}

	if *jsonOut {
		if err := ecrireJSON(stdout, resultats); err != nil {
			return err
		}
		return erreurSortie
	}
	for _, resultat := range resultats {
		if resultat.Valide {
			fmt.Fprintf(stdout, "OK   %s\n", resultat.ID)
			continue
		}
		fmt.Fprintf(stdout, "FAILURE %s\n", resultat.ID)
		for _, erreur := range resultat.Erreurs {
			fmt.Fprintf(stdout, "  - %s\n", erreur)
		}
	}
	return erreurSortie
}

func cmdGroupTemplatesDuplicate(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("group-templates duplicate", flag.ContinueOnError)
	id := fs.String("id", "", "identifier of the source template (required)")
	nom := fs.String("name", "", "name of the copy")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if *id == "" {
		return &codeSortie{code: 2, err: errors.New("the --id option is required")}
	}

	dossier, modeles, err := chargerModelesGT()
	if err != nil {
		return err
	}
	source, ok := trouverModeleGT(modeles, *id)
	if !ok {
		return &codeSortie{code: 2, err: fmt.Errorf("unknown template %q", *id)}
	}
	clone := grouptemplates.DupliquerModele(modeles, source, *nom)
	modeles = append(modeles, clone)
	if _, err := grouptemplates.SauvegarderModeles(dossier, modeles); err != nil {
		return err
	}

	if *jsonOut {
		return ecrireJSON(stdout, map[string]any{"id": clone.ID, "name": clone.Nom})
	}
	fmt.Fprintf(stdout, "Copy created: %s (%s)\n", clone.ID, clone.Nom)
	return nil
}

func cmdGroupTemplatesRemove(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("group-templates remove", flag.ContinueOnError)
	id := fs.String("id", "", "identifier of the template (required)")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if *id == "" {
		return &codeSortie{code: 2, err: errors.New("the --id option is required")}
	}

	dossier, modeles, err := chargerModelesGT()
	if err != nil {
		return err
	}
	restants := make([]grouptemplates.ModeleGroupe, 0, len(modeles))
	for _, modele := range modeles {
		if modele.ID != *id {
			restants = append(restants, modele)
		}
	}
	if len(restants) == len(modeles) {
		return &codeSortie{code: 2, err: fmt.Errorf("unknown template %q", *id)}
	}
	if _, err := grouptemplates.SauvegarderModeles(dossier, restants); err != nil {
		return err
	}

	if *jsonOut {
		return ecrireJSON(stdout, map[string]any{"removed": *id, "remaining": len(restants)})
	}
	fmt.Fprintf(stdout, "Template deleted: %s (%d left)\n", *id, len(restants))
	return nil
}

func cmdGroupTemplatesExport(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("group-templates export", flag.ContinueOnError)
	id := fs.String("id", "", "identifier of the template (required)")
	fichier := fs.String("file", "", "destination file (required)")
	format := fs.String("format", "json", "json or xml")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if *id == "" || *fichier == "" {
		return &codeSortie{code: 2, err: errors.New("the --id and --file options are required")}
	}

	_, modeles, err := chargerModelesGT()
	if err != nil {
		return err
	}
	modele, ok := trouverModeleGT(modeles, *id)
	if !ok {
		return &codeSortie{code: 2, err: fmt.Errorf("unknown template %q", *id)}
	}

	var chemin string
	switch *format {
	case "json":
		chemin, err = grouptemplates.ExporterModele(modele, *fichier)
	case "xml":
		chemin, err = grouptemplates.ExporterModeleXML(modele, *fichier)
	default:
		return &codeSortie{code: 2, err: fmt.Errorf("unknown format %q (expected: json | xml)", *format)}
	}
	if err != nil {
		return err
	}

	if *jsonOut {
		return ecrireJSON(stdout, map[string]any{"id": modele.ID, "file": chemin, "format": *format})
	}
	fmt.Fprintf(stdout, "Template exported: %s (%s)\n", chemin, *format)
	return nil
}

func cmdGroupTemplatesImport(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("group-templates import", flag.ContinueOnError)
	fichier := fs.String("file", "", "source file (required)")
	format := fs.String("format", "auto", "auto, json or xml")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if *fichier == "" {
		return &codeSortie{code: 2, err: errors.New("the --file option is required")}
	}

	charger := func() (grouptemplates.ModeleGroupe, error) {
		switch *format {
		case "json":
			return grouptemplates.ImporterModele(*fichier)
		case "xml":
			return grouptemplates.ImporterModeleXML(*fichier)
		default:
			modele, err := grouptemplates.ImporterModele(*fichier)
			if err == nil {
				return modele, nil
			}
			return grouptemplates.ImporterModeleXML(*fichier)
		}
	}
	modele, err := charger()
	if err != nil {
		return err
	}

	dossier, modeles, err := chargerModelesGT()
	if err != nil {
		return err
	}
	remplace := false
	remplaces := make([]grouptemplates.ModeleGroupe, 0, len(modeles)+1)
	for _, existant := range modeles {
		if existant.ID == modele.ID {
			remplace = true
			remplaces = append(remplaces, modele)
			continue
		}
		remplaces = append(remplaces, existant)
	}
	if !remplace {
		remplaces = append(remplaces, modele)
	}
	if _, err := grouptemplates.SauvegarderModeles(dossier, remplaces); err != nil {
		return err
	}

	if *jsonOut {
		return ecrireJSON(stdout, map[string]any{
			"id": modele.ID, "name": modele.Nom, "replaced": remplace,
		})
	}
	if remplace {
		fmt.Fprintf(stdout, "Template replaced: %s (%s)\n", modele.ID, modele.Nom)
	} else {
		fmt.Fprintf(stdout, "Template imported: %s (%s)\n", modele.ID, modele.Nom)
	}
	return nil
}

func cmdGroupTemplatesBuiltins(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("group-templates builtins", flag.ContinueOnError)
	force := fs.Bool("force", false, "replaces the file with the built-in templates")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	modeles := grouptemplates.ModelesIntegres()
	var chemin string
	if *force {
		dossier, err := config.ConfigDir()
		if err != nil {
			return err
		}
		chemin, err = grouptemplates.SauvegarderModeles(dossier, modeles)
		if err != nil {
			return err
		}
	}

	if *jsonOut {
		ids := make([]string, 0, len(modeles))
		for _, modele := range modeles {
			ids = append(ids, modele.ID)
		}
		return ecrireJSON(stdout, map[string]any{"ids": ids, "written": chemin})
	}
	for _, modele := range modeles {
		fmt.Fprintf(stdout, "%s\t%s\n", modele.ID, modele.Nom)
	}
	if chemin != "" {
		fmt.Fprintf(stdout, "Built-in templates written: %s\n", chemin)
	}
	return nil
}

// annuairePlan simulates an empty directory: nothing exists and nothing is written.
type annuairePlan struct {
	creationsOU     []string
	creationsGroupe []string
}

func (a *annuairePlan) ListerOUEnfants(context.Context, string) ([]string, error) {
	return nil, nil
}

func (a *annuairePlan) CreerOU(_ context.Context, parentDN, rdn string) error {
	a.creationsOU = append(a.creationsOU, "ou="+rdn+","+parentDN)
	return nil
}

func (a *annuairePlan) ListerGroupes(context.Context, string) ([]grouptemplates.GroupeExistant, error) {
	return nil, nil
}

func (a *annuairePlan) CreerGroupe(_ context.Context, dn, _, _ string) error {
	a.creationsGroupe = append(a.creationsGroupe, dn)
	return nil
}

func cmdGroupTemplatesPlan(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("group-templates plan", flag.ContinueOnError)
	id := fs.String("id", "", "identifier of the template (required)")
	parent := fs.String("parent-dn", "", "parent OU (required)")
	artefacts := fs.String("artifacts", "", "directory where the artifacts are generated")
	domaine := fs.String("domain", "", "domain used as a prefix in the ACEs")
	scope := fs.Bool("scope", false, "apply the profile and the home folder to the accounts created in this OU")
	homeGlobal := fs.Bool("home-global", false, "replace the global configuration of the home folders")
	var valeursFlag listeDrapeau
	fs.Var(&valeursFlag, "value", "pattern value champ=valeur (repeatable)")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if *id == "" || *parent == "" {
		return &codeSortie{code: 2, err: errors.New("the --id and --parent-dn options are required")}
	}

	valeurs, err := analyserValeurs(valeursFlag)
	if err != nil {
		return &codeSortie{code: 2, err: err}
	}
	_, modeles, err := chargerModelesGT()
	if err != nil {
		return err
	}
	modele, ok := trouverModeleGT(modeles, *id)
	if !ok {
		return &codeSortie{code: 2, err: fmt.Errorf("unknown template %q", *id)}
	}

	opts := grouptemplates.OptionsInstantiation{
		OUParente:          parent,
		DossierArtefacts:   *artefacts,
		SansScope:          !*scope,
		DossierPersoGlobal: *homeGlobal,
		Domaine:            *domaine,
	}
	resultat, err := grouptemplates.Instancier(context.Background(), &annuairePlan{}, modele, valeurs, opts)
	if err != nil {
		return err
	}

	if *jsonOut {
		donnees := resultat.ToDict()
		donnees["resume"] = resultat.Resume()
		return ecrireJSON(stdout, donnees)
	}
	fmt.Fprintln(stdout, resultat.Resume())
	for _, artefact := range resultat.Artefacts {
		fmt.Fprintf(stdout, "Artifact: %s\n", artefact)
	}
	return nil
}
