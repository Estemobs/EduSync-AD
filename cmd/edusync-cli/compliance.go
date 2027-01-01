package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/estemobs/EduSync-AD/internal/assistant"
	"github.com/estemobs/EduSync-AD/internal/audit"
	"github.com/estemobs/EduSync-AD/internal/compliance"
	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/estemobs/EduSync-AD/internal/crypto"
	"github.com/estemobs/EduSync-AD/internal/multisite"
	"github.com/estemobs/EduSync-AD/internal/portal"
	"github.com/estemobs/EduSync-AD/internal/vault"
)

// cmdCompliance handles the M30 module "Compliance & security": admin MFA,
// single session, password granularity, signature of the exports and
// GDPR report.
func cmdCompliance(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return &codeSortie{code: 2, err: errors.New(
			"missing subcommand: mfa, secret, session, pso, sign, verify or rgpd")}
	}
	switch args[0] {
	case "mfa":
		return cmdComplianceMFA(args[1:], stdout)
	case "secret":
		return cmdComplianceSecret(args[1:], stdout)
	case "session":
		return cmdComplianceSession(args[1:], stdout)
	case "pso":
		return cmdCompliancePSO(args[1:], stdout)
	case "sign":
		return cmdComplianceSign(args[1:], stdout)
	case "verify":
		return cmdComplianceVerify(args[1:], stdout)
	case "rgpd":
		return cmdComplianceRGPD(args[1:], stdout, stderr)
	default:
		return &codeSortie{code: 2, err: fmt.Errorf("unknown subcommand %q", args[0])}
	}
}

// chargerConfigConformite reads `conformite.json` (default path if empty).
func chargerConfigConformite(chemin string) compliance.Config {
	return compliance.ChargerConfig(chemin)
}

// cmdComplianceMFA checks that the two-factor authentication configuration is
// complete.
func cmdComplianceMFA(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("compliance mfa", flag.ContinueOnError)
	fichier := fs.String("config", "", "path of conformite.json (default: shared)")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	cfg := chargerConfigConformite(*fichier)
	rapport := compliance.VerifierMFAAdmin(cfg)

	if *jsonOut {
		return ecrireJSON(stdout, map[string]any{
			"mfa_status":      rapport.Statut,
			"details":         rapport.Details,
			"recommandations": rapport.Recommandations,
		})
	}
	fmt.Fprintf(stdout, "MFA status: %s\n", rapport.Statut)
	for _, detail := range rapport.Details {
		fmt.Fprintf(stdout, "  - %s\n", detail)
	}
	for _, recommandation := range rapport.Recommandations {
		fmt.Fprintf(stdout, "  → %s\n", recommandation)
	}
	return nil
}

// cmdComplianceSecret generates a TOTP secret and backup codes. Only the
// hashes of the backup codes are displayed in addition to the clear-text codes:
// the operator must keep them offline, they are never displayed again.
func cmdComplianceSecret(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("compliance secret", flag.ContinueOnError)
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	secret, err := compliance.GenererSecretTOTP()
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	codes, empreintes, err := compliance.GenererCodesSecours()
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}

	if *jsonOut {
		return ecrireJSON(stdout, map[string]any{
			"methode":          compliance.MethodeTOTP,
			"mfa_secret":       secret,
			"codes_secours":    codes,
			"codes_empreintes": empreintes,
		})
	}
	fmt.Fprintf(stdout, "TOTP secret      : %s\n", secret)
	fmt.Fprintln(stdout, "Backup codes:")
	for _, code := range codes {
		fmt.Fprintf(stdout, "  %s\n", code)
	}
	fmt.Fprintln(stdout, "Keep these codes offline: they will not be displayed again.")
	return nil
}

