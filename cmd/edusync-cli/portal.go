package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/estemobs/EduSync-AD/internal/ad"
	"github.com/estemobs/EduSync-AD/internal/audit"
	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/estemobs/EduSync-AD/internal/mailer"
	"github.com/estemobs/EduSync-AD/internal/multisite"
	"github.com/estemobs/EduSync-AD/internal/portal"
)

// cmdPortal handles the self-service portal (M27): settings, queue of account
// creation requests and approval.
//
// The query commands (config, requests, status, refuse) are
// entirely offline: they only open the files of the portal. Only
// "approve" connects to the directory, through a saved site (M25).
func cmdPortal(args []string, stdout, _ io.Writer) error {
	if len(args) == 0 {
		return &codeSortie{code: 2, err: errors.New(
			"missing subcommand: config, requests, status, refuse or approve")}
	}
	switch args[0] {
	case "config":
		return cmdPortalConfig(args[1:], stdout)
	case "requests":
		return cmdPortalRequests(args[1:], stdout)
	case "status":
		return cmdPortalStatus(args[1:], stdout)
	case "refuse":
		return cmdPortalRefuse(args[1:], stdout)
	case "approve":
		return cmdPortalApprove(args[1:], stdout)
	default:
		return &codeSortie{code: 2, err: fmt.Errorf("unknown subcommand %q", args[0])}
	}
}

// optionsPortail declares the two paths of the portal (settings and database).
func optionsPortail(fs *flag.FlagSet) (*string, *string) {
	fichier := fs.String("file", "", "path of portail.json (default: shared)")
	base := fs.String("db", "", "path of portail.db (default: shared)")
	return fichier, base
}

// cheminConfigPortail returns the effective path of the settings file.
func cheminConfigPortail(chemin string) string {
	if chemin != "" {
		return chemin
	}
	defaut, err := portal.CheminConfigDefaut()
	if err != nil {
		return ""
	}
	return defaut
}

// ouvrirStorePortail opens the portal database (closed by the caller).
func ouvrirStorePortail(chemin string) (*portal.Store, error) {
	store, err := portal.OuvrirStore(chemin)
	if err != nil {
		return nil, &codeSortie{code: 1, err: err}
	}
	return store, nil
}

// nouveauServicePortail assembles a portal service (optional directory:
// the offline commands pass nil).
func nouveauServicePortail(cfg portal.Config, annuaire portal.Annuaire,
	store *portal.Store, domaine string) (*portal.Service, error) {

	appConfig, err := config.Load("")
	if err != nil {
		return nil, &codeSortie{code: 1, err: err}
	}
	journal, err := audit.DefaultPath()
	if err != nil {
		return nil, &codeSortie{code: 1, err: err}
	}
	service := portal.NouveauService(cfg, appConfig, annuaire, store, domaine, journal)
	// The portal reuses the common SMTP configuration (like core/mailer.py).
	service.SMTP = mailer.ChargerConfig("", "")
	return service, nil
}

// cmdPortalConfig displays and/or saves the settings of the portal.
func cmdPortalConfig(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("portal config", flag.ContinueOnError)
	fichier, _ := optionsPortail(fs)
	save := fs.Bool("save", false, "save the changes")
	reset := fs.Bool("reset", false, "start again from the default settings")
	actif := fs.Bool("actif", false, "automatic start of the server")
	hote := fs.String("host", "", "listening interface (e.g. 0.0.0.0)")
	port := fs.Int("port", 0, "listening port")
	codeMinutes := fs.Int("code-minutes", 0, "validity period of the codes (minutes)")
	tentatives := fs.Int("tentatives-max", 0, "maximum attempts per code")
	envois := fs.Int("envois-max", 0, "maximum sendings per identifier")
	politique := fs.String("politique", "", "password policy (eleve | personnel)")
	ouAccueil := fs.String("ou-accueil", "", "OU where the accounts are created (DN)")
	notification := fs.Bool("notification-mail", false, "send the credentials to the requester")
	titre := fs.String("titre", "", "title displayed to the users")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	cfg := portal.ChargerConfig(*fichier)
	if *reset {
		cfg = portal.ConfigDefaut()
	}
	visites := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { visites[f.Name] = true })
	if visites["actif"] {
		cfg.Actif = *actif
	}
	if visites["host"] {
		cfg.Hote = strings.TrimSpace(*hote)
	}
	if visites["port"] {
		cfg.Port = *port
	}
	if visites["code-minutes"] {
		cfg.CodeMinutes = *codeMinutes
	}
	if visites["tentatives-max"] {
		cfg.TentativesMax = *tentatives
	}
	if visites["envois-max"] {
		cfg.EnvoisMax = *envois
	}
	if visites["politique"] {
		cfg.Politique = strings.ToLower(strings.TrimSpace(*politique))
	}
	if visites["ou-accueil"] {
		cfg.OUAccueil = strings.TrimSpace(*ouAccueil)
	}
	if visites["notification-mail"] {
		cfg.NotificationMail = *notification
	}
	if visites["titre"] {
		cfg.Titre = strings.TrimSpace(*titre)
	}

	chemin := cheminConfigPortail(*fichier)
	if *save {
		ecrit, err := portal.SauvegarderConfig(cfg, *fichier)
		if err != nil {
			return &codeSortie{code: 1, err: err}
		}
		chemin = ecrit
	}

	if *jsonOut {
		return ecrireJSON(stdout, map[string]any{
			"config": cfg,
			"file":   chemin,
			"errors": cfg.Valider(),
		})
	}
	fmt.Fprintf(stdout, "File       : %s\n", chemin)
	fmt.Fprintf(stdout, "Startup    : %s\n", actifTexte(cfg.Actif))
	fmt.Fprintf(stdout, "Listening  : %s (%s)\n", cfg.BaseURL(), cfg.Hote)
	fmt.Fprintf(stdout, "Codes      : %d minutes, %d attempts max, %d sendings max\n",
		cfg.CodeMinutes, cfg.TentativesMax, cfg.EnvoisMax)
	fmt.Fprintf(stdout, "Policy     : %s\n", cfg.Politique)
	fmt.Fprintf(stdout, "Target OU  : %s\n", ouTexte(cfg.OUAccueil))
	fmt.Fprintf(stdout, "Notification: %s\n", actifTexte(cfg.NotificationMail))
	fmt.Fprintf(stdout, "Title      : %s\n", cfg.Titre)
	if erreurs := cfg.Valider(); len(erreurs) > 0 {
		fmt.Fprintf(stdout, "Errors     : %s\n", strings.Join(erreurs, " ; "))
	}
	return nil
}

