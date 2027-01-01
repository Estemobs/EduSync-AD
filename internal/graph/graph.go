// Package graph provides a Microsoft Graph / Microsoft Entra ID client (M19).
//
// Connection through an app registration (client identifier) with OAuth2
// client_credentials, with two authentication modes:
//
//   - "secret": classic client_secret;
//   - "certificate": RS256-signed JWT client_assertion (PEM key + certificate).
//
// The secret is encrypted on disk (AES-GCM, local key through crypto), never
// stored in clear text. Every request goes through Client.Request, which
// centralizes the access token (cached), the @odata.nextLink pagination and
// the translation of Graph errors into GraphError (429 rate limits included).
//
// The format of the m365.json file and the logic follow
// src/edusync_ad/core/graph.py to stay compatible with Python.
package graph

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/estemobs/EduSync-AD/internal/config"
	edcrypto "github.com/estemobs/EduSync-AD/internal/crypto"
)

const (
	// GraphBaseURL is the root of the Microsoft Graph v1.0 API.
	GraphBaseURL = "https://graph.microsoft.com/v1.0"
	// LoginBaseURL is the root of the OAuth2 endpoint.
	LoginBaseURL = "https://login.microsoftonline.com"
	// GraphScope is the requested scope (application permissions).
	GraphScope = "https://graph.microsoft.com/.default"
	// ClientAssertionType is the JWT assertion type for certificate authentication.
	ClientAssertionType = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer"

	// FichierConfig is the name of the Microsoft 365 configuration file.
	FichierConfig = "m365.json"
	// FichierCle is the name of the local key file (encryption of the secret).
	FichierCle = "secret.key"

	// DefaultTimeout is the timeout per HTTP request (seconds).
	DefaultTimeout = 25
	// TokenMargin is the margin (seconds) before expiry to refresh the token.
	TokenMargin = 60
)

// UserFields is the list of user fields requested from Graph.
const UserFields = "id,userPrincipalName,displayName,givenName,surname,mail,accountEnabled,usageLocation"

// GroupFields is the list of group fields requested from Graph.
const GroupFields = "id,displayName,mailNickname,mail,groupTypes,securityEnabled"

// GraphError is an error returned by Microsoft Graph or by the OAuth2
// endpoint.
type GraphError struct {
	Message string
	Status  int
	Code    string
}

// Error implements error.
func (e *GraphError) Error() string { return e.Message }

// Config describes the connection settings for Microsoft Entra ID.
type Config struct {
	TenantID        string `json:"tenant_id"`
	ClientID        string `json:"client_id"`
	ClientSecret    string `json:"-"`
	AuthMode        string `json:"auth_mode"` // "secret" | "certificate"
	CertificatePath string `json:"certificate_path"`
	UsageLocation   string `json:"usage_location"`
}

// ConfigParDefaut returns a configuration with the default values.
func ConfigParDefaut() Config {
	return Config{AuthMode: "secret", UsageLocation: "FR"}
}

// TokenURL builds the URL of the tenant's OAuth2 endpoint.
func (c Config) TokenURL() string {
	return fmt.Sprintf("%s/%s/oauth2/v2.0/token", LoginBaseURL, c.TenantID)
}

// Validate checks the consistency of the configuration.
func (c Config) Validate() []string {
	var erreurs []string
	locataire := strings.TrimSpace(c.TenantID)
	if locataire == "" {
		erreurs = append(erreurs, "L'identifiant de locataire (tenant ID) est vide.")
	} else if len(locataire) != 36 {
		erreurs = append(erreurs, "Le tenant ID doit être un GUID (ex : 00000000-0000-0000-0000-000000000000).")
	}
	if strings.TrimSpace(c.ClientID) == "" {
		erreurs = append(erreurs, "L'identifiant d'application (client ID) est vide.")
	}
	if c.AuthMode == "certificate" {
		if strings.TrimSpace(c.CertificatePath) == "" {
			erreurs = append(erreurs, "Le chemin du fichier de certificat (PEM) est vide.")
		} else if _, err := os.Stat(expandHome(c.CertificatePath)); err != nil {
			erreurs = append(erreurs, fmt.Sprintf("Fichier introuvable : %s", c.CertificatePath))
		}
	} else if strings.TrimSpace(c.ClientSecret) == "" {
		erreurs = append(erreurs, "Le secret client est vide.")
	}
	if len(strings.TrimSpace(c.UsageLocation)) != 2 {
		erreurs = append(erreurs, "La localisation d'usage doit être un code pays ISO 2 (ex : FR).")
	}
	return erreurs
}

