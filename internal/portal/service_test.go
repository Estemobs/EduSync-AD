package portal

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/estemobs/EduSync-AD/internal/audit"
	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/estemobs/EduSync-AD/internal/models"
)

// annuaireFactice replaces Active Directory in the tests: in-memory
// accounts, no network.
type annuaireFactice struct {
	utilisateurs map[string]*Utilisateur
	existants    map[string]bool
	mdpDefinis   map[string]string
	comptes      []CompteCreation
	mdpComptes   []string
	errCreation  error
}

func nouvelAnnuaireFactice() *annuaireFactice {
	utilisateur := utilisateurTest()
	return &annuaireFactice{
		utilisateurs: map[string]*Utilisateur{
			"l.martin":              &utilisateur,
			"lea.martin@college.fr": &utilisateur,
			"j.durand":              {DN: "CN=Jean Durand,OU=Personnels,DC=college,DC=fr", SAM: "j.durand", CN: "Jean Durand", Mail: "jean.durand@college.fr"},
			"p.desactive":           {DN: "CN=Paul Désactivé,OU=Eleves,DC=college,DC=fr", SAM: "p.desactive", CN: "Paul Désactivé", Mail: "paul@college.fr", Desactive: true},
			"q.sansmail":            {DN: "CN=Quentin Sans Mail,OU=Eleves,DC=college,DC=fr", SAM: "q.sansmail", CN: "Quentin Sans Mail"},
		},
		existants:  map[string]bool{"l.martin": true, "j.durand": true},
		mdpDefinis: map[string]string{},
	}
}

func (a *annuaireFactice) TrouverUtilisateur(requete string) (*Utilisateur, error) {
	if utilisateur, ok := a.utilisateurs[strings.TrimSpace(requete)]; ok {
		copie := *utilisateur
		return &copie, nil
	}
	return nil, nil
}

func (a *annuaireFactice) DefinirMotDePasse(dn, motDePasse string) error {
	a.mdpDefinis[dn] = motDePasse
	return nil
}

func (a *annuaireFactice) IdentifiantsExistants() (map[string]bool, error) {
	return a.existants, nil
}

func (a *annuaireFactice) CreerCompte(compte CompteCreation, motDePasse string) error {
	if a.errCreation != nil {
		return a.errCreation
	}
	a.comptes = append(a.comptes, compte)
	a.mdpComptes = append(a.mdpComptes, motDePasse)
	a.existants[strings.ToLower(compte.Identifiant)] = true
	return nil
}

// bouchonTest groups the service and its observable dependencies.
type bouchonTest struct {
	service  *Service
	annuaire *annuaireFactice
	store    *Store
	moment   time.Time
	envois   []*envoi
	erreur   error
	journal  string
}

type envoi struct {
	dest, sujet, corps string
}

func nouveauBouchonTest(t *testing.T) *bouchonTest {
	t.Helper()
	store := nouveauStoreTest(t)
	annuaire := nouvelAnnuaireFactice()

	cfg := ConfigDefaut()
	cfg.OUAccueil = "OU=Eleves,DC=college,DC=fr"
	appConfig := config.DefaultAppConfig()
	appConfig.DomaineMail = "college.fr"
	appConfig.FormatMail = "{P}.{N}"
	appConfig.PolitiqueMDPEleve = models.PasswordPolicy{
		Longueur: 8, Majuscules: true, Chiffres: true,
	}

	bouchon := &bouchonTest{
		annuaire: annuaire,
		store:    store,
		moment:   time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC),
		journal:  filepath.Join(t.TempDir(), "journal.db"),
	}
	bouchon.service = NouveauService(cfg, appConfig, annuaire, store,
		"college.fr", bouchon.journal)
	bouchon.service.Maintenant = func() time.Time { return bouchon.moment }
	bouchon.service.EnvoiDirect = func(dest, sujet, corps string) error {
		if bouchon.erreur != nil {
			return bouchon.erreur
		}
		bouchon.envois = append(bouchon.envois, &envoi{dest, sujet, corps})
		return nil
	}
	return bouchon
}

// dernierCode returns the code held in the last mail sent.
func (b *bouchonTest) dernierCode(t *testing.T) string {
	t.Helper()
	if len(b.envois) == 0 {
		t.Fatal("aucun courriel envoyé")
	}
	corps := b.envois[len(b.envois)-1].corps
	const marqueur = "Your verification code is: "
	index := strings.Index(corps, marqueur)
	if index < 0 {
		t.Fatalf("code absent du courriel : %s", corps)
	}
	reste := corps[index+len(marqueur):]
	ligne, _, _ := strings.Cut(reste, "\n")
	return strings.TrimSpace(ligne)
}

