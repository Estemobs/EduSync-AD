// Package multisite handles multi-domain / multi-site (M25).
//
// A single EduSync AD can drive several directories (several
// schools, domains or forests). The domain profiles (label, domain
// name, controller, login identifier and, on explicit request, the
// matching password) are gathered in domaines.json.
//
// This file is encrypted with the local AES-256 key (secret.key) and written
// with 0600 permissions: it may hold credentials. It stays local to the
// administrator's computer and is never sent anywhere. The format ({version,
// payload} envelope + encryption per field) is identical to the Python version
// (src/edusync_ad/core/multisite.py).
package multisite

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/estemobs/EduSync-AD/internal/crypto"
)

// VersionFormat is the version of the domaines.json file.
const VersionFormat = 1

// NomFichier is the name of the sites file, shared with Python.
const NomFichier = "domaines.json"

// NomFichierCle is the name of the local key file (secret.key).
const NomFichierCle = "secret.key"

// NomFichierHerite is the remembered connection file (M9) migrated by M25.
const NomFichierHerite = "connection.local.json"

// domaineRe validates a DNS domain name (simplified RFC 1123).
var domaineRe = regexp.MustCompile(
	`^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)*$`,
)

// MultisiteError reports an unreadable domaines.json file (corrupted, key
// lost, unknown format).
type MultisiteError struct{ Message string }

// Error implements error.
func (e *MultisiteError) Error() string { return e.Message }

// ProfilDomaine describes a domain/forest managed by the application.
type ProfilDomaine struct {
	ID                string `json:"id"`
	Label             string `json:"label"`
	Domain            string `json:"domain"`
	Controller        string `json:"controller"`
	Username          string `json:"username"`
	Password          string `json:"password"`
	RememberPassword  bool   `json:"remember_password"`
	VerifyCertificate bool   `json:"verify_certificate"`
	CACertPath        string `json:"ca_cert_path"`
}

// DisplayName returns the readable label of the site.
func (p ProfilDomaine) DisplayName() string {
	if strings.TrimSpace(p.Label) != "" {
		return p.Label + " — " + p.Domain
	}
	return p.Domain
}

// StoredPassword returns the password kept, or empty if the user did not
// have it remembered.
func (p ProfilDomaine) StoredPassword() string {
	if p.RememberPassword {
		return p.Password
	}
	return ""
}

// Validate returns the error messages (empty = valid profile).
func (p ProfilDomaine) Validate() []string {
	var erreurs []string
	if strings.TrimSpace(p.Label) == "" {
		erreurs = append(erreurs, "Le libellé du site est obligatoire.")
	}
	domaine := strings.TrimSpace(p.Domain)
	if domaine == "" {
		erreurs = append(erreurs, "Le nom de domaine est obligatoire.")
	} else if !domaineRe.MatchString(domaine) {
		erreurs = append(erreurs, fmt.Sprintf("Nom de domaine invalide : « %s ».", p.Domain))
	}
	if p.RememberPassword && p.Password == "" {
		erreurs = append(erreurs, "Le mot de passe à mémoriser est vide.")
	}
	return erreurs
}

// Sanitized returns a copy ready to be written to disk (password
// dropped if not remembered, domain normalized).
func (p ProfilDomaine) Sanitized() ProfilDomaine {
	return ProfilDomaine{
		ID:                p.ID,
		Label:             strings.TrimSpace(p.Label),
		Domain:            strings.ToLower(strings.TrimSpace(p.Domain)),
		Controller:        strings.TrimSpace(p.Controller),
		Username:          strings.TrimSpace(p.Username),
		Password:          p.StoredPassword(),
		RememberPassword:  p.RememberPassword,
		VerifyCertificate: p.VerifyCertificate,
		CACertPath:        strings.TrimSpace(p.CACertPath),
	}
}

// SitesPath returns the default path of the sites file.
func SitesPath() (string, error) {
	dir, err := config.ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, NomFichier), nil
}

// clePathParDefaut returns the path of the local key.
func clePathParDefaut() (string, error) {
	dir, err := config.ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, NomFichierCle), nil
}

