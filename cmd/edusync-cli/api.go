package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/estemobs/EduSync-AD/internal/api"
	"github.com/estemobs/EduSync-AD/internal/audit"
	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/estemobs/EduSync-AD/internal/portal"
	"github.com/estemobs/EduSync-AD/internal/webhooks"
)

// cmdAPI handles the REST API and the webhooks (M28): settings, access keys,
// OpenAPI document, subscriptions and delivery log.
//
// All the subcommands are offline, except "serve" (starts listening)
// and "webhooks test" (real sending to the declared URL).
func cmdAPI(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return &codeSortie{code: 2, err: errors.New(
			"missing subcommand: config, keys, routes, spec, webhooks or serve")}
	}
	switch args[0] {
	case "config":
		return cmdAPIConfig(args[1:], stdout)
	case "keys":
		return cmdAPICles(args[1:], stdout)
	case "routes":
		return cmdAPIRoutes(args[1:], stdout)
	case "spec":
		return cmdAPISpec(args[1:], stdout)
	case "webhooks":
		return cmdAPIWebhooks(args[1:], stdout)
	case "serve":
		return cmdAPIServe(args[1:], stdout, stderr)
	default:
		return &codeSortie{code: 2, err: fmt.Errorf("unknown subcommand %q", args[0])}
	}
}

// ─── Settings ──────────────────────────────────────────────────────────────

