package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/estemobs/EduSync-AD/internal/assistant"
	"github.com/estemobs/EduSync-AD/internal/audit"
	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/estemobs/EduSync-AD/internal/multisite"
)

// cmdAssistant handles the AI assistant of M29: anomalies, end-of-year
// cleanup, smart identifier, security and log analysis.
func cmdAssistant(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return &codeSortie{code: 2, err: errors.New(
			"missing subcommand: anomalies, cleanup, smart-id, security or journal")}
	}
	switch args[0] {
	case "anomalies":
		return cmdAssistantAnomalies(args[1:], stdout)
	case "cleanup":
		return cmdAssistantCleanup(args[1:], stdout)
	case "smart-id":
		return cmdAssistantSmartID(args[1:], stdout)
	case "security":
		return cmdAssistantSecurity(args[1:], stdout)
	case "journal":
		return cmdAssistantJournal(args[1:], stdout)
	default:
		return &codeSortie{code: 2, err: fmt.Errorf("unknown subcommand %q", args[0])}
	}
}

// optionsInventaire adds the common AD collection options (same options
// as "portal approve": site, encrypted file, LDAPS).
func optionsInventaire(fs *flag.FlagSet) (fichierSites, cleSites, site *string, ldaps, jsonOut *bool) {
	fichierSites = fs.String("sites-file", "", "path of domaines.json (default: shared)")
	cleSites = fs.String("sites-key", "", "path of the sites key (default: shared)")
	site = fs.String("site", "", "identifier of the saved site (default: the first one)")
	ldaps = fs.Bool("ldaps", true, "LDAPS connection (port 636)")
	jsonOut = fs.Bool("json", false, "JSON output")
	return
}

// collecterInventaire builds a pool from a saved site then collects
// the inventory of the directory.
func collecterInventaire(site, fichierSites, cleSites string, ldaps bool) (assistant.Inventaire, error) {
	profils, err := multisite.ChargerSites(fichierSites, cleSites)
	if err != nil {
		return assistant.Inventaire{}, &codeSortie{code: 1, err: err}
	}
	var profil *multisite.ProfilDomaine
	if site != "" {
		profil = multisite.TrouverProfil(profils, site)
	} else if len(profils) > 0 {
		profil = &profils[0]
	}
	if profil == nil {
		return assistant.Inventaire{}, &codeSortie{code: 2, err: errors.New(
			"no saved site: use --site or 'multisite add'")}
	}

	pool, err := poolDepuisProfil(*profil, ldaps)
	if err != nil {
		return assistant.Inventaire{}, err
	}
	defer func() { _ = pool.Close() }()

	ctx, annuler := context.WithTimeout(context.Background(), 20*time.Second)
	defer annuler()

	inventaire, err := assistant.NouveauCollecteurAD(pool).Collecter(ctx, "")
	if err != nil {
		return assistant.Inventaire{}, &codeSortie{code: 1, err: err}
	}
	return inventaire, nil
}

// cmdAssistantAnomalies detects the anomalies in the directory of a site.
func cmdAssistantAnomalies(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("assistant anomalies", flag.ContinueOnError)
	fichierSites, cleSites, site, ldaps, jsonOut := optionsInventaire(fs)
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	inventaire, err := collecterInventaire(*site, *fichierSites, *cleSites, *ldaps)
	if err != nil {
		return err
	}
	anomalies := assistant.DetecterAnomalies(inventaire, assistant.OptionsAnomaliesToutes())
	if *jsonOut {
		return ecrireJSON(stdout, map[string]any{
			"anomalies": anomalies,
			"total":     len(anomalies),
		})
	}
	if len(anomalies) == 0 {
		fmt.Fprintln(stdout, "No anomaly detected.")
		return nil
	}
	for _, anomalie := range anomalies {
		fmt.Fprintf(stdout, "[%s] %s (%s)\n", anomalie.Gravite, anomalie.Message, anomalie.Type)
		for _, objet := range anomalie.Objets {
			fmt.Fprintf(stdout, "  - %s\n", objet)
		}
	}
	return nil
}

// cmdAssistantCleanup suggests the end-of-year cleanup.
func cmdAssistantCleanup(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("assistant cleanup", flag.ContinueOnError)
	fichierSites, cleSites, site, ldaps, jsonOut := optionsInventaire(fs)
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	inventaire, err := collecterInventaire(*site, *fichierSites, *cleSites, *ldaps)
	if err != nil {
		return err
	}
	suggestions := assistant.SuggererNettoyage(inventaire, assistant.OptionsNettoyageToutes())
	if *jsonOut {
		return ecrireJSON(stdout, map[string]any{
			"suggestions": suggestions,
			"total":       len(suggestions),
		})
	}
	if len(suggestions) == 0 {
		fmt.Fprintln(stdout, "No cleanup suggested.")
		return nil
	}
	for _, suggestion := range suggestions {
		fmt.Fprintf(stdout, "%-20s %s (%s)\n", suggestion.Action, suggestion.Message, suggestion.Type)
	}
	return nil
}