// nouvelID generates a unique site identifier (8 hexadecimal characters).
func nouvelID(existants []ProfilDomaine) string {
	pris := map[string]bool{}
	for _, p := range existants {
		pris[p.ID] = true
	}
	for {
		buf := make([]byte, 4)
		if _, err := rand.Read(buf); err != nil {
			continue
		}
		candidat := hex.EncodeToString(buf)
		if !pris[candidat] {
			return candidat
		}
	}
}

// NewSiteID returns a site identifier that does not clash with
// the existing identifiers.
func NewSiteID(existants []ProfilDomaine) string {
	return nouvelID(existants)
}

// NouveauProfil builds a domain profile with a generated identifier.
func NouveauProfil(label, domain string, options ...OptionProfil) ProfilDomaine {
	profil := ProfilDomaine{
		ID:                nouvelID(nil),
		Label:             label,
		Domain:            domain,
		VerifyCertificate: true,
	}
	for _, option := range options {
		option(&profil)
	}
	return profil
}

// OptionProfil modifies a profile when it is built.
type OptionProfil func(*ProfilDomaine)

// AvecControleur sets the controller of the profile.
func AvecControleur(controleur string) OptionProfil {
	return func(p *ProfilDomaine) { p.Controller = controleur }
}

// AvecIdentifiant sets the login identifier.
func AvecIdentifiant(utilisateur string) OptionProfil {
	return func(p *ProfilDomaine) { p.Username = utilisateur }
}

// AvecMotDePasse sets the password and the option to remember it.
func AvecMotDePasse(motDePasse string, memoriser bool) OptionProfil {
	return func(p *ProfilDomaine) {
		p.Password = motDePasse
		p.RememberPassword = memoriser
	}
}

// AvecVerificationCertificat turns the certificate verification on/off.
func AvecVerificationCertificat(verifier bool) OptionProfil {
	return func(p *ProfilDomaine) { p.VerifyCertificate = verifier }
}

// AvecCACert sets the path of the authority certificate.
func AvecCACert(chemin string) OptionProfil {
	return func(p *ProfilDomaine) { p.CACertPath = chemin }
}

// AvecID forces the identifier of the profile.
func AvecID(id string) OptionProfil {
	return func(p *ProfilDomaine) { p.ID = id }
}

// AvecExistants provides the existing profiles to generate a unique identifier.
func AvecExistants(existants []ProfilDomaine) OptionProfil {
	return func(p *ProfilDomaine) { p.ID = nouvelID(existants) }
}

// chargerCle returns the local encryption key (created if missing).
func chargerCle(clePath string) ([]byte, error) {
	if clePath == "" {
		defaut, err := clePathParDefaut()
		if err != nil {
			return nil, err
		}
		clePath = defaut
	}
	return crypto.LoadOrCreateKey(clePath)
}

// ChargerSites loads domaines.json. Returns an empty list if the file is
// missing; a *MultisiteError if the file is unreadable.
func ChargerSites(chemin, clePath string) ([]ProfilDomaine, error) {
	if chemin == "" {
		defaut, err := SitesPath()
		if err != nil {
			return nil, err
		}
		chemin = defaut
	}
	if _, err := os.Stat(chemin); errors.Is(err, os.ErrNotExist) {
		return []ProfilDomaine{}, nil
	}
	cle, err := chargerCle(clePath)
	if err != nil {
		return nil, &MultisiteError{Message: fmt.Sprintf("domaines.json illisible : %v", err)}
	}

	donnees, err := os.ReadFile(chemin)
	if err != nil {
		return nil, &MultisiteError{Message: fmt.Sprintf("domaines.json illisible : %v", err)}
	}
	var enveloppe struct {
		Version *int   `json:"version"`
		Payload string `json:"payload"`
	}
	if err := json.Unmarshal(donnees, &enveloppe); err != nil {
		return nil, &MultisiteError{Message: fmt.Sprintf("domaines.json illisible : %v", err)}
	}
	version := VersionFormat
	if enveloppe.Version != nil {
		version = *enveloppe.Version
	}
	if version != VersionFormat {
		return nil, &MultisiteError{Message: fmt.Sprintf("Version de fichier de domaines non gérée : %d", version)}
	}
	clair, err := crypto.Decrypt(cle, enveloppe.Payload)
	if err != nil {
		return nil, &MultisiteError{Message: fmt.Sprintf("domaines.json illisible : %v", err)}
	}
	return profilsDepuisPayload([]byte(clair))
}