// cmdComplianceSession checks the single-session policy from the
// action log (distinct sessions per operator).
func cmdComplianceSession(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("compliance session", flag.ContinueOnError)
	fichier := fs.String("config", "", "path of conformite.json (default: shared)")
	journal := fs.String("journal", "", "path of the log (default: shared)")
	limite := fs.Int("limit", 500, "maximum number of entries analysed")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	cfg := chargerConfigConformite(*fichier)

	cheminJournal := *journal
	if cheminJournal == "" {
		var err error
		if cheminJournal, err = audit.DefaultPath(); err != nil {
			return &codeSortie{code: 1, err: err}
		}
	}
	journalOuvert, err := audit.Open(cheminJournal)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	defer func() { _ = journalOuvert.Close() }()

	entrees, err := journalOuvert.List(audit.Filter{Limit: *limite})
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}

	// One entry per session: the distinct sessions of each operator.
	vues := map[string]bool{}
	sessions := []compliance.Session{}
	for _, entree := range entrees {
		if entree.SessionID == "" {
			continue
		}
		cle := strings.ToLower(entree.Utilisateur + "@" + entree.Domaine + "#" + entree.SessionID)
		if vues[cle] {
			continue
		}
		vues[cle] = true
		sessions = append(sessions, compliance.Session{
			Operateur: entree.Utilisateur, Domaine: entree.Domaine,
			SessionID: entree.SessionID, Debut: entree.Timestamp,
		})
	}

	rapport := compliance.VerifierSessionUnique(cfg, sessions)
	if *jsonOut {
		return ecrireJSON(stdout, rapport)
	}
	fmt.Fprintf(stdout, "Status: %s (%d sessions)\n", rapport.Statut, rapport.SessionsActives)
	for _, doublon := range rapport.Doublons {
		fmt.Fprintf(stdout, "  - %s\n", doublon)
	}
	for _, recommandation := range rapport.Recommandations {
		fmt.Fprintf(stdout, "  → %s\n", recommandation)
	}
	return nil
}

// cmdCompliancePSO analyses the granularity of the password policies and
// generates the PowerShell publication script.
func cmdCompliancePSO(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("compliance pso", flag.ContinueOnError)
	fichierConfig := fs.String("config", "", "path of config.json (default: shared)")
	script := fs.String("script", "", "path where the PowerShell script is written")
	baseDN := fs.String("base-dn", "", "base DN of the domain (comment of the script)")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	cfg, err := config.Load(*fichierConfig)
	if err != nil {
		cfg = config.DefaultAppConfig()
	}
	analyse := compliance.AnalyserGranulariteMDP(cfg)

	cheminScript := ""
	if *script != "" {
		contenu := compliance.ScriptPSO(analyse, *baseDN)
		if err := os.WriteFile(*script, []byte(contenu), 0o600); err != nil {
			return &codeSortie{code: 1, err: fmt.Errorf("writing the script: %w", err)}
		}
		cheminScript = *script
	}

	if *jsonOut {
		return ecrireJSON(stdout, map[string]any{
			"politiques":       analyse.Politiques,
			"differences":      analyse.Differences,
			"recommandations":  analyse.Recommandations,
			"score_conformite": analyse.Score,
			"script":           cheminScript,
		})
	}
	fmt.Fprintf(stdout, "Compliance score: %d/100\n", analyse.Score)
	for _, politique := range analyse.Politiques {
		fmt.Fprintf(stdout, "  %s (%s): %d characters\n",
			politique.Nom, strings.Join(politique.Profils, ", "), politique.Longueur)
	}
	for _, difference := range analyse.Differences {
		fmt.Fprintf(stdout, "  gap: %s\n", difference)
	}
	for _, recommandation := range analyse.Recommandations {
		fmt.Fprintf(stdout, "  → %s\n", recommandation)
	}
	if cheminScript != "" {
		fmt.Fprintf(stdout, "Script written: %s\n", cheminScript)
	}
	return nil
}

// cmdComplianceSign signs a JSON export with the local AES key.
func cmdComplianceSign(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("compliance sign", flag.ContinueOnError)
	fichier := fs.String("fichier", "", "JSON file to sign (required)")
	clePath := fs.String("cle", "", "path of secret.key (default: shared)")
	sortie := fs.String("sortie", "", "file where the signature is written (default: standard output)")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if strings.TrimSpace(*fichier) == "" {
		return &codeSortie{code: 2, err: errors.New("the --fichier option is required")}
	}

	cheminCle, err := cheminCle(*clePath)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	cle, err := crypto.LoadOrCreateKey(cheminCle)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}

	donnees, err := lireJSONFichier(*fichier)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	signature, err := compliance.SignerExport(donnees, cle, time.Now())
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}

	if *sortie != "" {
		contenu, err := json.MarshalIndent(signature, "", "  ")
		if err != nil {
			return &codeSortie{code: 1, err: err}
		}
		if err := os.WriteFile(*sortie, contenu, 0o600); err != nil {
			return &codeSortie{code: 1, err: fmt.Errorf("writing the signature: %w", err)}
		}
	}
	if *jsonOut || *sortie != "" {
		return ecrireJSON(stdout, signature)
	}
	fmt.Fprintf(stdout, "signature %s\ntimestamp %s\ndata_hash %s\n",
		signature.Signature, signature.Horodatage, signature.DataHash)
	return nil
}

