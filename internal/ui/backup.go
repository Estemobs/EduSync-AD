package ui

import (
	"fmt"
	"html"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/estemobs/EduSync-AD/internal/ad"
	"github.com/estemobs/EduSync-AD/internal/backup"
	"github.com/estemobs/EduSync-AD/internal/config"
)

// ─── Backup / restore (M32) ───────────────────────────────────────────────

// ArchiveUI describes one archive of the backup folder for the template.
type ArchiveUI struct {
	Nom    string
	Taille string
	Date   string
}

// dossierSauvegardes is where the UI writes and lists archives.
func (s *Server) dossierSauvegardes() string {
	return filepath.Join(s.dossierCoffre(), "sauvegardes")
}

// listerArchives returns the archives of the backup folder, newest first.
func (s *Server) listerArchives(langue string) []ArchiveUI {
	entrees, err := os.ReadDir(s.dossierSauvegardes())
	if err != nil {
		return nil
	}
	type archive struct {
		ArchiveUI
		mod time.Time
	}
	var archives []archive
	for _, e := range entrees {
		if e.IsDir() || (!strings.HasSuffix(e.Name(), ".zip") && !strings.HasSuffix(e.Name(), ".zip.aes")) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		archives = append(archives, archive{ArchiveUI{
			Nom:    e.Name(),
			Taille: tailleLisible(langue, info.Size()),
			Date:   info.ModTime().Format("02/01/2006 15:04"),
		}, info.ModTime()})
	}
	sort.Slice(archives, func(i, j int) bool { return archives[i].mod.After(archives[j].mod) })
	res := make([]ArchiveUI, len(archives))
	for i, a := range archives {
		res[i] = a.ArchiveUI
	}
	return res
}

// tailleLisible formats a size in the language of the interface.
func tailleLisible(langue string, octets int64) string {
	taille := ad.FormateTaille(octets)
	if langue == "fr" {
		return strings.NewReplacer(".", ",", "KB", "Ko", "MB", "Mo", "GB", "Go", "TB", "To", "B", "o").Replace(taille)
	}
	return taille
}

// cheminArchive resolves a file name posted by the form to an archive of the
// backup folder, refusing anything else (paths, unknown files).
func (s *Server) cheminArchive(nom string) (string, bool) {
	if nom == "" || nom != filepath.Base(nom) || strings.HasPrefix(nom, ".") {
		return "", false
	}
	for _, a := range s.listerArchives("") {
		if a.Nom == nom {
			return filepath.Join(s.dossierSauvegardes(), nom), true
		}
	}
	return "", false
}

func (s *Server) pageBackup(w http.ResponseWriter, r *http.Request, sess *session) {
	langue := s.langue(r)
	d := s.donnees(r, Tr(langue, "backup.titre"))
	d.Connecte = true
	d.Utilisateur = sess.Utilisateur
	d.Domaine = sess.Domaine
	d.Controleur = sess.Controleur
	d.SauvegardesDossier = s.dossierSauvegardes()
	d.SauvegardesArchives = s.listerArchives(d.Langue)
	staging := backup.CheminRestaurationEnAttente(s.dossierCoffre())
	if _, err := os.Stat(staging); err == nil {
		d.RestaurationEnAttente = true
		if erreur, err := os.ReadFile(filepath.Join(staging, backup.NomErreurRestauration)); err == nil {
			d.RestaurationErreur = string(erreur)
		}
	}
	s.rendre(w, http.StatusOK, "backup.html", d)
}

// backupMessage writes an HTMX result fragment.
func (s *Server) backupMessage(w http.ResponseWriter, message string, details []string, erreur bool) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	classe := "text-emerald-700 dark:text-emerald-300"
	if erreur {
		classe = "text-rose-700 dark:text-rose-300"
	}
	fmt.Fprintf(w, `<div class="text-sm %s"><p class="font-semibold">%s</p>`, classe, html.EscapeString(message))
	if len(details) > 0 {
		fmt.Fprint(w, `<ul class="mt-2 list-disc pl-5 text-xs">`)
		for _, d := range details {
			fmt.Fprintf(w, "<li>%s</li>", html.EscapeString(d))
		}
		fmt.Fprint(w, "</ul>")
	}
	fmt.Fprint(w, "</div>")
}

