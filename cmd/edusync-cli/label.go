package main

import (
	"encoding/csv"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/estemobs/EduSync-AD/internal/label"
	"github.com/estemobs/EduSync-AD/internal/mailer"
)

// cmdLabel handles the advanced labels, the photo directories and the SMTP sending (M24).
func cmdLabel(args []string, stdout, _ io.Writer) error {
	if len(args) == 0 {
		return &codeSortie{code: 2, err: errors.New("missing subcommand: templates, show, render, trombinoscope, export, import, remove, mail-config, mail-set or send")}
	}
	switch args[0] {
	case "templates":
		return cmdLabelTemplates(args[1:], stdout)
	case "show":
		return cmdLabelShow(args[1:], stdout)
	case "render":
		return cmdLabelRender(args[1:], stdout)
	case "trombinoscope":
		return cmdLabelTrombinoscope(args[1:], stdout)
	case "export":
		return cmdLabelExport(args[1:], stdout)
	case "import":
		return cmdLabelImport(args[1:], stdout)
	case "remove":
		return cmdLabelRemove(args[1:], stdout)
	case "mail-config":
		return cmdLabelMailConfig(args[1:], stdout)
	case "mail-set":
		return cmdLabelMailSet(args[1:], stdout)
	case "send":
		return cmdLabelSend(args[1:], stdout)
	default:
		return &codeSortie{code: 2, err: fmt.Errorf("unknown subcommand %q", args[0])}
	}
}

// trouverModele returns a template by identifier.
func trouverModele(modeles []label.ModeleLabel, id string) (label.ModeleLabel, bool) {
	for _, m := range modeles {
		if m.ID == id {
			return m, true
		}
	}
	return label.ModeleLabel{}, false
}

// lireLignesCSV reads a CSV export (";" separator, header = keys or labels
// of the export fields) and returns rows ready for rendering.
func lireLignesCSV(chemin string) ([]map[string]any, error) {
	fichier, err := os.Open(chemin)
	if err != nil {
		return nil, fmt.Errorf("label: reading the CSV: %w", err)
	}
	defer fichier.Close() //nolint:errcheck // read-only

	lecteur := csv.NewReader(fichier)
	lecteur.Comma = ';'
	lecteur.FieldsPerRecord = -1

	entetes, err := lecteur.Read()
	if err != nil {
		return nil, fmt.Errorf("label: unreadable CSV header: %w", err)
	}
	cles := make([]string, len(entetes))
	for i, entete := range entetes {
		entete = strings.TrimSpace(strings.TrimPrefix(entete, "\ufeff"))
		if _, ok := label.ChampsExport[entete]; ok {
			cles[i] = entete
			continue
		}
		if cle, ok := label.EntetesExportHistoriques[entete]; ok {
			cles[i] = cle
			continue
		}
		for cle, libelle := range label.ChampsExport {
			if libelle == entete {
				cles[i] = cle
				break
			}
		}
	}

	var lignes []map[string]any
	for {
		enregistrement, err := lecteur.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("label: unreadable CSV row: %w", err)
		}
		ligne := map[string]any{}
		for i, valeur := range enregistrement {
			if i < len(cles) && cles[i] != "" {
				ligne[cles[i]] = valeur
			}
		}
		lignes = append(lignes, ligne)
	}
	return lignes, nil
}

// chargerPhotos reads the "identifiant=chemin" photos given on the command
// line.
func chargerPhotos(drapeaux []string) (map[string][]byte, error) {
	if len(drapeaux) == 0 {
		return nil, nil
	}
	photos := map[string][]byte{}
	for _, entree := range drapeaux {
		parties := strings.SplitN(entree, "=", 2)
		if len(parties) != 2 || strings.TrimSpace(parties[0]) == "" {
			return nil, fmt.Errorf("label: photo expected in the identifiant=chemin format (got %q)", entree)
		}
		donnees, err := os.ReadFile(parties[1])
		if err != nil {
			return nil, fmt.Errorf("label: reading the photo: %w", err)
		}
		photos[strings.ToLower(strings.TrimSpace(parties[0]))] = donnees
	}
	return photos, nil
}

