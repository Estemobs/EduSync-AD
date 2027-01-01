package portal

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/estemobs/EduSync-AD/internal/ad"
	"github.com/estemobs/EduSync-AD/internal/audit"
	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/estemobs/EduSync-AD/internal/mailer"
	"github.com/estemobs/EduSync-AD/internal/models"
)

// CompteCreation describes the account to create when a request is approved.
type CompteCreation struct {
	// OU is the DN of the OU that will hold the account.
	OU string
	// Nom is the full name ("First Last") used as cn and displayName.
	Nom string
	// Famille alimente sn (nom de famille).
	Famille string
	// Prenom alimente givenName.
	Prenom string
	// Identifiant is the sAMAccountName chosen (unique).
	Identifiant string
	// UPN is the userPrincipalName.
	UPN string
	// Mail is the mail address (may be empty).
	Mail string
}

// Annuaire is the minimal view the portal has of the Active Directory.
// The interface makes it possible to test all the business logic without a domain
// controller; the concrete adapter is provided in adapter.go.
type Annuaire interface {
	// TrouverUtilisateur resolves an identifier or a mail address.
	// Returns (nil, nil) if no account matches.
	TrouverUtilisateur(requete string) (*Utilisateur, error)
	// DefinirMotDePasse writes a password (the RBAC safeguard applies).
	DefinirMotDePasse(dn, motDePasse string) error
	// IdentifiantsExistants returns the sAMAccountName values already taken (lowercase).
	IdentifiantsExistants() (map[string]bool, error)
	// CreerCompte creates an account and requires a password change at the
	// first login.
	CreerCompte(compte CompteCreation, motDePasse string) error
}

// InfoConsultation goes with a successful identifier lookup.
type InfoConsultation struct {
	Identifiant string
	Mail        string
	Nom         string
}

// ResultatVerification describes the outcome of VerifierCode.
type ResultatVerification struct {
	// Succes tells that the requested action succeeded.
	Succes bool
	// Message is the text to show to the user (French).
	Message string
	// Consultation is filled in for a successful identifier lookup.
	Consultation *InfoConsultation
	// ErreursMDP lists the requirements the proposed password does not
	// meet (the code then stays valid).
	ErreursMDP []string
}

// Service holds the business logic of the portal, called by the HTTP server and
// by the administration interface.
type Service struct {
	Config        Config
	AppConfig     config.AppConfig
	Annuaire      Annuaire
	Store         *Store
	SMTP          *mailer.MailConfig
	Envoyeur      mailer.Envoyeur
	CheminJournal string
	Domaine       string
	SessionID     string

	// Maintenant allows injecting a clock in the tests (nil = time.Now).
	Maintenant func() time.Time
	// EnvoiDirect bypasses the SMTP sending (tests, delegated sending).
	EnvoiDirect func(dest, sujet, corps string) error

	mu sync.Mutex
}

// NouveauService builds the service with an existing store.
func NouveauService(cfg Config, appConfig config.AppConfig, annuaire Annuaire,
	store *Store, domaine, cheminJournal string) *Service {
	return &Service{
		Config:        cfg,
		AppConfig:     appConfig,
		Annuaire:      annuaire,
		Store:         store,
		Domaine:       domaine,
		CheminJournal: cheminJournal,
		SessionID:     audit.NewSessionID(),
	}
}

// maintenant returns the current instant (injectable clock).
func (s *Service) maintenant() time.Time {
	if s.Maintenant != nil {
		return s.Maintenant()
	}
	return time.Now()
}

// politique returns the password policy applied to the
// resets.
func (s *Service) politique() models.PasswordPolicy {
	if s.Config.Politique == ProfilPersonnel {
		return s.AppConfig.PolitiqueMDPPersonnel
	}
	return s.AppConfig.PolitiqueMDPEleve
}

// journaliser adds an entry to the action log. The portal writes from
// the goroutines of the HTTP server: an SQLite connection is opened then
// closed again on each write, as on the Python side.
func (s *Service) journaliser(action, compte, resultat, detail string) {
	if strings.TrimSpace(s.CheminJournal) == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	journal, err := audit.Open(s.CheminJournal)
	if err != nil {
		return
	}
	defer journal.Close()
	journal.SetContext("portail", s.Domaine)
	_ = journal.Record(models.ActionLogEntry{
		Timestamp:  horodatageISO(s.maintenant()),
		ActionType: action,
		Compte:     compte,
		Resultat:   resultat,
		SessionID:  s.SessionID,
		Detail:     detail,
	})
}

// envoyer delivers a mail (real SMTP or injected sender).
func (s *Service) envoyer(dest, sujet, corps string) error {
	if s.EnvoiDirect != nil {
		return s.EnvoiDirect(dest, sujet, corps)
	}
	if s.SMTP == nil {
		return &mailer.ErreurMail{Message: "A complete SMTP configuration is required."}
	}
	return mailer.EnvoyerMail(s.SMTP, dest, sujet, corps, s.Config.Titre, s.Envoyeur)
}