// actifTexte returns a boolean as readable text.
func actifTexte(valeur bool) string {
	if valeur {
		return "yes"
	}
	return "no"
}

// ouTexte returns the target OU, or a dash if it is not set.
func ouTexte(valeur string) string {
	if strings.TrimSpace(valeur) == "" {
		return "—"
	}
	return valeur
}

// cmdPortalRequests lists the account creation requests.
func cmdPortalRequests(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("portal requests", flag.ContinueOnError)
	_, base := optionsPortail(fs)
	statut := fs.String("statut", portal.StatutEnAttente,
		"status to filter on (en_attente, approuvee, refusee)")
	tous := fs.Bool("all", false, "list all the requests")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	store, err := ouvrirStorePortail(*base)
	if err != nil {
		return err
	}
	defer store.Fermer()

	filtre := *statut
	if *tous {
		filtre = ""
	}
	demandes, err := store.ListerDemandes(filtre)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}

	if *jsonOut {
		if demandes == nil {
			demandes = []portal.Demande{}
		}
		return ecrireJSON(stdout, demandes)
	}
	if len(demandes) == 0 {
		fmt.Fprintln(stdout, "No request.")
		return nil
	}
	for _, demande := range demandes {
		fmt.Fprintf(stdout, "%s\t%s\t%s\t%s\t%s\n", demande.ID, demande.Statut,
			demande.Profil, demande.NomComplet(), demande.CreatedAt)
	}
	return nil
}

// cmdPortalStatus publishes the state of the portal (same information as /etat).
func cmdPortalStatus(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("portal status", flag.ContinueOnError)
	fichier, base := optionsPortail(fs)
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	cfg := portal.ChargerConfig(*fichier)
	cheminBase := *base
	if cheminBase == "" {
		cheminBase, _ = portal.CheminBaseDefaut()
	}

	attentes := -1
	if store, err := portal.OuvrirStore(*base); err == nil {
		if demandes, err := store.ListerDemandes(portal.StatutEnAttente); err == nil {
			attentes = len(demandes)
		}
		_ = store.Fermer()
	}

	etat := map[string]any{
		"service":             "portail",
		"titre":               cfg.Titre,
		"actif":               cfg.Actif,
		"base_url":            cfg.BaseURL(),
		"code_minutes":        cfg.CodeMinutes,
		"tentatives_max":      cfg.TentativesMax,
		"demandes_en_attente": attentes,
		"configuration":       cheminConfigPortail(*fichier),
		"base":                cheminBase,
	}
	if *jsonOut {
		return ecrireJSON(stdout, etat)
	}
	fmt.Fprintf(stdout, "Service          : portal\n")
	fmt.Fprintf(stdout, "Title            : %s\n", cfg.Titre)
	fmt.Fprintf(stdout, "Automatic start  : %s\n", actifTexte(cfg.Actif))
	fmt.Fprintf(stdout, "Address          : %s\n", cfg.BaseURL())
	fmt.Fprintf(stdout, "Pending requests : %d\n", attentes)
	fmt.Fprintf(stdout, "Configuration    : %s\n", cheminConfigPortail(*fichier))
	fmt.Fprintf(stdout, "Database         : %s\n", cheminBase)
	return nil
}