func cmdLabelTemplates(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("label templates", flag.ContinueOnError)
	fichier := fs.String("file", "", "path of label_templates.json (default: shared)")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	modeles := label.ChargerModeles(*fichier)
	if *jsonOut {
		dicts := make([]map[string]any, 0, len(modeles))
		for _, m := range modeles {
			dicts = append(dicts, m.ToDict())
		}
		return ecrireJSON(stdout, dicts)
	}
	for _, m := range modeles {
		origine := ""
		if m.Integre {
			origine = " (built-in)"
		}
		fmt.Fprintf(stdout, "%-24s %-50s %s — %d element(s)%s\n", m.ID, m.Nom, m.Planche, len(m.Elements), origine)
	}
	return nil
}

func cmdLabelShow(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("label show", flag.ContinueOnError)
	fichier := fs.String("file", "", "path of label_templates.json")
	id := fs.String("id", "", "identifier of the template (required)")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if strings.TrimSpace(*id) == "" {
		return &codeSortie{code: 2, err: errors.New("--id is required")}
	}
	modele, ok := trouverModele(label.ChargerModeles(*fichier), *id)
	if !ok {
		return &codeSortie{code: 1, err: fmt.Errorf("template not found: %s", *id)}
	}
	if *jsonOut {
		return ecrireJSON(stdout, modele.ToDict())
	}
	fmt.Fprintf(stdout, "%s — %s\n", modele.ID, modele.Nom)
	fmt.Fprintf(stdout, "Sheet: %s\n", modele.Planche)
	for _, el := range modele.Elements {
		fmt.Fprintf(stdout, "  %-8s %-14s x=%6.2f y=%6.2f w=%6.2f h=%6.2f %s %g pt %s %s\n",
			el.Kind, el.Name(), el.XMM, el.YMM, el.WMM, el.HMM, el.Font, el.SizePT, el.ColorHex, el.Align)
	}
	return nil
}

func cmdLabelRender(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("label render", flag.ContinueOnError)
	fichier := fs.String("file", "", "path of label_templates.json")
	id := fs.String("id", "", "identifier of the template (required)")
	out := fs.String("out", "", "output PDF file (required)")
	csvPath := fs.String("csv", "", "CSV of the accounts (';' separator)")
	jsonOut := fs.Bool("json", false, "JSON output")
	var photosFlag listeDrapeau
	fs.Var(&photosFlag, "photo", "photo identifiant=chemin (repeatable)")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if strings.TrimSpace(*id) == "" || strings.TrimSpace(*out) == "" {
		return &codeSortie{code: 2, err: errors.New("--id and --out are required")}
	}
	modele, ok := trouverModele(label.ChargerModeles(*fichier), *id)
	if !ok {
		return &codeSortie{code: 1, err: fmt.Errorf("template not found: %s", *id)}
	}
	var lignes []map[string]any
	if *csvPath != "" {
		var err error
		lignes, err = lireLignesCSV(*csvPath)
		if err != nil {
			return &codeSortie{code: 1, err: err}
		}
	}
	photos, err := chargerPhotos(photosFlag)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	donnees, pages, err := label.RendreEtiquettesPDF(lignes, modele, photos)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	if err := os.WriteFile(*out, donnees, 0o644); err != nil {
		return &codeSortie{code: 1, err: fmt.Errorf("label: writing the PDF: %w", err)}
	}
	if *jsonOut {
		return ecrireJSON(stdout, map[string]any{"fichier": *out, "pages": pages, "comptes": len(lignes)})
	}
	fmt.Fprintf(stdout, "Labels generated: %s (%d page(s), %d account(s)).\n", *out, pages, len(lignes))
	return nil
}