// cmdAPIConfig displays and/or saves the settings of the API.
func cmdAPIConfig(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("api config", flag.ContinueOnError)
	fichier := fs.String("file", "", "path of api.json (default: shared)")
	save := fs.Bool("save", false, "save the changes")
	reset := fs.Bool("reset", false, "start again from the default settings")
	actif := fs.Bool("actif", false, "automatic start of the server")
	hote := fs.String("host", "", "listening interface (e.g. 0.0.0.0)")
	port := fs.Int("port", 0, "listening port")
	cors := fs.String("cors", "", "allowed origins, comma-separated")
	limite := fs.Int("rate-limit", -1, "requests per minute and per key (0 = unlimited)")
	titre := fs.String("titre", "", "displayed title")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	cfg := api.ChargerConfig(*fichier)
	if *reset {
		cfg = api.ConfigDefaut()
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
	if visites["cors"] {
		origines := []string{}
		for _, origine := range strings.Split(*cors, ",") {
			if origine = strings.TrimSpace(origine); origine != "" {
				origines = append(origines, origine)
			}
		}
		cfg.CORSOrigines = origines
	}
	if visites["rate-limit"] {
		cfg.LimiteRPM = *limite
	}
	if visites["titre"] {
		cfg.Titre = strings.TrimSpace(*titre)
	}

	chemin, err := api.CheminConfigDefaut()
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	if *fichier != "" {
		chemin = *fichier
	}
	if *save {
		ecrit, err := api.SauvegarderConfig(cfg, *fichier)
		if err != nil {
			return &codeSortie{code: 1, err: err}
		}
		chemin = ecrit
	}

	if *jsonOut {
		return ecrireJSON(stdout, map[string]any{
			"config": cfg,
			"file":   chemin,
			"url":    cfg.BaseURL(),
			"errors": cfg.Valider(),
		})
	}
	fmt.Fprintf(stdout, "File       : %s\n", chemin)
	fmt.Fprintf(stdout, "Startup    : %s\n", actifTexte(cfg.Actif))
	fmt.Fprintf(stdout, "Listening  : %s (%s)\n", cfg.BaseURL(), cfg.Hote)
	fmt.Fprintf(stdout, "CORS       : %s\n", strings.Join(cfg.CORSOrigines, ", "))
	fmt.Fprintf(stdout, "Limit      : %d requests/minute per key\n", cfg.LimiteRPM)
	fmt.Fprintf(stdout, "Title      : %s\n", cfg.Titre)
	if erreurs := cfg.Valider(); len(erreurs) > 0 {
		fmt.Fprintf(stdout, "Errors     : %s\n", strings.Join(erreurs, " ; "))
	}
	return nil
}

// ─── Access keys ───────────────────────────────────────────────────────────

// cmdAPICles handles the API keys (list, creation, revocation, deletion).
func cmdAPICles(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return &codeSortie{code: 2, err: errors.New(
			"missing subcommand: list, create, revoke, remove or permissions")}
	}
	action := args[0]

	fs := flag.NewFlagSet("api keys "+action, flag.ContinueOnError)
	fichier := fs.String("file", "", "path of api_keys.json (default: shared)")
	nom := fs.String("name", "", "readable name of the key (create)")
	permissions := fs.String("permissions", "*", "comma-separated permissions (create)")
	jours := fs.Int("days", 0, "validity period in days (0 = never expires)")
	identifiant := fs.String("id", "", "identifier of the key (revoke, remove)")
	toutes := fs.Bool("all", false, "include the inactive keys (list)")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args[1:]); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	magasin, err := api.OuvrirMagasinCles(*fichier)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	moment := time.Now().UTC()

	switch action {
	case "list":
		cles := magasin.Lister(*toutes, moment)
		if *jsonOut {
			return ecrireJSON(stdout, map[string]any{
				"keys":  cles,
				"total": len(cles),
				"file":  magasin.Chemin(),
			})
		}
		fmt.Fprintf(stdout, "API keys (%s)\n", magasin.Chemin())
		for _, cle := range cles {
			fmt.Fprintf(stdout, "  %-18s %-24s %-12s %s %s\n", cle.ID, cle.Nom,
				cle.Prefixe, statutCle(cle, moment), strings.Join(cle.Permissions, ","))
		}
		if len(cles) == 0 {
			fmt.Fprintln(stdout, "  (none)")
		}
		return nil

	case "create":
		complet, info, err := magasin.Creer(*nom, separerListe(*permissions), *jours, moment)
		if err != nil {
			return &codeSortie{code: 1, err: err}
		}
		if *jsonOut {
			return ecrireJSON(stdout, map[string]any{
				"key":  complet,
				"info": info,
				"file": magasin.Chemin(),
			})
		}
		fmt.Fprintf(stdout, "Key created : %s\n", info.ID)
		fmt.Fprintf(stdout, "Name        : %s\n", info.Nom)
		fmt.Fprintf(stdout, "Permissions : %s\n", strings.Join(info.Permissions, ", "))
		if info.ExpireLe != nil {
			fmt.Fprintf(stdout, "Expires on  : %s\n", *info.ExpireLe)
		}
		fmt.Fprintf(stdout, "Key         : %s\n", complet)
		fmt.Fprintln(stdout, "This key is only displayed once: keep it in a safe place.")
		return nil

	case "revoke":
		if *identifiant == "" {
			return &codeSortie{code: 2, err: errors.New("--id obligatoire")}
		}
		revoque, err := magasin.Revoquer(*identifiant)
		if err != nil {
			return &codeSortie{code: 1, err: err}
		}
		return sortieBooleen(stdout, *jsonOut, "revoked", revoque, *identifiant)

	case "remove":
		if *identifiant == "" {
			return &codeSortie{code: 2, err: errors.New("--id obligatoire")}
		}
		supprime, err := magasin.Supprimer(*identifiant)
		if err != nil {
			return &codeSortie{code: 1, err: err}
		}
		return sortieBooleen(stdout, *jsonOut, "deleted", supprime, *identifiant)

	case "permissions":
		permissions := make([]map[string]string, 0, len(api.PermissionsStandards))
		for _, permission := range api.PermissionsStandards {
			permissions = append(permissions, map[string]string{
				"code": permission.Code, "label": permission.Libelle,
			})
		}
		if *jsonOut {
			return ecrireJSON(stdout, map[string]any{"permissions": permissions})
		}
		for _, permission := range api.PermissionsStandards {
			fmt.Fprintf(stdout, "  %-18s %s\n", permission.Code, permission.Libelle)
		}
		return nil

	default:
		return &codeSortie{code: 2, err: fmt.Errorf("unknown subcommand %q", action)}
	}
}

// statutCle returns the state of a key ("active", "expirée", "révoquée").
func statutCle(cle api.CleAPIInfo, moment time.Time) string {
	switch {
	case !cle.Active:
		return "revoked"
	case cle.Expiree(moment):
		return "expired"
	default:
		return "active"
	}
}

// sortieBooleen displays the result of a boolean operation.
//
// An operation without effect (unknown identifier) stays an error: the exit
// code must let a script detect it, even with JSON output.
func sortieBooleen(stdout io.Writer, jsonOut bool, champ string, valeur bool,
	identifiant string) error {
	if jsonOut {
		if err := ecrireJSON(stdout, map[string]any{
			"id": identifiant, champ: valeur,
		}); err != nil {
			return err
		}
	} else if valeur {
		fmt.Fprintf(stdout, "%s : %s\n", identifiant, champ)
	}
	if valeur {
		return nil
	}
	return &codeSortie{code: 1, err: fmt.Errorf("unknown identifier: %s", identifiant)}
}