// masquerMail only keeps the domain of an address (action log).
func masquerMail(adresse string) string {
	_, domaine, trouve := strings.Cut(adresse, "@")
	if !trouve || domaine == "" {
		return "-"
	}
	return "…@" + domaine
}

// scopeValide normalizes an unknown scope to the reset.
func scopeValide(scope string) string {
	for _, candidat := range Scopes {
		if scope == candidat {
			return scope
		}
	}
	return ScopeReinitialisation
}

// ─── Sending the codes ────────────────────────────────────────────────────

// DemanderCode issues a code for `requete`. Returns (message, ticket).
//
// The ticket is empty if no code could be issued; the message displayed stays
// the same in every case (anti-enumeration), except for the rate
// limit.
func (s *Service) DemanderCode(requete, scope string) (string, string) {
	scope = scopeValide(scope)
	cible := strings.ToLower(strings.TrimSpace(requete))
	if cible == "" {
		return "Enter your identifier or your email address.", ""
	}

	if recents, err := s.Store.CompterCodesRecents(cible, s.maintenant()); err == nil &&
		recents >= s.Config.EnvoisMax {
		s.journaliser("portail_code", "-", "echec", "rate limit")
		return "Too many requests in a row: try again in a few minutes.", ""
	}

	utilisateur, err := s.Annuaire.TrouverUtilisateur(requete)
	if err != nil {
		utilisateur = nil
	}
	if utilisateur == nil || utilisateur.Mail == "" {
		detail := "no email address"
		compte := "-"
		if utilisateur == nil {
			detail = "account not found"
		} else {
			compte = utilisateur.SAM
		}
		s.journaliser("portail_code", compte, "echec", detail)
		return MessageCodeGenerique, ""
	}

	code, err := chiffresAleatoires(LongueurCode)
	if err != nil {
		s.journaliser("portail_code", utilisateur.SAM, "echec",
			"cannot generate the code: "+err.Error())
		return "The code could not be sent: contact your administrator.", ""
	}
	ticket, err := s.Store.CreerCode(scope, cible, *utilisateur, code,
		s.Config.CodeMinutes, s.maintenant())
	if err != nil {
		s.journaliser("portail_code", utilisateur.SAM, "echec",
			"cannot save the code: "+err.Error())
		return "The code could not be sent: contact your administrator.", ""
	}

	sujet := s.Config.Titre + " — verification code"
	corps := "Hello,\n\n" +
		"Your verification code is: " + code + "\n\n" +
		fmt.Sprintf("This code expires in %d minutes and can ", s.Config.CodeMinutes) +
		"only be used once.\n" +
		"If you did not make this request, ignore this email " +
		"and tell your administrator.\n\n" +
		"— " + s.Config.Titre
	if err := s.envoyer(utilisateur.Mail, sujet, corps); err != nil {
		s.journaliser("portail_code", utilisateur.SAM, "echec",
			"cannot send: "+err.Error())
		return "The code could not be sent: contact your administrator.", ""
	}

	s.journaliser("portail_code", utilisateur.SAM, "succes",
		fmt.Sprintf("portee=%s, dest=%s", scope, masquerMail(utilisateur.Mail)))
	return MessageCodeGenerique, ticket
}

// ─── Verification ─────────────────────────────────────────────────────────