// profilsDepuisPayload decodes the list of profiles (identifiers completed).
func profilsDepuisPayload(donnees []byte) ([]ProfilDomaine, error) {
	var bruts []map[string]any
	if err := json.Unmarshal(donnees, &bruts); err != nil {
		return nil, &MultisiteError{Message: fmt.Sprintf("domaines.json illisible : %v", err)}
	}
	profils := make([]ProfilDomaine, 0, len(bruts))
	for _, brut := range bruts {
		profil := ProfilDomaine{
			ID:                chaine(brut["id"]),
			Label:             chaine(brut["label"]),
			Domain:            chaine(brut["domain"]),
			Controller:        chaine(brut["controller"]),
			Username:          chaine(brut["username"]),
			Password:          chaine(brut["password"]),
			RememberPassword:  booleen(brut["remember_password"]),
			VerifyCertificate: booleenDefaut(brut["verify_certificate"], true),
			CACertPath:        chaine(brut["ca_cert_path"]),
		}
		if profil.ID == "" {
			profil.ID = nouvelID(profils)
		}
		profils = append(profils, profil)
	}
	return profils, nil
}

// chaine returns a value as a string (empty if missing).
func chaine(valeur any) string {
	if valeur == nil {
		return ""
	}
	if s, ok := valeur.(string); ok {
		return s
	}
	return fmt.Sprint(valeur)
}

// booleen returns a value as a boolean (false if missing).
func booleen(valeur any) bool {
	b, _ := valeur.(bool)
	return b
}

// booleenDefaut returns a value as a boolean, with a default value if
// missing (nil).
func booleenDefaut(valeur any, defaut bool) bool {
	if valeur == nil {
		return defaut
	}
	b, ok := valeur.(bool)
	if !ok {
		return defaut
	}
	return b
}