// cmdAssistantSmartID generates a unique identifier following the naming rules.
func cmdAssistantSmartID(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("assistant smart-id", flag.ContinueOnError)
	prenom := fs.String("prenom", "", "first name of the user (required)")
	nom := fs.String("nom", "", "last name of the user (required)")
	format := fs.String("format", "", "identifier format (default: configured format)")
	existants := fs.String("existing", "", "identifiers already taken, comma-separated")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if strings.TrimSpace(*prenom) == "" || strings.TrimSpace(*nom) == "" {
		return &codeSortie{code: 2, err: errors.New("the --prenom and --nom options are required")}
	}

	cfg := config.DefaultAppConfig()
	if chargee, err := config.Load(""); err == nil {
		cfg = chargee
	}

	pris := map[string]bool{}
	for _, identifiant := range strings.Split(*existants, ",") {
		if identifiant = strings.TrimSpace(identifiant); identifiant != "" {
			pris[strings.ToLower(identifiant)] = true
		}
	}

	identifiant, doublon, err := assistant.GenererIdentifiantIntelligent(
		cfg, *prenom, *nom, *format, pris)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	if *jsonOut {
		return ecrireJSON(stdout, map[string]any{
			"identifiant": identifiant,
			"doublon":     doublon,
			"format":      formatEffectif(cfg, *format),
		})
	}
	fmt.Fprintf(stdout, "%s\n", identifiant)
	if doublon {
		fmt.Fprintln(stdout, "(duplicate resolved)")
	}
	return nil
}

// formatEffectif returns the format used (useful in the JSON output).
func formatEffectif(cfg config.AppConfig, format string) string {
	if strings.TrimSpace(format) != "" {
		return strings.TrimSpace(format)
	}
	return cfg.IdentifiantFormatEleve
}

// cmdAssistantSecurity produces a security analysis.
func cmdAssistantSecurity(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("assistant security", flag.ContinueOnError)
	role := fs.String("role", "", "role of the operator (super_admin, admin_site, …)")
	porteesVides := fs.Bool("portees-vides", false, "a delegation defines no scope")
	comptesTotal := fs.Int("comptes-total", 0, "number of accounts in the directory")
	comptesDesactives := fs.Int("comptes-desactives", 0, "number of disabled accounts")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	cfg := config.DefaultAppConfig()
	if chargee, err := config.Load(""); err == nil {
		cfg = chargee
	}

	rapport := assistant.AnalyserSecurite(cfg, assistant.ContexteSecurite{
		Role:              *role,
		PorteesVides:      *porteesVides,
		ComptesTotal:      *comptesTotal,
		ComptesDesactives: *comptesDesactives,
	})
	if *jsonOut {
		return ecrireJSON(stdout, rapport)
	}
	fmt.Fprintf(stdout, "Security score: %d/100\n", rapport.Score)
	if len(rapport.Recommandations) == 0 {
		fmt.Fprintln(stdout, "No recommendation.")
		return nil
	}
	for _, recommandation := range rapport.Recommandations {
		fmt.Fprintf(stdout, "[%s] %s (%s)\n", recommandation.Niveau, recommandation.Message, recommandation.Type)
	}
	return nil
}

// cmdAssistantJournal analyses the action log.
func cmdAssistantJournal(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("assistant journal", flag.ContinueOnError)
	fichier := fs.String("journal", "", "path of the log (default: shared)")
	limite := fs.Int("limit", 500, "maximum number of entries analysed")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	chemin := *fichier
	if chemin == "" {
		var err error
		if chemin, err = audit.DefaultPath(); err != nil {
			return &codeSortie{code: 1, err: err}
		}
	}
	journal, err := audit.Open(chemin)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	defer func() { _ = journal.Close() }()

	entrees, err := journal.List(audit.Filter{Limit: *limite})
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}

	rapport := assistant.AnalyserJournal(entrees)
	if *jsonOut {
		return ecrireJSON(stdout, rapport)
	}
	fmt.Fprintf(stdout, "Log: %d entries · %d simulations · %d failures · %d out of hours\n",
		rapport.Total, rapport.Simulations, rapport.Echecs, rapport.HorsHoraires)
	for _, recommandation := range rapport.Recommandations {
		fmt.Fprintf(stdout, "[%s] %s\n", recommandation.Niveau, recommandation.Message)
	}
	return nil
}