func cmdLabelTrombinoscope(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("label trombinoscope", flag.ContinueOnError)
	out := fs.String("out", "", "output PDF file (required)")
	csvPath := fs.String("csv", "", "CSV of the accounts (';' separator)")
	page := fs.String("page", "A4", "page format (A4 or A3)")
	colonnes := fs.Int("colonnes", 4, "number of columns (1-8)")
	titre := fs.String("titre", "", "title of the document")
	sousTitre := fs.String("sous-titre", "", "subtitle of the document")
	accent := fs.String("accent", "", "accent colour #RRGGBB")
	jsonOut := fs.Bool("json", false, "JSON output")
	var photosFlag listeDrapeau
	fs.Var(&photosFlag, "photo", "photo identifiant=chemin (repeatable)")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if strings.TrimSpace(*out) == "" {
		return &codeSortie{code: 2, err: errors.New("--out is required")}
	}
	var lignes []map[string]any
	if *csvPath != "" {
		var err error
		lignes, err = lireLignesCSV(*csvPath)
		if err != nil {
			return &codeSortie{code: 1, err: err}
		}
	}
	photos, err := chargerPhotos(photosFlag)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	donnees, pages, err := label.GenererTrombinoscopePDF(lignes, label.OptionsTrombinoscope{
		Page: *page, Colonnes: *colonnes, Titre: *titre, SousTitre: *sousTitre,
		Photos: photos, AccentHex: *accent,
	})
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	if err := os.WriteFile(*out, donnees, 0o644); err != nil {
		return &codeSortie{code: 1, err: fmt.Errorf("label: writing the PDF: %w", err)}
	}
	if *jsonOut {
		return ecrireJSON(stdout, map[string]any{"fichier": *out, "pages": pages, "comptes": len(lignes)})
	}
	fmt.Fprintf(stdout, "Photo directory generated: %s (%d page(s), %d account(s)).\n", *out, pages, len(lignes))
	return nil
}

func cmdLabelExport(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("label export", flag.ContinueOnError)
	fichier := fs.String("file", "", "path of label_templates.json")
	id := fs.String("id", "", "identifier of the template (required)")
	out := fs.String("out", "", "output JSON file (required)")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if strings.TrimSpace(*id) == "" || strings.TrimSpace(*out) == "" {
		return &codeSortie{code: 2, err: errors.New("--id and --out are required")}
	}
	modele, ok := trouverModele(label.ChargerModeles(*fichier), *id)
	if !ok {
		return &codeSortie{code: 1, err: fmt.Errorf("template not found: %s", *id)}
	}
	dest, err := label.ExporterModele(modele, *out)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	if *jsonOut {
		return ecrireJSON(stdout, map[string]any{"fichier": dest})
	}
	fmt.Fprintf(stdout, "Template exported: %s\n", dest)
	return nil
}

func cmdLabelImport(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("label import", flag.ContinueOnError)
	source := fs.String("file", "", "JSON file of the template to import (required)")
	store := fs.String("store", "", "path of label_templates.json")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if strings.TrimSpace(*source) == "" {
		return &codeSortie{code: 2, err: errors.New("--file is required")}
	}
	modele, err := label.ImporterModele(*source)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	modeles := label.ChargerModeles(*store)
	remplace := false
	for i, m := range modeles {
		if m.ID == modele.ID {
			modeles[i] = modele
			remplace = true
			break
		}
	}
	if !remplace {
		modeles = append(modeles, modele)
	}
	if _, err := label.SauvegarderModeles(modeles, *store); err != nil {
		return &codeSortie{code: 1, err: err}
	}
	if *jsonOut {
		return ecrireJSON(stdout, modele.ToDict())
	}
	fmt.Fprintf(stdout, "Template imported: %s\n", modele.ID)
	return nil
}

func cmdLabelRemove(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("label remove", flag.ContinueOnError)
	fichier := fs.String("file", "", "path of label_templates.json")
	id := fs.String("id", "", "identifier of the template (required)")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if strings.TrimSpace(*id) == "" {
		return &codeSortie{code: 2, err: errors.New("--id is required")}
	}
	modeles := label.ChargerModeles(*fichier)
	restants := make([]label.ModeleLabel, 0, len(modeles))
	supprime := false
	for _, m := range modeles {
		if m.ID == *id {
			supprime = true
			continue
		}
		restants = append(restants, m)
	}
	if !supprime {
		return &codeSortie{code: 1, err: fmt.Errorf("template not found: %s", *id)}
	}
	if _, err := label.SauvegarderModeles(restants, *fichier); err != nil {
		return &codeSortie{code: 1, err: err}
	}
	if *jsonOut {
		return ecrireJSON(stdout, map[string]any{"restants": len(restants)})
	}
	fmt.Fprintf(stdout, "Template deleted (%d left).\n", len(restants))
	return nil
}