func (s *Server) journaliserSauvegarde(sess *session, action, archive, resultat, detail string) {
	entree := nouvelleEntree(action, archive, resultat, detail)
	entree.Utilisateur = sess.Utilisateur
	entree.Domaine = sess.Domaine
	_ = s.journal.Record(entree)
}

func (s *Server) backupCreate(w http.ResponseWriter, r *http.Request, sess *session) {
	langue := s.langue(r)
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(langue, "erreur.formulaire"))
		return
	}
	exclure := func(section string) bool { return r.FormValue("exclure_"+section) != "" }
	opts := backup.OptionsBackup{
		RepertoireConfig:   s.dossierConfig(),
		RepertoireDonnees:  s.dossierCoffre(),
		RepertoireSortie:   s.dossierSauvegardes(),
		InclureConfig:      !exclure(backup.SectionConfiguration),
		InclureJournal:     !exclure(backup.SectionJournal),
		InclureCoffre:      !exclure(backup.SectionCoffre),
		InclureModeles:     !exclure(backup.SectionModeles),
		InclureCertificats: !exclure(backup.SectionCertificats),
		InclureRGPD:        !exclure(backup.SectionRGPD),
		Chiffrer:           r.FormValue("chiffrer") != "",
		MotDePasse:         r.FormValue("mot_de_passe"),
		KeyPath:            filepath.Join(s.dossierConfig(), "secret.key"),
	}
	if opts.InclureCoffre && !opts.Chiffrer && opts.MotDePasse == "" {
		s.backupMessage(w, Tr(langue, "backup.coffre_en_clair"), nil, true)
		return
	}
	var avertissements []string
	if opts.InclureConfig {
		chemin, err := s.cheminConfig()
		var cfg config.AppConfig
		if err == nil {
			cfg, err = config.Load(chemin)
		}
		if err != nil {
			avertissements = append(avertissements, Tr(langue, "backup.config_illisible", err.Error()))
		} else {
			opts.Config = &cfg
		}
	}
	res, err := backup.GenererBackupComplet(r.Context(), opts)
	if err != nil {
		s.journaliserSauvegarde(sess, "sauvegarde", "", "echec", err.Error())
		s.backupMessage(w, Tr(langue, "backup.echec", err.Error()), nil, true)
		return
	}
	nom := filepath.Base(res.ArchiveChemin)
	s.journaliserSauvegarde(sess, "sauvegarde", nom, "succes", strings.Join(res.Inclus, ","))
	w.Header().Set("HX-Trigger", "sauvegardes-modifiees")
	if opts.Chiffrer && opts.MotDePasse == "" {
		avertissements = append(avertissements, Tr(langue, "backup.cle_locale"))
	}
	s.backupMessage(w, Tr(langue, "backup.creee", nom, res.NbFichiers), append(avertissements, res.Avertissements...), false)
}

func (s *Server) backupVerify(w http.ResponseWriter, r *http.Request, _ *session) {
	langue := s.langue(r)
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(langue, "erreur.formulaire"))
		return
	}
	chemin, ok := s.cheminArchive(r.FormValue("archive"))
	if !ok {
		s.backupMessage(w, Tr(langue, "backup.archive_inconnue"), nil, true)
		return
	}
	res := backup.VerifierIntegriteBackup(chemin, r.FormValue("mot_de_passe"), filepath.Join(s.dossierConfig(), "secret.key"))
	if valide, _ := res["valide"].(bool); !valide {
		details, _ := res["details"].([]string)
		s.backupMessage(w, Tr(langue, "backup.archive_invalide"), details, true)
		return
	}
	avertissements, _ := res["avertissements"].([]string)
	s.backupMessage(w, Tr(langue, "backup.archive_valide"), append([]string{
		Tr(langue, "backup.verification", verificationLabel(langue, res["verification"]), res["nb_fichiers"]),
	}, avertissements...), false)
}