// cmdComplianceVerify checks the signature of a JSON export.
func cmdComplianceVerify(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("compliance verify", flag.ContinueOnError)
	fichier := fs.String("fichier", "", "signed JSON file (required)")
	signaturePath := fs.String("signature", "", "signature file (required)")
	clePath := fs.String("cle", "", "path of secret.key (default: shared)")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if strings.TrimSpace(*fichier) == "" || strings.TrimSpace(*signaturePath) == "" {
		return &codeSortie{code: 2, err: errors.New("the --fichier and --signature options are required")}
	}

	cheminCle, err := cheminCle(*clePath)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	cle, err := crypto.LoadOrCreateKey(cheminCle)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}

	donnees, err := lireJSONFichier(*fichier)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	brutSignature, err := os.ReadFile(*signaturePath)
	if err != nil {
		return &codeSortie{code: 1, err: fmt.Errorf("reading the signature: %w", err)}
	}
	var signature compliance.SignatureExport
	if err := json.Unmarshal(brutSignature, &signature); err != nil {
		return &codeSortie{code: 1, err: fmt.Errorf("unreadable signature: %w", err)}
	}

	if err := compliance.VerifierExport(donnees, signature, cle); err != nil {
		if *jsonOut {
			_ = ecrireJSON(stdout, map[string]any{"valide": false, "erreur": err.Error()})
			return &codeSortie{code: 3, err: err}
		}
		return &codeSortie{code: 3, err: err}
	}
	if *jsonOut {
		return ecrireJSON(stdout, map[string]any{"valide": true, "horodatage": signature.Horodatage})
	}
	fmt.Fprintf(stdout, "Valid signature (timestamp %s)\n", signature.Horodatage)
	return nil
}