// expandHome expands a path starting with "~".
func expandHome(chemin string) string {
	if chemin == "~" || strings.HasPrefix(chemin, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(chemin, "~"))
		}
	}
	return chemin
}

// ToDict returns the JSON representation of the configuration. The secret is
// only included (encrypted) if includeSecret is true.
func (c Config) ToDict(includeSecret bool) map[string]any {
	donnees := map[string]any{
		"tenant_id":        c.TenantID,
		"client_id":        c.ClientID,
		"auth_mode":        c.AuthMode,
		"certificate_path": c.CertificatePath,
		"usage_location":   c.UsageLocation,
	}
	if includeSecret {
		donnees["client_secret_enc"] = scellerSecret(c.ClientSecret)
	}
	return donnees
}

// ConfigDepuisDict builds a configuration from a JSON representation.
func ConfigDepuisDict(donnees map[string]any) Config {
	cfg := ConfigParDefaut()
	cfg.TenantID = Chaine(donnees["tenant_id"])
	cfg.ClientID = Chaine(donnees["client_id"])
	cfg.ClientSecret = descellerSecret(Chaine(donnees["client_secret_enc"]))
	if mode := Chaine(donnees["auth_mode"]); mode != "" {
		cfg.AuthMode = mode
	}
	cfg.CertificatePath = Chaine(donnees["certificate_path"])
	if lieu := Chaine(donnees["usage_location"]); lieu != "" {
		cfg.UsageLocation = lieu
	}
	return cfg
}

// Chaine returns the value as a string (empty if missing).
func Chaine(valeur any) string {
	if valeur == nil {
		return ""
	}
	if s, ok := valeur.(string); ok {
		return s
	}
	return fmt.Sprint(valeur)
}

// ─── Encryption of the client secret ──────────────────────────────────────

// cheminCle returns the path of the secret.key file shared with Python.
func cheminCle() string {
	if dir, err := config.ConfigDir(); err == nil {
		return filepath.Join(dir, FichierCle)
	}
	return FichierCle
}

// scellerSecret encrypts the secret (empty string if the key is unavailable:
// never blocking, consistent with Python).
func scellerSecret(secret string) string {
	if secret == "" {
		return ""
	}
	cle, err := edcrypto.LoadOrCreateKey(cheminCle())
	if err != nil {
		return ""
	}
	jeton, err := edcrypto.Encrypt(cle, secret)
	if err != nil {
		return ""
	}
	return jeton
}

// descellerSecret decrypts the secret (empty string if the key has changed).
func descellerSecret(jeton string) string {
	if jeton == "" {
		return ""
	}
	cle, err := edcrypto.LoadOrCreateKey(cheminCle())
	if err != nil {
		return ""
	}
	secret, err := edcrypto.Decrypt(cle, jeton)
	if err != nil {
		return ""
	}
	return secret
}

// DossierConfig returns the configuration folder shared with Python.
func DossierConfig() (string, error) {
	return config.ConfigDir()
}

// ChargerConfig reads the M365 configuration (default if missing or unreadable).
func ChargerConfig(chemin string) Config {
	if chemin == "" {
		dir, err := DossierConfig()
		if err != nil {
			return ConfigParDefaut()
		}
		chemin = filepath.Join(dir, FichierConfig)
	}
	donnees, err := os.ReadFile(chemin)
	if err != nil {
		return ConfigParDefaut()
	}
	var brut map[string]any
	if err := json.Unmarshal(donnees, &brut); err != nil {
		return ConfigParDefaut()
	}
	return ConfigDepuisDict(brut)
}