// entreesJournal reads back the action log of the portal.
func (b *bouchonTest) entreesJournal(t *testing.T) []audit.Entry {
	t.Helper()
	journal, err := audit.Open(b.journal)
	if err != nil {
		t.Fatalf("ouverture du journal: %v", err)
	}
	defer journal.Close()
	entrees, err := journal.List(audit.Filter{})
	if err != nil {
		t.Fatalf("lecture du journal: %v", err)
	}
	return entrees
}

// TestDemanderCodeCompteInconnu checks that no code is issued and that the
// response is the same as for an existing account (anti-enumeration).
func TestDemanderCodeCompteInconnu(t *testing.T) {
	b := nouveauBouchonTest(t)

	message, ticket := b.service.DemanderCode("inconnu", ScopeReinitialisation)
	if ticket != "" {
		t.Fatalf("ticket inattendu : %q", ticket)
	}
	if message != MessageCodeGenerique {
		t.Fatalf("message = %q", message)
	}
	if len(b.envois) != 0 {
		t.Fatalf("courriel envoyé à tort : %+v", b.envois)
	}

	// Account without a mail address: same response, nothing sent.
	message, ticket = b.service.DemanderCode("q.sansmail", ScopeReinitialisation)
	if ticket != "" || message != MessageCodeGenerique {
		t.Fatalf("compte sans mail : %q %q", message, ticket)
	}

	// Empty request: specific message.
	if message, ticket := b.service.DemanderCode("   ", ScopeReinitialisation); ticket != "" ||
		!strings.Contains(message, "Enter your identifier") {
		t.Fatalf("requête vide : %q %q", message, ticket)
	}

	journal := b.entreesJournal(t)
	if len(journal) != 2 {
		t.Fatalf("journal = %d entrées", len(journal))
	}
	for _, entree := range journal {
		if entree.Utilisateur != "portail" || entree.Resultat != "echec" {
			t.Fatalf("entrée = %+v", entree)
		}
	}
}

// TestDemanderCodePuisVerificationConsultation covers the nominal path of the
// identifier lookup.
func TestDemanderCodePuisVerificationConsultation(t *testing.T) {
	b := nouveauBouchonTest(t)

	message, ticket := b.service.DemanderCode("l.martin", ScopeConsultation)
	if message != MessageCodeGenerique || ticket == "" {
		t.Fatalf("message = %q, ticket = %q", message, ticket)
	}
	if len(b.envois) != 1 || b.envois[0].dest != "lea.martin@college.fr" {
		t.Fatalf("envois = %+v", b.envois)
	}
	if !strings.Contains(b.envois[0].sujet, "verification code") {
		t.Fatalf("sujet = %q", b.envois[0].sujet)
	}
	code := b.dernierCode(t)

	// Mauvais code.
	resultat := b.service.VerifierCode(ticket, "000000", ScopeConsultation, "")
	if resultat.Succes || !strings.Contains(resultat.Message, "Incorrect or expired code") {
		t.Fatalf("mauvais code : %+v", resultat)
	}

	// Bon code.
	resultat = b.service.VerifierCode(ticket, code, ScopeConsultation, "")
	if !resultat.Succes || resultat.Consultation == nil {
		t.Fatalf("bon code : %+v", resultat)
	}
	if resultat.Consultation.Identifiant != "l.martin" ||
		resultat.Consultation.Mail != "lea.martin@college.fr" ||
		resultat.Consultation.Nom != "Léa Martin" {
		t.Fatalf("consultation = %+v", resultat.Consultation)
	}

	// The code can only be used once.
	resultat = b.service.VerifierCode(ticket, code, ScopeConsultation, "")
	if resultat.Succes || !strings.Contains(resultat.Message, "already been used") {
		t.Fatalf("rejeu : %+v", resultat)
	}

	// The search by mail address works too.
	if _, ticket2 := b.service.DemanderCode("lea.martin@college.fr",
		ScopeConsultation); ticket2 == "" {
		t.Fatal("aucun ticket pour la recherche par adresse")
	}
}