// cmdComplianceRGPD generates the GDPR report from the log, the portal, the
// vault and, if a site is saved, the directory.
func cmdComplianceRGPD(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("compliance rgpd", flag.ContinueOnError)
	fichierSites := fs.String("sites-file", "", "path of domaines.json (default: shared)")
	cleSites := fs.String("sites-key", "", "path of the sites key (default: shared)")
	site := fs.String("site", "", "identifier of the saved site (default: the first one)")
	ldaps := fs.Bool("ldaps", true, "LDAPS connection (port 636)")
	journal := fs.String("journal", "", "path of the log (default: shared)")
	basePortail := fs.String("portail", "", "path of portail.db (default: shared)")
	fichierConfig := fs.String("config", "", "path of conformite.json (default: shared)")
	personne := fs.String("personne", "", "identifier to search for (right to erasure)")
	conservation := fs.Int("conservation", 0, "retention period in days (0 = configured)")
	csv := fs.String("csv", "", "writes the report as CSV to this path")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	cfgConformite := chargerConfigConformite(*fichierConfig)
	if *conservation <= 0 {
		*conservation = cfgConformite.ConservationJours
	}

	sources := compliance.SourcesRGPD{}

	// Directory accounts: the collection is optional (the directory may
	// be unreachable) but its failure is reported.
	profils, err := multisite.ChargerSites(*fichierSites, *cleSites)
	if err == nil && len(profils) > 0 {
		profil := multisite.TrouverProfil(profils, *site)
		if profil == nil {
			profil = &profils[0]
		}
		if inventaire, errAd := collecterComptesRGPD(*profil, *ldaps); errAd != nil {
			fmt.Fprintf(stderr, "warning: directory not collected (%v)\n", errAd)
		} else {
			sources.Comptes = inventaire
		}
	}

	// Action log.
	cheminJournal := strings.TrimSpace(*journal)
	if cheminJournal == "" {
		cheminJournal, err = audit.DefaultPath()
	}
	if err == nil && cheminJournal != "" {
		journalOuvert, errOuverture := audit.Open(cheminJournal)
		if errOuverture == nil {
			if entrees, errListe := journalOuvert.List(audit.Filter{Limit: 5000}); errListe == nil {
				sources.Entrees = entrees
			}
			_ = journalOuvert.Close()
		}
	}

	// Pre-registrations of the portal.
	cheminPortail := strings.TrimSpace(*basePortail)
	if cheminPortail == "" {
		cheminPortail, err = portal.CheminBaseDefaut()
	}
	if err == nil && cheminPortail != "" {
		magasin, errOuverture := portal.OuvrirStore(cheminPortail)
		if errOuverture == nil {
			if demandes, errListe := magasin.ListerDemandes(""); errListe == nil {
				sources.Demandes = demandes
			}
			_ = magasin.Fermer()
		}
	}

	// Secrets of the local vault.
	if cheminCoffre, errCoffre := vault.CheminParDefaut(); errCoffre == nil {
		if _, errStat := os.Stat(cheminCoffre); errStat == nil {
			cheminCle, errCle := vault.CheminCleParDefaut()
			if errCle == nil {
				if coffre, errOuverture := vault.New(cheminCoffre, cheminCle); errOuverture == nil {
					if sams, errListe := coffre.Liste(); errListe == nil {
						sources.Secrets = sams
					}
					_ = coffre.Close()
				}
			}
		}
	}

	options := compliance.OptionsRGPD{
		Personne:          *personne,
		ConservationJours: *conservation,
	}
	rapport := compliance.GenererRapportRGPD(sources, options, time.Now())

	if *csv != "" {
		ecrit, err := compliance.ExporterRapportRGPDCSV(rapport, *csv)
		if err != nil {
			return &codeSortie{code: 1, err: err}
		}
		if !*jsonOut {
			fmt.Fprintf(stdout, "GDPR report written: %s\n", ecrit)
		}
	}
	if *jsonOut {
		return ecrireJSON(stdout, rapport)
	}
	if *csv != "" {
		return nil
	}

	fmt.Fprintf(stdout, "GDPR report — %s\n", rapport.GenerationDate)
	fmt.Fprintf(stdout, "  accounts: %d (%d active, %d disabled, %d old)\n",
		rapport.Inventaire.TotalComptes, rapport.Inventaire.ComptesActifs,
		rapport.Inventaire.ComptesDesactives, rapport.Inventaire.ComptesAnciens)
	fmt.Fprintf(stdout, "  log: %d entries (%d simulated, %d old)\n",
		rapport.Inventaire.EntreesJournal, rapport.Inventaire.EntreesSimulation,
		rapport.Inventaire.EntreesAnciennes)
	fmt.Fprintf(stdout, "  portal: %d requests · vault: %d secrets\n",
		rapport.Inventaire.DemandesPortail, rapport.Inventaire.SecretsCoffre)
	if *personne != "" {
		fmt.Fprintf(stdout, "  right to erasure (%s): %d reference(s)\n", *personne, len(rapport.DroitOubli))
	}
	for _, recommandation := range rapport.Recommandations {
		fmt.Fprintf(stdout, "  [%s] %s\n", recommandation.Niveau, recommandation.Message)
	}
	return nil
}

// collecterComptesRGPD collects the accounts of a site by projecting the inventory
// of the assistant onto the fields expected by the GDPR report.
func collecterComptesRGPD(profil multisite.ProfilDomaine, ldaps bool) ([]compliance.CompteRGPD, error) {
	pool, err := poolDepuisProfil(profil, ldaps)
	if err != nil {
		return nil, err
	}
	defer func() { _ = pool.Close() }()

	ctx, annuler := context.WithTimeout(context.Background(), 30*time.Second)
	defer annuler()

	inventaire, err := assistant.NouveauCollecteurAD(pool).Collecter(ctx, "")
	if err != nil {
		return nil, err
	}
	comptes := make([]compliance.CompteRGPD, 0, len(inventaire.Comptes))
	for _, compte := range inventaire.Comptes {
		comptes = append(comptes, compliance.CompteRGPD{
			Identifiant: compte.Identifiant,
			NomComplet:  compte.NomComplet,
			Mail:        compte.Mail,
			OU:          compte.OU,
			Actif:       compte.Actif,
			CreeLe:      compte.CreeLeISO(),
		})
	}
	return comptes, nil
}

// cheminCle returns the effective path of secret.key.
func cheminCle(chemin string) (string, error) {
	if strings.TrimSpace(chemin) != "" {
		return chemin, nil
	}
	return compliance.CheminCleDefaut()
}

// lireJSONFichier reads a JSON file and returns its decoded content.
func lireJSONFichier(chemin string) (any, error) {
	donnees, err := os.ReadFile(chemin)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", chemin, err)
	}
	var valeur any
	if err := json.Unmarshal(donnees, &valeur); err != nil {
		return nil, fmt.Errorf("unreadable JSON in %s: %w", chemin, err)
	}
	return valeur, nil
}