// separerListe splits an "a,b,c" list and trims the spaces.
func separerListe(liste string) []string {
	resultat := []string{}
	for _, morceau := range strings.Split(liste, ",") {
		if morceau = strings.TrimSpace(morceau); morceau != "" {
			resultat = append(resultat, morceau)
		}
	}
	return resultat
}

// ─── Routes and document ───────────────────────────────────────────────────

// routeurAPI builds the complete router (used by routes and spec).
func routeurAPI() *api.Routeur {
	routeur := api.NouveauRouteur()
	api.EnregistrerRoutes(routeur, api.Dependances{})
	return routeur
}

// cmdAPIRoutes lists the routes of the API.
func cmdAPIRoutes(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("api routes", flag.ContinueOnError)
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	routes := routeurAPI().Routes()
	type ligne struct {
		Methode  string `json:"method"`
		Motif    string `json:"path"`
		Publique bool   `json:"public"`
	}
	liste := make([]ligne, 0, len(routes))
	for _, route := range routes {
		liste = append(liste, ligne{Methode: route.Methode, Motif: route.Motif,
			Publique: route.Publique})
	}
	sort.SliceStable(liste, func(i, j int) bool { return liste[i].Motif < liste[j].Motif })

	if *jsonOut {
		return ecrireJSON(stdout, map[string]any{
			"version": api.VersionAPI,
			"prefix":  api.PrefixeAPI,
			"routes":  liste,
			"total":   len(liste),
		})
	}
	fmt.Fprintf(stdout, "Routes %s (%d, prefix %s)\n", api.VersionAPI, len(liste), api.PrefixeAPI)
	for _, item := range liste {
		marque := ""
		if item.Publique {
			marque = " [publique]"
		}
		fmt.Fprintf(stdout, "  %-6s %s%s\n", item.Methode, item.Motif, marque)
	}
	return nil
}

// cmdAPISpec writes the OpenAPI document.
func cmdAPISpec(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("api spec", flag.ContinueOnError)
	sortie := fs.String("out", "", "output file (default: api-spec.json)")
	versStdout := fs.Bool("stdout", false, "write the document to the standard output")
	jsonOut := fs.Bool("json", false, "JSON output (summary)")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	routeur := routeurAPI()
	if *versStdout {
		donnees, err := json.MarshalIndent(api.DocumentOpenAPI(version, routeur), "", "  ")
		if err != nil {
			return &codeSortie{code: 1, err: err}
		}
		_, err = fmt.Fprintln(stdout, string(donnees))
		return err
	}

	chemin, err := api.EcrireDocumentOpenAPI(*sortie, version, routeur)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	if *jsonOut {
		return ecrireJSON(stdout, map[string]any{
			"file":    chemin,
			"version": version,
			"title":   api.TitreDocument,
		})
	}
	fmt.Fprintf(stdout, "OpenAPI document written: %s\n", chemin)
	return nil
}

// ─── Webhooks ──────────────────────────────────────────────────────────────