func cmdLabelMailConfig(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("label mail-config", flag.ContinueOnError)
	chemin := fs.String("mail-config", "", "path of label_mail.json")
	cle := fs.String("key", "", "path of the key (default: shared secret.key)")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	cfg := mailer.ChargerConfig(*chemin, *cle)
	if *jsonOut {
		return ecrireJSON(stdout, map[string]any{
			"host": cfg.Host, "port": cfg.Port, "username": cfg.Username,
			"use_tls": cfg.UseTLS, "use_ssl": cfg.UseSSL,
			"from_addr": cfg.FromAddr, "from_name": cfg.FromName, "timeout": cfg.Timeout,
			"mot_de_passe_defini": cfg.Password != "",
		})
	}
	etat := "not configured"
	if cfg.Host != "" {
		etat = fmt.Sprintf("%s:%d → %s", cfg.Host, cfg.Port, cfg.FromAddr)
	}
	fmt.Fprintf(stdout, "SMTP configuration: %s\n", etat)
	return nil
}

func cmdLabelMailSet(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("label mail-set", flag.ContinueOnError)
	chemin := fs.String("mail-config", "", "path of label_mail.json")
	cle := fs.String("key", "", "path of the key")
	host := fs.String("host", "", "SMTP server (required)")
	port := fs.Int("port", 587, "SMTP port")
	username := fs.String("username", "", "SMTP account")
	password := fs.String("password", "", "SMTP password (stored encrypted)")
	fromAddr := fs.String("from", "", "sender address (required)")
	fromName := fs.String("from-name", "EduSync AD", "sender name")
	timeout := fs.Float64("timeout", 20.0, "timeout (s)")
	ssl := fs.Bool("ssl", false, "implicit SSL (port 465)")
	noTLS := fs.Bool("no-tls", false, "disable STARTTLS")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	cfg := mailer.ChargerConfig(*chemin, *cle)
	if *host != "" {
		cfg.Host = *host
	}
	cfg.Port = *port
	cfg.Username = *username
	if *password != "" {
		cfg.Password = *password
	}
	cfg.FromAddr = *fromAddr
	cfg.FromName = *fromName
	cfg.Timeout = *timeout
	cfg.UseSSL = *ssl
	cfg.UseTLS = !*noTLS && !*ssl
	if _, err := mailer.SauvegarderConfig(cfg, *chemin, *cle); err != nil {
		return &codeSortie{code: 1, err: err}
	}
	if *jsonOut {
		return ecrireJSON(stdout, map[string]any{"host": cfg.Host, "port": cfg.Port, "from_addr": cfg.FromAddr})
	}
	fmt.Fprintf(stdout, "SMTP configuration saved (%s:%d).\n", cfg.Host, cfg.Port)
	return nil
}

func cmdLabelSend(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("label send", flag.ContinueOnError)
	fichier := fs.String("file", "", "path of label_templates.json")
	mailFile := fs.String("mail-config", "", "path of label_mail.json")
	cle := fs.String("key", "", "path of the key")
	id := fs.String("id", "", "identifier of the template (required)")
	vers := fs.String("to", "", "recipient (required)")
	sujet := fs.String("subject", "", "subject of the message")
	corps := fs.String("body", "", "body of the message")
	csvPath := fs.String("csv", "", "CSV of the accounts")
	jsonOut := fs.Bool("json", false, "JSON output")
	var photosFlag listeDrapeau
	fs.Var(&photosFlag, "photo", "photo identifiant=chemin (repeatable)")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if strings.TrimSpace(*id) == "" || strings.TrimSpace(*vers) == "" {
		return &codeSortie{code: 2, err: errors.New("--id and --to are required")}
	}
	modele, ok := trouverModele(label.ChargerModeles(*fichier), *id)
	if !ok {
		return &codeSortie{code: 1, err: fmt.Errorf("template not found: %s", *id)}
	}
	var lignes []map[string]any
	if *csvPath != "" {
		var err error
		lignes, err = lireLignesCSV(*csvPath)
		if err != nil {
			return &codeSortie{code: 1, err: err}
		}
	}
	photos, err := chargerPhotos(photosFlag)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	donnees, pages, err := label.RendreEtiquettesPDF(lignes, modele, photos)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	cfg := mailer.ChargerConfig(*mailFile, *cle)
	if err := mailer.EnvoyerEtiquette(cfg, *vers, *sujet, *corps, donnees, modele.ID+".pdf", nil); err != nil {
		return &codeSortie{code: 1, err: err}
	}
	if *jsonOut {
		return ecrireJSON(stdout, map[string]any{"destinataire": *vers, "modele": modele.ID, "pages": pages})
	}
	fmt.Fprintf(stdout, "Label sent to %s (%d page(s)).\n", *vers, pages)
	return nil
}