// cmdPortalRefuse refuses a request without connecting to the directory.
func cmdPortalRefuse(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("portal refuse", flag.ContinueOnError)
	fichier, base := optionsPortail(fs)
	id := fs.String("id", "", "identifier of the request (required)")
	note := fs.String("note", "", "reason for the refusal")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if strings.TrimSpace(*id) == "" {
		return &codeSortie{code: 2, err: errors.New("the --id option is required")}
	}

	store, err := ouvrirStorePortail(*base)
	if err != nil {
		return err
	}
	defer store.Fermer()

	service, err := nouveauServicePortail(portal.ChargerConfig(*fichier), nil, store, "")
	if err != nil {
		return err
	}
	if err := service.RefuserDemande(*id, strings.TrimSpace(*note)); err != nil {
		return &codeSortie{code: 1, err: err}
	}

	if *jsonOut {
		return ecrireJSON(stdout, map[string]any{"id": *id, "statut": portal.StatutRefusee})
	}
	fmt.Fprintf(stdout, "Request refused: %s\n", *id)
	return nil
}

// poolDepuisProfil builds an LDAP pool from a saved site.
func poolDepuisProfil(profil multisite.ProfilDomaine, ldaps bool) (*ad.Pool, error) {
	motDePasse := profil.StoredPassword()
	if motDePasse == "" {
		return nil, &codeSortie{code: 2, err: errors.New(
			"the password of the site is not remembered: save it with 'multisite add --remember'")}
	}
	port := 389
	if ldaps {
		port = 636
	}
	pool, err := ad.NewPool(ad.Config{
		Domain:        profil.Domain,
		Controller:    profil.Controller,
		Port:          port,
		UseLDAPS:      ldaps,
		AuthMethod:    ad.AuthSimple,
		BindDN:        profil.Username,
		BindPassword:  motDePasse,
		TLSCAPath:     profil.CACertPath,
		TLSSkipVerify: !profil.VerifyCertificate,
		Timeout:       10 * time.Second,
		MaxConns:      2,
	})
	if err != nil {
		return nil, &codeSortie{code: 1, err: err}
	}
	return pool, nil
}

// cmdPortalApprove approves a request: the account is created in the directory of
// the given saved site, then the requester is notified if the option is active.
func cmdPortalApprove(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("portal approve", flag.ContinueOnError)
	fichier, base := optionsPortail(fs)
	id := fs.String("id", "", "identifier of the request (required)")
	site := fs.String("site", "", "identifier of the saved site (default: the first one)")
	fichierSites := fs.String("sites-file", "", "path of domaines.json (default: shared)")
	cleSites := fs.String("sites-key", "", "path of the sites key (default: shared)")
	ldaps := fs.Bool("ldaps", true, "LDAPS connection (port 636)")
	voirMotDePasse := fs.Bool("show-password", false, "display the generated password")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if strings.TrimSpace(*id) == "" {
		return &codeSortie{code: 2, err: errors.New("the --id option is required")}
	}

	profils, err := multisite.ChargerSites(*fichierSites, *cleSites)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	var profil *multisite.ProfilDomaine
	if *site != "" {
		profil = multisite.TrouverProfil(profils, *site)
	} else if len(profils) > 0 {
		profil = &profils[0]
	}
	if profil == nil {
		return &codeSortie{code: 2, err: errors.New(
			"no saved site: use --site or 'multisite add'")}
	}

	store, err := ouvrirStorePortail(*base)
	if err != nil {
		return err
	}
	defer store.Fermer()

	pool, err := poolDepuisProfil(*profil, *ldaps)
	if err != nil {
		return err
	}
	defer pool.Close()

	dir, err := config.ConfigDir()
	if err != nil {
		return err
	}
	annuaire := &portal.PoolAnnuaire{Pool: pool, ConfigDir: dir}
	service, err := nouveauServicePortail(portal.ChargerConfig(*fichier), annuaire,
		store, profil.Domain)
	if err != nil {
		return err
	}

	infos, err := service.ApprouverDemande(*id)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}

	// The password is not written to the logs unless explicitly requested.
	resultat := map[string]any{
		"id":          *id,
		"statut":      portal.StatutApprouvee,
		"dn":          infos["dn"],
		"identifiant": infos["identifiant"],
		"mail":        infos["mail"],
		"nom":         infos["nom"],
	}
	if *voirMotDePasse {
		resultat["mot_de_passe"] = infos["mot_de_passe"]
	}
	if *jsonOut {
		return ecrireJSON(stdout, resultat)
	}
	fmt.Fprintf(stdout, "Account created: %s\n", infos["dn"])
	fmt.Fprintf(stdout, "Identifier  : %s\n", infos["identifiant"])
	fmt.Fprintf(stdout, "Email       : %s\n", infos["mail"])
	if *voirMotDePasse {
		fmt.Fprintf(stdout, "Password: %s\n", infos["mot_de_passe"])
	} else {
		fmt.Fprintln(stdout, "Password: (hidden, use --show-password)")
	}
	return nil
}