// SauvegarderConfig writes the M365 configuration (encrypted secret, indented JSON).
func SauvegarderConfig(chemin string, cfg Config) error {
	if chemin == "" {
		dir, err := DossierConfig()
		if err != nil {
			return err
		}
		chemin = filepath.Join(dir, FichierConfig)
	}
	if err := os.MkdirAll(filepath.Dir(chemin), 0o755); err != nil {
		return fmt.Errorf("graph: création du dossier de configuration: %w", err)
	}
	f, err := os.Create(chemin)
	if err != nil {
		return fmt.Errorf("graph: écriture %s: %w", chemin, err)
	}
	defer func() { _ = f.Close() }()
	enc := json.NewEncoder(f)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(cfg.ToDict(true)); err != nil {
		return fmt.Errorf("graph: encodage JSON: %w", err)
	}
	return nil
}

// ─── Client ───────────────────────────────────────────────────────────────

// Doer runs an HTTP request (can be injected for the tests).
type Doer func(req *http.Request) (*http.Response, error)

// Client accesses Microsoft Graph with a cached token.
type Client struct {
	Config  Config
	doer    Doer
	timeout time.Duration
	now     func() float64

	mu             sync.Mutex
	token          string
	tokenExpiresAt float64
}

// NewClient builds a Graph client using the default HTTP transport.
func NewClient(cfg Config) *Client {
	client := &http.Client{Timeout: DefaultTimeout * time.Second}
	return &Client{
		Config:  cfg,
		doer:    client.Do,
		timeout: DefaultTimeout * time.Second,
		now:     func() float64 { return float64(time.Now().UnixNano()) / 1e9 },
	}
}

// NewClientAvecDoer builds a Graph client with an injected transport
// (used by the tests).
func NewClientAvecDoer(cfg Config, doer Doer, now func() float64, timeout time.Duration) *Client {
	if now == nil {
		now = func() float64 { return float64(time.Now().UnixNano()) / 1e9 }
	}
	if timeout <= 0 {
		timeout = DefaultTimeout * time.Second
	}
	return &Client{Config: cfg, doer: doer, timeout: timeout, now: now}
}

// b64url encodes to base64url without padding.
func b64url(donnees []byte) string {
	return base64.RawURLEncoding.EncodeToString(donnees)
}

// errorFromPayload translates a Graph/OAuth2 error into a GraphError.
func errorFromPayload(payload []byte, status int) *GraphError {
	message, code := "", ""
	var donnees map[string]any
	if err := json.Unmarshal(payload, &donnees); err == nil {
		var errPart map[string]any
		if brut, ok := donnees["error"].(map[string]any); ok {
			errPart = brut
		} else {
			errPart = donnees
		}
		message = Chaine(errPart["message"])
		code = Chaine(errPart["code"])
	}
	if message == "" && len(payload) > 0 {
		message = string(tronquer(payload, 300))
	}
	switch status {
	case 429:
		message = "Limite de débit Graph atteinte (429) — réessayez plus tard. " + message
	case 401, 403:
		message = "Accès refusé — vérifiez les permissions (Application) de l'app " +
			"registration et les rôles attribués. " + message
	}
	if strings.TrimSpace(message) == "" {
		message = fmt.Sprintf("Erreur Graph (HTTP %d).", status)
	}
	return &GraphError{Message: strings.TrimSpace(message), Status: status, Code: code}
}

// tronquer returns the first n bytes.
func tronquer(donnees []byte, n int) []byte {
	if len(donnees) <= n {
		return donnees
	}
	return donnees[:n]
}