// cmdAPIWebhooks handles the subscriptions and the delivery log.
func cmdAPIWebhooks(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return &codeSortie{code: 2, err: errors.New(
			"missing subcommand: list, add, remove, deliveries, test or events")}
	}
	action := args[0]

	fs := flag.NewFlagSet("api webhooks "+action, flag.ContinueOnError)
	fichier := fs.String("file", "", "path of webhooks.json (default: shared)")
	base := fs.String("db", "", "path of webhook_deliveries.db (default: shared)")
	identifiant := fs.String("id", "", "identifier of the webhook")
	nom := fs.String("name", "", "readable name (add)")
	adresse := fs.String("url", "", "target URL (add)")
	evenements := fs.String("events", "", "subscribed events, comma-separated (add)")
	secret := fs.String("secret", "", "HMAC secret (add), stored encrypted")
	desactive := fs.Bool("disable", false, "create the webhook disabled (add)")
	evenement := fs.String("event", "system.startup", "test event (test)")
	limite := fs.Int("limit", 20, "number of deliveries displayed (deliveries)")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args[1:]); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	if action == "events" {
		evenements := webhooks.EvenementsTries()
		if *jsonOut {
			return ecrireJSON(stdout, map[string]any{"events": evenements, "total": len(evenements)})
		}
		for _, item := range evenements {
			fmt.Fprintln(stdout, "  "+item)
		}
		return nil
	}

	store, err := webhooks.OuvrirStore(*fichier, *base)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	defer func() { _ = store.Fermer() }()
	dispatcher := webhooks.NouveauDispatcher(store)

	switch action {
	case "list":
		liste := store.Lister(false)
		donnees := make([]map[string]any, 0, len(liste))
		for _, webhook := range liste {
			donnees = append(donnees, webhook.Dict())
		}
		if *jsonOut {
			return ecrireJSON(stdout, map[string]any{
				"webhooks": donnees, "total": len(donnees), "file": store.CheminConfig(),
			})
		}
		fmt.Fprintf(stdout, "Webhooks (%s)\n", store.CheminConfig())
		for _, webhook := range liste {
			fmt.Fprintf(stdout, "  %-14s %-24s %-40s %s\n", webhook.ID, webhook.Nom,
				webhook.URL, strings.Join(webhook.Evenements, ","))
		}
		if len(liste) == 0 {
			fmt.Fprintln(stdout, "  (none)")
		}
		return nil

	case "add":
		if strings.TrimSpace(*nom) == "" || strings.TrimSpace(*adresse) == "" {
			return &codeSortie{code: 2, err: errors.New("--name and --url are required")}
		}
		abonnements := webhooks.SéparerEvenements(*evenements)
		webhook := webhooks.NouveauWebhook(webhooks.NouvelIdentifiantWebhook(), *nom, *adresse, abonnements)
		webhook.Actif = !*desactive
		if *secret != "" {
			chiffre, err := dispatcher.ChiffrerSecret(*secret)
			if err != nil {
				return &codeSortie{code: 1, err: err}
			}
			webhook.Secret = chiffre
		}
		cree, err := store.Creer(webhook)
		if err != nil {
			return &codeSortie{code: 1, err: err}
		}
		if *jsonOut {
			return ecrireJSON(stdout, map[string]any{"webhook": cree.Dict()})
		}
		fmt.Fprintf(stdout, "Webhook created: %s (%s)\n", cree.ID, cree.Nom)
		return nil

	case "remove":
		if *identifiant == "" {
			return &codeSortie{code: 2, err: errors.New("--id obligatoire")}
		}
		supprime, err := store.Supprimer(*identifiant)
		if err != nil {
			return &codeSortie{code: 1, err: err}
		}
		return sortieBooleen(stdout, *jsonOut, "deleted", supprime, *identifiant)

	case "deliveries":
		livraisons, err := store.Livraisons(*identifiant, *limite)
		if err != nil {
			return &codeSortie{code: 1, err: err}
		}
		if *jsonOut {
			return ecrireJSON(stdout, map[string]any{
				"deliveries": livraisons, "total": len(livraisons),
				"file": store.CheminLivraisons(),
			})
		}
		fmt.Fprintf(stdout, "Deliveries (%s)\n", store.CheminLivraisons())
		for _, livraison := range livraisons {
			statut := "—"
			if livraison.Statut != nil {
				statut = fmt.Sprintf("%d", *livraison.Statut)
			}
			erreur := ""
			if livraison.Erreur != nil {
				erreur = " " + *livraison.Erreur
			}
			fmt.Fprintf(stdout, "  %s %-14s %-24s %-16s attempt %d%s\n",
				livraison.CommenceLe, livraison.WebhookID, livraison.Evenement,
				statut, livraison.Tentative, erreur)
		}
		if len(livraisons) == 0 {
			fmt.Fprintln(stdout, "  (none)")
		}
		return nil

	case "test":
		if *identifiant == "" {
			return &codeSortie{code: 2, err: errors.New("--id obligatoire")}
		}
		webhook, err := store.Obtenir(*identifiant)
		if err != nil {
			return &codeSortie{code: 1, err: err}
		}
		if webhook == nil {
			return &codeSortie{code: 1, err: fmt.Errorf("unknown webhook: %s", *identifiant)}
		}
		livraison, err := dispatcher.Livrer(*webhook, *evenement,
			map[string]any{"test": true}, 0)
		if err != nil {
			return &codeSortie{code: 1, err: err}
		}
		if *jsonOut {
			return ecrireJSON(stdout, map[string]any{"delivery": livraison})
		}
		fmt.Fprintf(stdout, "Delivery %s: %s\n", livraison.ID, statutLivraison(*livraison))
		return nil

	default:
		return &codeSortie{code: 2, err: fmt.Errorf("unknown subcommand %q", action)}
	}
}