// TestVerifierCodeReinitialisation checks the password reset
// and the validation of the policy.
func TestVerifierCodeReinitialisation(t *testing.T) {
	b := nouveauBouchonTest(t)

	_, ticket := b.service.DemanderCode("l.martin", ScopeReinitialisation)
	code := b.dernierCode(t)

	// Password too weak: rejected, but the code can still be used.
	resultat := b.service.VerifierCode(ticket, code, ScopeReinitialisation, "court")
	if resultat.Succes || len(resultat.ErreursMDP) == 0 {
		t.Fatalf("mot de passe faible : %+v", resultat)
	}
	if !strings.Contains(resultat.Message, "at least 8 characters") {
		t.Fatalf("message = %q", resultat.Message)
	}
	if len(b.annuaire.mdpDefinis) != 0 {
		t.Fatal("aucun mot de passe ne doit être écrit pour un refus")
	}

	// Valid password.
	resultat = b.service.VerifierCode(ticket, code, ScopeReinitialisation, "Voyage2026!")
	if !resultat.Succes {
		t.Fatalf("réinitialisation : %+v", resultat)
	}
	dn := utilisateurTest().DN
	if b.annuaire.mdpDefinis[dn] != "Voyage2026!" {
		t.Fatalf("mot de passe défini = %q", b.annuaire.mdpDefinis[dn])
	}

	journal := b.entreesJournal(t)
	var succes bool
	for _, entree := range journal {
		if entree.ActionType == "portail_reinitialisation" && entree.Resultat == "succes" &&
			entree.Compte == "l.martin" {
			succes = true
		}
	}
	if !succes {
		t.Fatalf("journal = %+v", journal)
	}
}

// TestVerifierCodeCompteDesactive checks that a disabled account cannot
// reset its password.
func TestVerifierCodeCompteDesactive(t *testing.T) {
	b := nouveauBouchonTest(t)
	_, ticket := b.service.DemanderCode("p.desactive", ScopeReinitialisation)
	code := b.dernierCode(t)

	resultat := b.service.VerifierCode(ticket, code, ScopeReinitialisation, "Voyage2026!")
	if resultat.Succes || !strings.Contains(resultat.Message, "account is disabled") {
		t.Fatalf("compte désactivé : %+v", resultat)
	}
	if len(b.annuaire.mdpDefinis) != 0 {
		t.Fatal("aucun mot de passe ne doit être écrit")
	}
	// The ticket was consumed.
	if resultat = b.service.VerifierCode(ticket, code, ScopeReinitialisation,
		"Voyage2026!"); resultat.Succes {
		t.Fatalf("le ticket devait être épuisé : %+v", resultat)
	}
}

// TestDemanderCodeLimitation checks the sending cap per identifier.
func TestDemanderCodeLimitation(t *testing.T) {
	b := nouveauBouchonTest(t)
	for i := 0; i < b.service.Config.EnvoisMax; i++ {
		b.moment = b.moment.Add(time.Second)
		if _, ticket := b.service.DemanderCode("l.martin", ScopeConsultation); ticket == "" {
			t.Fatalf("envoi %d refusé", i+1)
		}
	}
	message, ticket := b.service.DemanderCode("l.martin", ScopeConsultation)
	if ticket != "" || !strings.Contains(message, "Too many requests") {
		t.Fatalf("limitation : %q %q", message, ticket)
	}
}

// TestDemanderCodeEchecEnvoi checks that an SMTP failure leaves no usable
// code behind.
func TestDemanderCodeEchecEnvoi(t *testing.T) {
	b := nouveauBouchonTest(t)
	b.erreur = errors.New("smtp indisponible")

	message, ticket := b.service.DemanderCode("l.martin", ScopeReinitialisation)
	if ticket != "" || !strings.Contains(message, "could not be sent") {
		t.Fatalf("échec d'envoi : %q %q", message, ticket)
	}
}