// assertClient builds the JWT client_assertion (RS256).
func (c *Client) assertClient() (string, error) {
	raw, err := os.ReadFile(expandHome(c.Config.CertificatePath))
	if err != nil {
		return "", &GraphError{Message: fmt.Sprintf("Certificat/clé PEM illisible : %v", err)}
	}
	signer, err := chargerClePrivee(raw)
	if err != nil {
		return "", &GraphError{Message: fmt.Sprintf("Certificat/clé PEM illisible : %v", err)}
	}

	entete := map[string]any{"alg": "RS256", "typ": "JWT"}
	if cert, err := chargerCertificat(raw); err == nil {
		empreinte := sha1.Sum(cert.Raw)
		entete["x5t"] = b64url(empreinte[:])
	}

	maintenant := int64(c.now())
	charge := map[string]any{
		"aud": c.Config.TokenURL(),
		"iss": c.Config.ClientID,
		"sub": c.Config.ClientID,
		"jti": jetonAleatoire(),
		"iat": maintenant,
		"nbf": maintenant,
		"exp": maintenant + 600,
	}
	enteteJSON, err := json.Marshal(entete)
	if err != nil {
		return "", &GraphError{Message: fmt.Sprintf("Échec de signature du jeton : %v", err)}
	}
	chargeJSON, err := json.Marshal(charge)
	if err != nil {
		return "", &GraphError{Message: fmt.Sprintf("Échec de signature du jeton : %v", err)}
	}
	signInput := b64url(enteteJSON) + "." + b64url(chargeJSON)
	somme := sha256.Sum256([]byte(signInput))
	signature, err := signer.Sign(rand.Reader, somme[:], crypto.SHA256)
	if err != nil {
		return "", &GraphError{Message: fmt.Sprintf("Échec de signature du jeton : %v", err)}
	}
	return signInput + "." + b64url(signature), nil
}

// chargerClePrivee decodes a PEM private key (PKCS#8, PKCS#1 or EC).
func chargerClePrivee(raw []byte) (crypto.Signer, error) {
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, errors.New("bloc PEM introuvable")
	}
	if cle, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		if signer, ok := cle.(crypto.Signer); ok {
			return signer, nil
		}
	}
	if cle, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return cle, nil
	}
	if cle, err := x509.ParseECPrivateKey(block.Bytes); err == nil {
		return cle, nil
	}
	return nil, errors.New("clé privée PEM illisible")
}

// chargerCertificat decodes the first PEM certificate of the file.
func chargerCertificat(raw []byte) (*x509.Certificate, error) {
	for bloque, reste := pem.Decode(raw); bloque != nil; bloque, reste = pem.Decode(reste) {
		if bloque.Type != "CERTIFICATE" {
			continue
		}
		return x509.ParseCertificate(bloque.Bytes)
	}
	return nil, errors.New("certificat PEM introuvable")
}

// jetonAleatoire returns a unique token identifier (hexadecimal).
func jetonAleatoire() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return fmt.Sprintf("%x", buf)
}

// tokenData builds the body of the token request.
func (c *Client) tokenData() (url.Values, error) {
	donnees := url.Values{
		"grant_type": {"client_credentials"},
		"client_id":  {c.Config.ClientID},
		"scope":      {GraphScope},
	}
	if c.Config.AuthMode == "certificate" {
		assertion, err := c.assertClient()
		if err != nil {
			return nil, err
		}
		donnees.Set("client_assertion_type", ClientAssertionType)
		donnees.Set("client_assertion", assertion)
	} else {
		donnees.Set("client_secret", c.Config.ClientSecret)
	}
	return donnees, nil
}