func (s *Server) backupRestore(w http.ResponseWriter, r *http.Request, sess *session) {
	langue := s.langue(r)
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(langue, "erreur.formulaire"))
		return
	}
	nom := r.FormValue("archive")
	chemin, ok := s.cheminArchive(nom)
	if !ok {
		s.backupMessage(w, Tr(langue, "backup.archive_inconnue"), nil, true)
		return
	}
	if r.FormValue("confirmer") == "" {
		s.backupMessage(w, Tr(langue, "backup.confirmation_requise"), nil, true)
		return
	}
	// Safety copy of the current state, so a wrong restore can be undone.
	cle := filepath.Join(s.dossierConfig(), "secret.key")
	securite, err := backup.GenererBackupComplet(r.Context(), backup.OptionsBackup{
		RepertoireConfig: s.dossierConfig(), RepertoireDonnees: s.dossierCoffre(), RepertoireSortie: s.dossierSauvegardes(),
		InclureConfig: true, InclureJournal: true, InclureCoffre: true, InclureModeles: true, InclureCertificats: true,
		Chiffrer: true, KeyPath: cle,
	})
	if err != nil {
		s.journaliserSauvegarde(sess, "restauration", nom, "echec", err.Error())
		s.backupMessage(w, Tr(langue, "backup.restauration_echec"), []string{Tr(langue, "backup.securite_impossible", err.Error())}, true)
		return
	}

	// The archive may bring its own secret.key: keep the current one in the
	// config folder (not next to the archive, which may be copied elsewhere),
	// otherwise the safety copy could no longer be decrypted.
	cleSecurite := filepath.Join(s.dossierConfig(), filepath.Base(securite.ArchiveChemin)+".key")
	if _, err := os.Stat(cle); err == nil {
		if err := copierCle(cle, cleSecurite); err != nil {
			s.backupMessage(w, Tr(langue, "backup.restauration_echec"), []string{Tr(langue, "backup.securite_impossible", err.Error())}, true)
			return
		}
	}

	// Extract into a preparation folder, published as the pending restore
	// only once complete; it is applied at the next start, once no SQLite
	// file is open (see backup.AppliquerRestaurationEnAttente). A failure
	// leaves an earlier pending restore untouched.
	preparation := backup.CheminPreparationRestauration(s.dossierCoffre())
	_ = os.RemoveAll(preparation)
	res, err := backup.RestorerDansNouvelleMachine(r.Context(), backup.OptionsRestore{
		CheminArchive:       chemin,
		MotDePasse:          r.FormValue("mot_de_passe"),
		CheminDestination:   preparation,
		KeyPath:             cle,
		AppliquerMigrations: true,
	})
	if err != nil || !res.Reussite {
		details := []string{}
		if err != nil {
			details = append(details, err.Error())
		} else {
			details = res.Erreurs
		}
		_ = os.RemoveAll(preparation)
		s.journaliserSauvegarde(sess, "restauration", nom, "echec", strings.Join(details, " ; "))
		s.backupMessage(w, Tr(langue, "backup.restauration_echec"), details, true)
		return
	}
	if err := backup.PublierRestauration(s.dossierCoffre()); err != nil {
		_ = os.RemoveAll(preparation)
		s.journaliserSauvegarde(sess, "restauration", nom, "echec", err.Error())
		s.backupMessage(w, Tr(langue, "backup.restauration_echec"), []string{err.Error()}, true)
		return
	}
	s.journaliserSauvegarde(sess, "restauration", nom, "succes", "waiting for the restart")
	w.Header().Set("HX-Trigger", "sauvegardes-modifiees")
	s.backupMessage(w, Tr(langue, "backup.restauration_ok", len(res.ElementsRestores)),
		append([]string{Tr(langue, "backup.securite", filepath.Base(securite.ArchiveChemin), filepath.Base(cleSecurite))}, res.Avertissements...), false)
}

// copierCle copies a key file with 0600 permissions.
func copierCle(src, dest string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dest, data, 0o600)
}

// verificationLabel translates the verification level of an archive, whose
// stored value is French.
func verificationLabel(langue string, niveau any) any {
	if langue == "fr" {
		return niveau
	}
	return backup.VerificationEnglish(niveau)
}