// TestSoumettreDemande covers the input checks and the recording.
func TestSoumettreDemande(t *testing.T) {
	b := nouveauBouchonTest(t)

	cas := []struct {
		champs  map[string]string
		attendu string
	}{
		{map[string]string{"profil": "autre", "prenom": "Léa", "nom": "Martin"},
			"Choose a profile"},
		{map[string]string{"profil": ProfilEleve, "prenom": "", "nom": "Martin"},
			"first name and the last name are required"},
		{map[string]string{"profil": ProfilEleve, "prenom": "Léa", "nom": "Martin",
			"mail": "pas-une-adresse"}, "email address entered is invalid"},
	}
	for _, c := range cas {
		accepte, msg := b.service.SoumettreDemande(c.champs)
		if accepte || !strings.Contains(msg, c.attendu) {
			t.Errorf("champs %v : %v %q", c.champs, accepte, msg)
		}
	}

	accepte, msg := b.service.SoumettreDemande(map[string]string{
		"profil": ProfilEleve, "prenom": " Léa ", "nom": " Martin ",
		"mail": "lea.martin@college.fr", "classe": "6e A", "motif": "arrivée",
	})
	if !accepte || !strings.Contains(msg, "sent to the administrator") {
		t.Fatalf("demande : %v %q", accepte, msg)
	}
	demandes, err := b.service.ListerDemandes(StatutEnAttente)
	if err != nil || len(demandes) != 1 {
		t.Fatalf("demandes = %+v (%v)", demandes, err)
	}
	if demandes[0].Prenom != "Léa" || demandes[0].Nom != "Martin" {
		t.Fatalf("demande = %+v", demandes[0])
	}
}

// TestApprouverDemande covers the creation of the account, the uniqueness of
// the identifier and the notification.
func TestApprouverDemande(t *testing.T) {
	b := nouveauBouchonTest(t)
	b.service.AppConfig.IdentifiantFormatEleve = "prenom.nom"

	demande, err := b.store.CreerDemande(ProfilEleve, "Léa", "Martin",
		"", "6e A", "", b.moment)
	if err != nil {
		t.Fatal(err)
	}

	infos, err := b.service.ApprouverDemande(demande.ID)
	if err != nil {
		t.Fatalf("ApprouverDemande: %v", err)
	}
	if len(b.annuaire.comptes) != 1 {
		t.Fatalf("comptes créés = %+v", b.annuaire.comptes)
	}
	compte := b.annuaire.comptes[0]
	if compte.OU != "OU=Eleves,DC=college,DC=fr" || compte.Nom != "Léa Martin" ||
		compte.Famille != "Martin" || compte.Prenom != "Léa" {
		t.Fatalf("compte = %+v", compte)
	}
	if compte.Identifiant != "lea.martin" {
		t.Fatalf("identifiant = %q", compte.Identifiant)
	}
	if compte.UPN != "lea.martin@college.fr" {
		t.Fatalf("UPN = %q", compte.UPN)
	}
	// Address rebuilt from format_mail and the domain.
	if compte.Mail != "lea.martin@college.fr" {
		t.Fatalf("mail = %q", compte.Mail)
	}
	if infos["identifiant"] != "lea.martin" || infos["mot_de_passe"] == "" ||
		infos["dn"] != "cn=Léa Martin,OU=Eleves,DC=college,DC=fr" {
		t.Fatalf("infos = %+v", infos)
	}
	if len(b.envois) != 1 || b.envois[0].dest != "lea.martin@college.fr" {
		t.Fatalf("notification = %+v", b.envois)
	}
	if !strings.Contains(b.envois[0].corps, infos["mot_de_passe"]) {
		t.Fatal("le courriel doit contenir le mot de passe généré")
	}

	// The request is marked as approved.
	relue, _ := b.store.DemandeParID(demande.ID)
	if relue.Statut != StatutApprouvee || relue.TraitePar != "interface" {
		t.Fatalf("demande = %+v", relue)
	}

	// Second approval: refused.
	if _, err := b.service.ApprouverDemande(demande.ID); err == nil ||
		!strings.Contains(err.Error(), "already been processed") {
		t.Fatalf("double validation : %v", err)
	}
}

// TestApprouverDemandeIdentifiantUnique checks that an identifier already taken
// gets a suffix.
func TestApprouverDemandeIdentifiantUnique(t *testing.T) {
	b := nouveauBouchonTest(t)
	b.service.AppConfig.IdentifiantFormatEleve = "l.martin"

	demande, _ := b.store.CreerDemande(ProfilEleve, "Léa", "Martin", "", "", "", b.moment)
	infos, err := b.service.ApprouverDemande(demande.ID)
	if err != nil {
		t.Fatalf("ApprouverDemande: %v", err)
	}
	if infos["identifiant"] != "l.martin2" {
		t.Fatalf("identifiant = %q, attendu l.martin2", infos["identifiant"])
	}
}

// TestApprouverDemandeSansOU checks that a missing target OU blocks the
// approval.
func TestApprouverDemandeSansOU(t *testing.T) {
	b := nouveauBouchonTest(t)
	b.service.Config.OUAccueil = ""

	demande, _ := b.store.CreerDemande(ProfilEleve, "Léa", "Martin", "", "", "", b.moment)
	if _, err := b.service.ApprouverDemande(demande.ID); err == nil ||
		!strings.Contains(err.Error(), "target OU") {
		t.Fatalf("erreur = %v", err)
	}
}