// GetToken returns an access token (cached, refreshed if expired).
func (c *Client) GetToken(force bool) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !force && c.token != "" && c.now() < c.tokenExpiresAt-TokenMargin {
		return c.token, nil
	}

	if erreurs := c.Config.Validate(); len(erreurs) > 0 {
		return "", &GraphError{Message: "Configuration incomplète :\n- " + strings.Join(erreurs, "\n- ")}
	}

	donnees, err := c.tokenData()
	if err != nil {
		return "", err
	}
	req, err := http.NewRequest(http.MethodPost, c.Config.TokenURL(), strings.NewReader(donnees.Encode()))
	if err != nil {
		return "", &GraphError{Message: fmt.Sprintf("Requête d'authentification invalide : %v", err)}
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	status, payload, err := c.call(req)
	if err != nil {
		return "", err
	}
	if status >= 400 {
		return "", errorFromPayload(payload, status)
	}
	var reponse map[string]any
	if err := json.Unmarshal(payload, &reponse); err != nil {
		return "", &GraphError{Message: "Réponse d'authentification illisible."}
	}
	token := Chaine(reponse["access_token"])
	if token == "" {
		return "", &GraphError{Message: "Aucun jeton d'accès retourné par Microsoft."}
	}
	expiresIn := float64(3600)
	if v, ok := reponse["expires_in"].(float64); ok {
		expiresIn = v
	}
	c.token = token
	c.tokenExpiresAt = c.now() + expiresIn
	return c.token, nil
}

// call runs an HTTP request and returns (status, body).
func (c *Client) call(req *http.Request) (int, []byte, error) {
	resp, err := c.doer(req)
	if err != nil {
		if ue, ok := err.(*url.Error); ok {
			return 0, nil, &GraphError{Message: fmt.Sprintf("Connexion impossible : %v", ue.Err)}
		}
		return 0, nil, &GraphError{Message: fmt.Sprintf("Connexion impossible : %v", err)}
	}
	defer func() { _ = resp.Body.Close() }()
	payload, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, nil, &GraphError{Message: fmt.Sprintf("Erreur réseau : %v", err)}
	}
	status := resp.StatusCode
	if status == 0 {
		status = 200
	}
	return status, payload, nil
}

// OptionsRequest describes the options of a Graph request.
type OptionsRequest struct {
	Data        any
	Raw         []byte
	ContentType string
	Absolute    bool
}