// SauvegarderSites writes the encrypted domaines.json, 0600 permissions.
func SauvegarderSites(profils []ProfilDomaine, chemin, clePath string) error {
	if chemin == "" {
		defaut, err := SitesPath()
		if err != nil {
			return err
		}
		chemin = defaut
	}
	cle, err := chargerCle(clePath)
	if err != nil {
		return err
	}

	nettoyes := make([]ProfilDomaine, 0, len(profils))
	for _, profil := range profils {
		nettoyes = append(nettoyes, profil.Sanitized())
	}
	blob, err := json.Marshal(nettoyes)
	if err != nil {
		return fmt.Errorf("multisite: encodage des profils: %w", err)
	}
	jeton, err := crypto.Encrypt(cle, string(blob))
	if err != nil {
		return fmt.Errorf("multisite: chiffrement: %w", err)
	}
	enveloppe, err := json.Marshal(map[string]any{"version": VersionFormat, "payload": jeton})
	if err != nil {
		return fmt.Errorf("multisite: encodage de l'enveloppe: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(chemin), 0o700); err != nil {
		return fmt.Errorf("multisite: création du dossier: %w", err)
	}
	if err := os.WriteFile(chemin, enveloppe, 0o600); err != nil {
		return fmt.Errorf("multisite: écriture %s: %w", chemin, err)
	}
	// os.WriteFile does not enforce the permissions of an existing file.
	_ = os.Chmod(chemin, 0o600)
	return nil
}

// TrouverProfil returns the profile whose identifier is siteID (nil if missing).
func TrouverProfil(profils []ProfilDomaine, siteID string) *ProfilDomaine {
	if siteID == "" {
		return nil
	}
	for i := range profils {
		if profils[i].ID == siteID {
			return &profils[i]
		}
	}
	return nil
}

// ProfilPourDomaine returns the profile matching a domain name (nil if
// missing), case-insensitive comparison.
func ProfilPourDomaine(profils []ProfilDomaine, domain string) *ProfilDomaine {
	if strings.TrimSpace(domain) == "" {
		return nil
	}
	voulu := strings.ToLower(strings.TrimSpace(domain))
	for i := range profils {
		if strings.ToLower(strings.TrimSpace(profils[i].Domain)) == voulu {
			return &profils[i]
		}
	}
	return nil
}

// connexionHeritee describes connection.local.json (M9), fields encrypted one by one.
type connexionHeritee struct {
	Domaine     string
	Controleur  string
	Utilisateur string
	MotDePasse  string
	aMotDePasse bool
}

// chargerConnexionHeritee reads connection.local.json (each field encrypted).
func chargerConnexionHeritee(chemin, clePath string) *connexionHeritee {
	if chemin == "" {
		defaut, err := config.ConfigDir()
		if err != nil {
			return nil
		}
		chemin = filepath.Join(defaut, NomFichierHerite)
	}
	if _, err := os.Stat(chemin); err != nil {
		return nil
	}
	cle, err := chargerCle(clePath)
	if err != nil {
		return nil
	}
	donnees, err := os.ReadFile(chemin)
	if err != nil {
		return nil
	}
	var payload map[string]string
	if err := json.Unmarshal(donnees, &payload); err != nil {
		return nil
	}
	connexion := &connexionHeritee{}
	for champ, jeton := range payload {
		valeur, err := crypto.Decrypt(cle, jeton)
		if err != nil {
			return nil
		}
		switch champ {
		case "domaine":
			connexion.Domaine = valeur
		case "controleur":
			connexion.Controleur = valeur
		case "utilisateur":
			connexion.Utilisateur = valeur
		case "mot_de_passe":
			connexion.MotDePasse = valeur
			connexion.aMotDePasse = true
		}
	}
	return connexion
}

// ImporterConnexionHeritee migrates connection.local.json (M9). Returns nil if
// there is nothing to migrate (missing file, domain already present or empty).
func ImporterConnexionHeritee(chemin, clePath, cheminHerite string) (*ProfilDomaine, error) {
	herite := chargerConnexionHeritee(cheminHerite, clePath)
	if herite == nil || strings.TrimSpace(herite.Domaine) == "" {
		return nil, nil
	}
	existants, err := ChargerSites(chemin, clePath)
	if err != nil {
		return nil, err
	}
	if ProfilPourDomaine(existants, herite.Domaine) != nil {
		return nil, nil
	}
	profil := NouveauProfil(herite.Domaine, herite.Domaine,
		AvecControleur(herite.Controleur),
		AvecIdentifiant(herite.Utilisateur),
		AvecMotDePasse(herite.MotDePasse, herite.aMotDePasse),
		AvecExistants(existants),
	)
	return &profil, nil
}

// AssurerSites loads the sites, and migrates the remembered connection if the
// file is empty. Never returns a blocking error: an unreadable file is
// simply ignored.
func AssurerSites(chemin, clePath, cheminHerite string, journal func(string)) []ProfilDomaine {
	profils, err := ChargerSites(chemin, clePath)
	if err != nil {
		if journal != nil {
			journal("Fichier de domaines ignoré : " + err.Error())
		}
		return []ProfilDomaine{}
	}
	if len(profils) > 0 {
		return profils
	}
	herite, err := ImporterConnexionHeritee(chemin, clePath, cheminHerite)
	if err != nil {
		if journal != nil {
			journal("Fichier de domaines ignoré : " + err.Error())
		}
		return []ProfilDomaine{}
	}
	if herite == nil {
		return []ProfilDomaine{}
	}
	if err := SauvegarderSites([]ProfilDomaine{*herite}, chemin, clePath); err != nil {
		if journal != nil {
			journal("Impossible d'enregistrer le site migré : " + err.Error())
		}
	}
	return []ProfilDomaine{*herite}
}