// VerifierCode checks the code then performs the requested action
// (reset or lookup).
func (s *Service) VerifierCode(ticket, code, scope, nouveauMotDePasse string) ResultatVerification {
	scope = scopeValide(scope)
	valide, raison, utilisateur, err := s.Store.VerifierCode(ticket, code,
		s.Config.TentativesMax, s.maintenant())
	if err != nil {
		return ResultatVerification{
			Message: "The service encountered an error: try again in a moment.",
		}
	}
	if !valide || utilisateur == nil {
		if raison == raisonExpire || raison == raisonTropDeTentatives {
			// The ticket is exhausted: a new one must be requested.
			_, _ = s.Store.ConsommerCode(ticket)
		}
		message := "Incorrect or expired code: request a new code."
		switch raison {
		case raisonTropDeTentatives:
			message = "Too many attempts: request a new code."
		case raisonConsomme:
			message = "This code has already been used: request a new code."
		}
		if raison != raisonInconnu {
			compte := "-"
			if utilisateur != nil {
				compte = utilisateur.SAM
			}
			s.journaliser("portail_code", compte, "echec", "verification="+raison)
		}
		return ResultatVerification{Message: message}
	}

	if scope == ScopeConsultation {
		if consomme, _ := s.Store.ConsommerCode(ticket); !consomme {
			return ResultatVerification{
				Message: "This code has already been used: request a new code."}
		}
		s.journaliser("portail_consultation", utilisateur.SAM, "succes",
			masquerMail(utilisateur.Mail))
		return ResultatVerification{
			Succes:  true,
			Message: "Identifiers found.",
			Consultation: &InfoConsultation{
				Identifiant: utilisateur.SAM,
				Mail:        utilisateur.Mail,
				Nom:         utilisateur.NomAffichage(),
			},
		}
	}

	// -- Reset ----------------------------------------------------------------
	if utilisateur.Desactive {
		_, _ = s.Store.ConsommerCode(ticket)
		s.journaliser("portail_reinitialisation", utilisateur.SAM, "echec", "account disabled")
		return ResultatVerification{
			Message: "This account is disabled: contact your administrator."}
	}

	erreurs := config.ValiderMotDePasse(s.politique(), nouveauMotDePasse,
		utilisateur.SAM, utilisateur.CN, utilisateur.NomAffichage())
	if len(erreurs) > 0 {
		// The code stays valid: the user corrects their password.
		return ResultatVerification{
			Message:    strings.Join(erreurs, " "),
			ErreursMDP: erreurs,
		}
	}

	if consomme, _ := s.Store.ConsommerCode(ticket); !consomme {
		return ResultatVerification{
			Message: "This code has already been used: request a new code."}
	}
	if err := s.Annuaire.DefinirMotDePasse(utilisateur.DN, nouveauMotDePasse); err != nil {
		s.journaliser("portail_reinitialisation", utilisateur.SAM, "echec", err.Error())
		return ResultatVerification{
			Message: "The password cannot be changed at the moment: " +
				"contact your administrator.",
		}
	}
	s.journaliser("portail_reinitialisation", utilisateur.SAM, "succes", "self-service")
	return ResultatVerification{Succes: true, Message: "Your password has been changed."}
}

// ─── Account creation requests ────────────────────────────────────────────

// estProfil tells whether the profile is accepted.
func estProfil(valeur string) bool {
	for _, profil := range Profils {
		if valeur == profil {
			return true
		}
	}
	return false
}

// SoumettreDemande records a pre-registration.
func (s *Service) SoumettreDemande(champs map[string]string) (bool, string) {
	profil := strings.TrimSpace(champs["profil"])
	prenom := strings.TrimSpace(champs["prenom"])
	nom := strings.TrimSpace(champs["nom"])
	mail := strings.TrimSpace(champs["mail"])
	classe := strings.TrimSpace(champs["classe"])
	motif := strings.TrimSpace(champs["motif"])

	if !estProfil(profil) {
		return false, "Choose a profile (student or staff)."
	}
	if prenom == "" || nom == "" {
		return false, "The first name and the last name are required."
	}
	if mail != "" && !strings.Contains(mail, "@") {
		return false, "The email address entered is invalid."
	}

	if _, err := s.Store.CreerDemande(profil, prenom, nom, mail, classe, motif,
		s.maintenant()); err != nil {
		return false, "The request could not be saved: try again in a moment."
	}
	s.journaliser("portail_demande_compte", strings.TrimSpace(prenom+" "+nom),
		"succes", "profil="+profil)
	return true, "Your request has been sent to the administrator: you will receive " +
		"the login details once the account is created."
}

// ListerDemandes returns the requests with a given status (empty = all).
func (s *Service) ListerDemandes(statut string) ([]Demande, error) {
	return s.Store.ListerDemandes(statut)
}