// Request runs an authenticated request to Graph and returns the decoded JSON.
func (c *Client) Request(method, path string, opts OptionsRequest) (any, error) {
	urlCible := path
	if !opts.Absolute {
		urlCible = GraphBaseURL + path
	}

	var corps []byte
	if opts.Raw != nil {
		corps = opts.Raw
	} else if opts.Data != nil {
		encode, err := json.Marshal(opts.Data)
		if err != nil {
			return nil, &GraphError{Message: fmt.Sprintf("Encodage JSON impossible : %v", err)}
		}
		corps = encode
	}

	token, err := c.GetToken(false)
	if err != nil {
		return nil, err
	}

	var lecteur io.Reader
	if corps != nil {
		lecteur = bytes.NewReader(corps)
	}
	req, err := http.NewRequest(strings.ToUpper(method), urlCible, lecteur)
	if err != nil {
		return nil, &GraphError{Message: fmt.Sprintf("Requête invalide : %v", err)}
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if corps != nil {
		typeContenu := opts.ContentType
		if typeContenu == "" {
			typeContenu = "application/json"
		}
		req.Header.Set("Content-Type", typeContenu)
	}

	status, payload, err := c.call(req)
	if err != nil {
		return nil, err
	}
	if status >= 400 {
		return nil, errorFromPayload(payload, status)
	}
	if len(payload) == 0 {
		return map[string]any{}, nil
	}
	var reponse any
	if err := json.Unmarshal(payload, &reponse); err != nil {
		return nil, &GraphError{Message: fmt.Sprintf("Réponse JSON illisible (HTTP %d).", status)}
	}
	return reponse, nil
}

// getAll follows the @odata.nextLink pagination and returns all the items.
func (c *Client) getAll(path string) ([]map[string]any, error) {
	resultats := []map[string]any{}
	urlCourante := GraphBaseURL + path
	for urlCourante != "" {
		page, err := c.Request(http.MethodGet, urlCourante, OptionsRequest{Absolute: true})
		if err != nil {
			return nil, err
		}
		objet, ok := page.(map[string]any)
		if !ok {
			break
		}
		if valeurs, ok := objet["value"].([]any); ok {
			for _, v := range valeurs {
				if entree, ok := v.(map[string]any); ok {
					resultats = append(resultats, entree)
				}
			}
		}
		urlCourante = Chaine(objet["@odata.nextLink"])
	}
	return resultats, nil
}

// mapObjet converts a JSON response to a map (empty if another type).
func mapObjet(reponse any) map[string]any {
	if objet, ok := reponse.(map[string]any); ok {
		return objet
	}
	return map[string]any{}
}

// ─── Organisation / utilisateurs ──────────────────────────────────────────

// Organization returns the tenant information.
func (c *Client) Organization() (map[string]any, error) {
	reponse, err := c.Request(http.MethodGet, "/organization", OptionsRequest{})
	if err != nil {
		return nil, err
	}
	objet := mapObjet(reponse)
	if valeurs, ok := objet["value"].([]any); ok && len(valeurs) > 0 {
		if premier, ok := valeurs[0].(map[string]any); ok {
			return premier, nil
		}
	}
	return map[string]any{}, nil
}

// ListUsers returns the accounts of the tenant (all pages).
func (c *Client) ListUsers() ([]map[string]any, error) {
	return c.getAll(fmt.Sprintf("/users?$select=%s&$top=999", UserFields))
}

// GetUser returns an account by identifier or UPN.
func (c *Client) GetUser(idOuUPN string) (map[string]any, error) {
	reponse, err := c.Request(http.MethodGet, fmt.Sprintf("/users/%s?$select=%s", idOuUPN, UserFields), OptionsRequest{})
	if err != nil {
		return nil, err
	}
	return mapObjet(reponse), nil
}

// ParamsCreationUtilisateur describes the parameters to create a cloud account.
type ParamsCreationUtilisateur struct {
	UserPrincipalName   string
	DisplayName         string
	MailNickname        string
	Password            string
	GivenName           string
	Surname             string
	AccountEnabled      bool
	UsageLocation       string
	ForceChangePassword bool
}

// CreateUser creates an account in Entra ID.
func (c *Client) CreateUser(params ParamsCreationUtilisateur) (map[string]any, error) {
	lieu := params.UsageLocation
	if lieu == "" {
		lieu = "FR"
	}
	payload := map[string]any{
		"accountEnabled":    params.AccountEnabled,
		"displayName":       params.DisplayName,
		"mailNickname":      params.MailNickname,
		"userPrincipalName": params.UserPrincipalName,
		"usageLocation":     lieu,
		"passwordProfile": map[string]any{
			"password":                      params.Password,
			"forceChangePasswordNextSignIn": params.ForceChangePassword,
		},
	}
	if params.GivenName != "" {
		payload["givenName"] = params.GivenName
	}
	if params.Surname != "" {
		payload["surname"] = params.Surname
	}
	reponse, err := c.Request(http.MethodPost, "/users", OptionsRequest{Data: payload})
	if err != nil {
		return nil, err
	}
	return mapObjet(reponse), nil
}

// DeleteUser deletes an account.
func (c *Client) DeleteUser(id string) error {
	_, err := c.Request(http.MethodDelete, "/users/"+id, OptionsRequest{})
	return err
}

// ─── Groupes ──────────────────────────────────────────────────────────────

// ListGroups returns the groups of the tenant (all pages).
func (c *Client) ListGroups() ([]map[string]any, error) {
	return c.getAll(fmt.Sprintf("/groups?$select=%s&$top=999", GroupFields))
}

// ParamsCreationGroupe describes the parameters to create a group.
type ParamsCreationGroupe struct {
	DisplayName  string
	MailNickname string
	Description  string
	Kind         string // "m365" | "distribution" | "security"
}

// CreateGroup creates an Entra group.
func (c *Client) CreateGroup(params ParamsCreationGroupe) (map[string]any, error) {
	typesGroupe := []string{}
	if params.Kind == "m365" {
		typesGroupe = []string{"Unified"}
	}
	payload := map[string]any{
		"displayName":     params.DisplayName,
		"mailNickname":    params.MailNickname,
		"mailEnabled":     params.Kind != "security",
		"securityEnabled": params.Kind == "security",
		"groupTypes":      typesGroupe,
	}
	if params.Description != "" {
		payload["description"] = params.Description
	}
	reponse, err := c.Request(http.MethodPost, "/groups", OptionsRequest{Data: payload})
	if err != nil {
		return nil, err
	}
	return mapObjet(reponse), nil
}

// ListGroupMembers returns the members of a group.
func (c *Client) ListGroupMembers(groupID string) ([]map[string]any, error) {
	return c.getAll(fmt.Sprintf("/groups/%s/members?$select=id,userPrincipalName,displayName&$top=999", groupID))
}

// AddGroupMember adds a member to a group.
func (c *Client) AddGroupMember(groupID, memberID string) error {
	payload := map[string]any{"@odata.id": fmt.Sprintf("%s/users/%s", GraphBaseURL, memberID)}
	_, err := c.Request(http.MethodPost, fmt.Sprintf("/groups/%s/members/$ref", groupID), OptionsRequest{Data: payload})
	return err
}

// RemoveGroupMember removes a member from a group.
func (c *Client) RemoveGroupMember(groupID, memberID string) error {
	_, err := c.Request(http.MethodDelete, fmt.Sprintf("/groups/%s/members/%s/$ref", groupID, memberID), OptionsRequest{})
	return err
}

// CreateTeam creates the Teams team attached to a Microsoft 365 group.
func (c *Client) CreateTeam(groupID string) error {
	payload := map[string]any{"memberSettings": map[string]any{"allowCreateUpdateChannels": true}}
	_, err := c.Request(http.MethodPut, fmt.Sprintf("/groups/%s/team", groupID), OptionsRequest{Data: payload})
	return err
}

// ─── Licences ─────────────────────────────────────────────────────────────

// SubscribedSkus returns the skuPartNumber → skuId mapping.
func (c *Client) SubscribedSkus() (map[string]string, error) {
	resultat := map[string]string{}
	skus, err := c.getAll("/subscribedSkus")
	if err != nil {
		return nil, err
	}
	for _, sku := range skus {
		part := Chaine(sku["skuPartNumber"])
		skuID := Chaine(sku["skuId"])
		if part != "" && skuID != "" {
			resultat[part] = skuID
		}
	}
	return resultat, nil
}

// AssignLicense assigns a license to an account.
func (c *Client) AssignLicense(userID, skuID string) (map[string]any, error) {
	payload := map[string]any{
		"addLicenses":    []map[string]any{{"skuId": skuID}},
		"removeLicenses": []string{},
	}
	reponse, err := c.Request(http.MethodPost, fmt.Sprintf("/users/%s/assignLicense", userID), OptionsRequest{Data: payload})
	if err != nil {
		return nil, err
	}
	return mapObjet(reponse), nil
}

// RemoveLicense removes a license from an account.
func (c *Client) RemoveLicense(userID, skuID string) (map[string]any, error) {
	payload := map[string]any{
		"addLicenses":    []map[string]any{},
		"removeLicenses": []string{skuID},
	}
	reponse, err := c.Request(http.MethodPost, fmt.Sprintf("/users/%s/assignLicense", userID), OptionsRequest{Data: payload})
	if err != nil {
		return nil, err
	}
	return mapObjet(reponse), nil
}

// ─── Photos ───────────────────────────────────────────────────────────────

// UploadUserPhoto uploads the profile photo (JPEG, ≤ 4 MB).
func (c *Client) UploadUserPhoto(userID string, jpeg []byte) error {
	_, err := c.Request(http.MethodPut, fmt.Sprintf("/users/%s/photo/$content", userID), OptionsRequest{
		Raw:         jpeg,
		ContentType: "image/jpeg",
	})
	return err
}