// TestApprouverDemandeEchecAD checks that a creation failure in the directory
// returns a displayable message without marking the request as processed.
func TestApprouverDemandeEchecAD(t *testing.T) {
	b := nouveauBouchonTest(t)
	b.annuaire.errCreation = errors.New("LDAP indisponible")

	demande, _ := b.store.CreerDemande(ProfilEleve, "Léa", "Martin", "", "", "", b.moment)
	_, err := b.service.ApprouverDemande(demande.ID)
	if err == nil || !strings.Contains(err.Error(), "Cannot create the account") {
		t.Fatalf("erreur = %v", err)
	}
	relue, _ := b.store.DemandeParID(demande.ID)
	if relue.Statut != StatutEnAttente {
		t.Fatalf("demande = %+v", relue)
	}
}

// TestRefuserDemande checks the refusal and its logging.
func TestRefuserDemande(t *testing.T) {
	b := nouveauBouchonTest(t)
	demande, _ := b.store.CreerDemande(ProfilPersonnel, "Jean", "Durand", "", "", "", b.moment)

	if err := b.service.RefuserDemande(demande.ID, "doublon"); err != nil {
		t.Fatalf("RefuserDemande: %v", err)
	}
	relue, _ := b.store.DemandeParID(demande.ID)
	if relue.Statut != StatutRefusee || relue.Note != "doublon" {
		t.Fatalf("demande = %+v", relue)
	}
	if err := b.service.RefuserDemande(demande.ID, ""); err == nil ||
		!strings.Contains(err.Error(), "already been processed") {
		t.Fatalf("double refus : %v", err)
	}
	if err := b.service.RefuserDemande("inconnue", ""); err == nil ||
		!strings.Contains(err.Error(), "no longer exists") {
		t.Fatalf("demande inconnue : %v", err)
	}
}

// TestPolitiqueParProfil checks that the password policy follows the
// profile of the request.
func TestPolitiqueParProfil(t *testing.T) {
	b := nouveauBouchonTest(t)
	b.service.AppConfig.PolitiqueMDPEleve = models.PasswordPolicy{Longueur: 8}
	b.service.AppConfig.PolitiqueMDPPersonnel = models.PasswordPolicy{Longueur: 12}

	if got := b.service.politiqueProfil(ProfilEleve); got.Longueur != 8 {
		t.Errorf("élève = %d", got.Longueur)
	}
	if got := b.service.politiqueProfil(ProfilPersonnel); got.Longueur != 12 {
		t.Errorf("personnel = %d", got.Longueur)
	}

	// The verification policy follows `config.politique`.
	b.service.Config.Politique = ProfilPersonnel
	if got := b.service.politique(); got.Longueur != 12 {
		t.Errorf("vérification = %d", got.Longueur)
	}
}

// TestScopeValideNormalise checks that an unknown scope falls back to the
// reset.
func TestScopeValideNormalise(t *testing.T) {
	if got := scopeValide("n'importe quoi"); got != ScopeReinitialisation {
		t.Errorf("scope = %q", got)
	}
	if got := scopeValide(ScopeConsultation); got != ScopeConsultation {
		t.Errorf("scope = %q", got)
	}
}

// TestMasquerMail checks that a logged address only keeps the domain.
func TestMasquerMail(t *testing.T) {
	if got := masquerMail("lea.martin@college.fr"); got != "…@college.fr" {
		t.Errorf("masquerMail = %q", got)
	}
	if got := masquerMail("sans-arobase"); got != "-" {
		t.Errorf("masquerMail = %q", got)
	}
	if got := masquerMail("lea@"); got != "-" {
		t.Errorf("masquerMail = %q", got)
	}
}

// TestIdentifiantUniqueErreur checks the error message when no
// free identifier is found.
func TestIdentifiantUniqueErreur(t *testing.T) {
	b := nouveauBouchonTest(t)
	for i := 1; i <= 101; i++ {
		b.annuaire.existants[fmt.Sprintf("dup%d", i)] = true
	}
	b.annuaire.existants["dup"] = true
	_, err := b.service.identifiantUnique("dup")
	if err == nil || !strings.Contains(err.Error(), "Cannot generate a unique identifier") {
		t.Fatalf("erreur = %v", err)
	}
}