// ApprouverDemande creates the requested account and returns the generated identifiers.
// Returns an *ErreurPortail with a displayable message on failure.
func (s *Service) ApprouverDemande(demandeID string) (map[string]string, error) {
	demande, err := s.Store.DemandeParID(demandeID)
	if err != nil {
		return nil, err
	}
	if demande == nil {
		return nil, nouvelleErreurPortail("This request no longer exists.")
	}
	if demande.Statut != StatutEnAttente {
		return nil, nouvelleErreurPortail("This request has already been processed.")
	}
	if strings.TrimSpace(s.Config.OUAccueil) == "" {
		return nil, nouvelleErreurPortail(
			"Fill in the target OU of the portal before approving a request.")
	}
	if s.Annuaire == nil {
		// Case of the API server started without an AD session: the approval stays
		// possible from the desktop application, not from this process.
		return nil, nouvelleErreurPortail(
			"No directory connection is available to create the account.")
	}

	typeCompte := models.AccountEleve
	if demande.Profil == ProfilPersonnel {
		typeCompte = models.AccountPersonnel
	}
	// As on the Python side, the configured format is used as is.
	base := s.AppConfig.GenerateIdentifiant(demande.Prenom, demande.Nom, typeCompte)
	sam, err := s.identifiantUnique(base)
	if err != nil {
		return nil, err
	}

	domaineMail := s.AppConfig.DomaineMail
	if domaineMail == "" {
		domaineMail = s.Domaine
	}
	mail := demande.Mail
	if mail == "" {
		local := config.RenderTemplate(s.AppConfig.FormatMail, demande.Prenom,
			demande.Nom, s.maintenant().Year())
		mail = local + "@" + domaineMail
	}

	motDePasse, err := s.AppConfig.GenererMotDePasse(s.politiqueProfil(demande.Profil),
		demande.Prenom, demande.Nom)
	if err != nil {
		return nil, nouvelleErreurPortail(
			"Cannot generate the password: %s", err)
	}

	cn := strings.TrimSpace(demande.Prenom + " " + demande.Nom)
	upn := sam
	if s.Domaine != "" {
		upn = sam + "@" + s.Domaine
	}
	if err := s.Annuaire.CreerCompte(CompteCreation{
		OU:          s.Config.OUAccueil,
		Nom:         cn,
		Famille:     demande.Nom,
		Prenom:      demande.Prenom,
		Identifiant: sam,
		UPN:         upn,
		Mail:        mail,
	}, motDePasse); err != nil {
		return nil, nouvelleErreurPortail("Cannot create the account: %s", err)
	}
	dn := fmt.Sprintf("cn=%s,%s", ad.EchapperRDN(cn), s.Config.OUAccueil)

	if _, err := s.Store.DefinirStatutDemande(demandeID, StatutApprouvee, "interface",
		"", s.maintenant()); err != nil {
		return nil, err
	}
	infos := map[string]string{
		"dn":           dn,
		"identifiant":  sam,
		"mot_de_passe": motDePasse,
		"mail":         mail,
		"nom":          cn,
	}
	s.journaliser("portail_demande_compte", cn, "succes",
		"approval, identifier="+sam)
	if s.Config.NotificationMail && mail != "" {
		s.notifierIdentifiants(infos)
	}
	return infos, nil
}

// politiqueProfil returns the password policy of a request
// profile (student or staff).
func (s *Service) politiqueProfil(profil string) models.PasswordPolicy {
	if profil == ProfilPersonnel {
		return s.AppConfig.PolitiqueMDPPersonnel
	}
	return s.AppConfig.PolitiqueMDPEleve
}

// notifierIdentifiants sends the generated identifiers
// (`notification_mail` option). A sending failure never calls the creation
// of the account into question: it is only logged, since the administrator can
// pass on the identifiers in another way.
func (s *Service) notifierIdentifiants(infos map[string]string) {
	corps := "Hello,\n\n" +
		"Your account has been created.\n\n" +
		"Identifier: " + infos["identifiant"] + "\n" +
		"Password: " + infos["mot_de_passe"] + "\n" +
		"Email address: " + infos["mail"] + "\n\n" +
		"This password must be changed at the first login.\n\n" +
		"— " + s.Config.Titre
	if err := s.envoyer(infos["mail"], s.Config.Titre+" — your login details", corps); err != nil {
		s.journaliser("portail_demande_compte", infos["identifiant"], "echec",
			"cannot notify: "+err.Error())
		return
	}
	s.journaliser("portail_demande_compte", infos["identifiant"], "succes",
		"notification="+masquerMail(infos["mail"]))
}

// RefuserDemande marks a request as refused.
func (s *Service) RefuserDemande(demandeID, note string) error {
	demande, err := s.Store.DemandeParID(demandeID)
	if err != nil {
		return err
	}
	if demande == nil {
		return nouvelleErreurPortail("This request no longer exists.")
	}
	if demande.Statut != StatutEnAttente {
		return nouvelleErreurPortail("This request has already been processed.")
	}
	if _, err := s.Store.DefinirStatutDemande(demandeID, StatutRefusee, "interface",
		note, s.maintenant()); err != nil {
		return err
	}
	detail := "refusal"
	if note != "" {
		detail = "refusal, note=" + note
	}
	s.journaliser("portail_demande_compte", demande.NomComplet(), "succes", detail)
	return nil
}

// identifiantUnique adds a suffix to an identifier until it is free.
func (s *Service) identifiantUnique(base string) (string, error) {
	base = strings.TrimSpace(base)
	if base == "" {
		base = "compte"
	}
	existants, err := s.Annuaire.IdentifiantsExistants()
	if err != nil {
		return "", err
	}
	candidat := base
	suffixe := 1
	for existants[strings.ToLower(candidat)] {
		suffixe++
		if suffixe > 100 {
			return "", nouvelleErreurPortail(
				"Cannot generate a unique identifier for this name.")
		}
		candidat = base + fmt.Sprintf("%d", suffixe)
	}
	return candidat, nil
}