// statutLivraison returns the outcome of a delivery as readable text.
func statutLivraison(livraison webhooks.Livraison) string {
	switch {
	case livraison.Statut == nil:
		return "no response"
	case *livraison.Statut >= 200 && *livraison.Statut < 300:
		return fmt.Sprintf("success (HTTP %d)", *livraison.Statut)
	default:
		return fmt.Sprintf("failure (HTTP %d)", *livraison.Statut)
	}
}

// ─── Listening ─────────────────────────────────────────────────────────────

// cmdAPIServe starts the API server and waits for the interruption.
func cmdAPIServe(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("api serve", flag.ContinueOnError)
	fichier := fs.String("file", "", "path of api.json (default: shared)")
	cles := fs.String("keys", "", "path of api_keys.json (default: shared)")
	port := fs.Int("port", -1, "listening port (replaces the configuration)")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	cfg := api.ChargerConfig(*fichier)
	if *port >= 0 {
		cfg.Port = *port
	}
	magasin, err := api.OuvrirMagasinCles(*cles)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	if len(magasin.Lister(true, time.Now().UTC())) == 0 {
		return &codeSortie{code: 1, err: errors.New(
			"no API key: create one with 'edusync-cli api keys create --name …'")}
	}

	deps, fermer, err := dependancesAPI()
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	defer fermer()

	routeur := api.NouveauRouteur()
	api.EnregistrerRoutes(routeur, deps)
	serveur := api.NouveauServeur(cfg, routeur, magasin)
	if err := serveur.Demarrer(); err != nil {
		return &codeSortie{code: 1, err: err}
	}

	if *jsonOut {
		if err := ecrireJSON(stdout, map[string]any{
			"url": serveur.URL(), "prefix": api.PrefixeAPI, "listening": true,
		}); err != nil {
			return err
		}
	} else {
		fmt.Fprintf(stdout, "API listening on %s%s, press Ctrl-C to stop\n",
			serveur.URL(), api.PrefixeAPI)
	}
	fmt.Fprintf(stderr, "OpenAPI documentation: %s/openapi.json\n", serveur.URL())

	signaux := make(chan os.Signal, 1)
	signal.Notify(signaux, os.Interrupt, syscall.SIGTERM)
	<-signaux
	fmt.Fprintln(stdout, "Stopping the server…")
	return serveur.Arreter()
}

// dependancesAPI assembles the dependencies of the server: action log,
// webhooks and portal.
//
// The directory is deliberately not opened here: the AD connection is an
// interactive action (M9/M25). The AD routes therefore answer "annuaire
// indisponible" as long as the server is not embedded in the desktop
// application which does have a session; the portal, webhooks,
// log and metadata routes stay fully usable.
func dependancesAPI() (api.Dependances, func(), error) {
	deps := api.Dependances{Version: version}
	echec := func() {}

	journal, err := audit.Open("")
	if err != nil {
		return deps, echec, err
	}
	storeWebhooks, err := webhooks.OuvrirStore("", "")
	if err != nil {
		_ = journal.Close()
		return deps, echec, err
	}
	dispatcher := webhooks.NouveauDispatcher(storeWebhooks)
	dispatcher.Demarrer()

	appConfig, err := config.Load("")
	if err != nil {
		dispatcher.Arreter()
		_ = storeWebhooks.Fermer()
		_ = journal.Close()
		return deps, echec, err
	}

	deps.Journal = journal
	deps.Webhooks = storeWebhooks
	deps.Dispatcher = dispatcher
	deps.Config = appConfig

	// The portal is only plugged in if its database already exists: the server
	// creates no file at startup.
	var storePortail *portal.Store
	if chemin, err := portal.CheminBaseDefaut(); err == nil {
		if _, statErr := os.Stat(chemin); statErr == nil {
			storePortail, err = portal.OuvrirStore(chemin)
			if err != nil {
				dispatcher.Arreter()
				_ = storeWebhooks.Fermer()
				_ = journal.Close()
				return deps, echec, err
			}
			cheminJournal, _ := audit.DefaultPath()
			deps.Portail = portal.NouveauService(portal.ChargerConfig(""), appConfig,
				nil, storePortail, "", cheminJournal)
		}
	}

	fermer := func() {
		dispatcher.Arreter()
		_ = storeWebhooks.Fermer()
		if storePortail != nil {
			_ = storePortail.Fermer()
		}
		_ = journal.Close()
	}
	return deps, fermer, nil
}
