// Package api implements the REST API (M28): standard HTTP server, API keys,
// webhooks and OpenAPI document.
//
// No external dependency: routing by `{param}` patterns, JSON
// requests/responses, API key authentication (`X-API-Key` or
// `Authorization: Bearer`), configurable CORS and rate limiting per key.
// The file formats (`api.json`, `api_keys.json`) are those of
// `core/api.py` and `core/api_auth.py`: interchangeable with Python.
package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/estemobs/EduSync-AD/internal/webhooks"
)

// VersionAPI is the version shown in the URLs and the responses.
const VersionAPI = "v1"

// PrefixeAPI is the prefix of the versioned routes.
const PrefixeAPI = "/api/" + VersionAPI

// CorpsMax bounds the accepted request body (1 MiB, like Python).
const CorpsMax = 1024 * 1024

// NomFichier is the configuration file of the server (config folder).
const NomFichier = "api.json"

// ─── Erreurs ───────────────────────────────────────────────────────────────

// ErreurAPI is a business error translated into a JSON response.
type ErreurAPI struct {
	Message string
	Statut  int
	Code    string
	Details map[string]any
}

// Error implements error.
func (e *ErreurAPI) Error() string { return e.Message }

// nouvelleErreurAPI builds an API error.
func nouvelleErreurAPI(statut int, code, message string, details map[string]any) *ErreurAPI {
	return &ErreurAPI{Message: message, Statut: statut, Code: code, Details: details}
}

// ErrIntrouvable reports a missing resource (404).
func ErrIntrouvable(ressource, identifiant string) *ErreurAPI {
	return nouvelleErreurAPI(http.StatusNotFound, "not_found",
		fmt.Sprintf("%s '%s' introuvable", ressource, identifiant),
		map[string]any{"resource": ressource, "identifier": identifiant})
}

// ErrNonAutorise reports a missing or invalid key (401).
func ErrNonAutorise(message string) *ErreurAPI {
	if message == "" {
		message = "Clé API invalide ou absente"
	}
	return nouvelleErreurAPI(http.StatusUnauthorized, "unauthorized", message, nil)
}

// ErrInterdit reports insufficient permissions (403).
func ErrInterdit(message string) *ErreurAPI {
	if message == "" {
		message = "Accès refusé (permissions insuffisantes)"
	}
	return nouvelleErreurAPI(http.StatusForbidden, "forbidden", message, nil)
}

// ErrValidation reports invalid data (422).
func ErrValidation(message string, details map[string]any) *ErreurAPI {
	return nouvelleErreurAPI(http.StatusUnprocessableEntity, "validation_error", message, details)
}

// ─── Configuration ─────────────────────────────────────────────────────────

// Config holds the server settings: `api.json` file (in clear text,
// no secret). The field order follows the Python dataclass so that the
// JSON produced is identical.
type Config struct {
	// Actif: start the server automatically together with the session.
	Actif bool `json:"actif"`
	// Hote is the listening interface (127.0.0.1 = the administrator's computer).
	Hote string `json:"hote"`
	// Port is the listening port.
	Port int `json:"port"`
	// CORSOrigines lists the allowed origins ("*" = all).
	CORSOrigines []string `json:"cors_origins"`
	// LimiteRPM bounds the requests per minute and per key (0 = unlimited).
	LimiteRPM int `json:"rate_limit_rpm"`
	// Titre is shown in the documentation and the interface.
	Titre string `json:"titre"`
}

// ConfigDefaut returns Python's default settings.
func ConfigDefaut() Config {
	return Config{
		Hote:         "127.0.0.1",
		Port:         8788,
		CORSOrigines: []string{"*"},
		LimiteRPM:    60,
		Titre:        "EduSync AD API",
	}
}

// Valider returns the configuration errors, with the messages of
// `APIConfig.validate` on the Python side.
func (c Config) Valider() []string {
	var erreurs []string
	if strings.TrimSpace(c.Hote) == "" {
		erreurs = append(erreurs, "Interface d'écoute requise (ex. 127.0.0.1).")
	}
	if c.Port < 1 || c.Port > 65535 {
		erreurs = append(erreurs, "Port invalide (1-65535).")
	}
	if c.LimiteRPM < 0 || c.LimiteRPM > 10000 {
		erreurs = append(erreurs, "Limite de taux invalide (0-10000).")
	}
	return erreurs
}

// BaseURL returns the address of the server, for display.
func (c Config) BaseURL() string {
	if c.URLConfiguree() {
		return fmt.Sprintf("http://%s:%d", c.Hote, c.Port)
	}
	return fmt.Sprintf("http://127.0.0.1:%d", c.Port)
}

// URLConfiguree tells whether the host can be used as is in a URL.
func (c Config) URLConfiguree() bool {
	hote := strings.TrimSpace(c.Hote)
	return hote != "" && hote != "0.0.0.0" && hote != "::" && hote != "*"
}

// CheminConfigDefaut returns `api.json` in the configuration folder.
func CheminConfigDefaut() (string, error) {
	dir, err := config.ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, NomFichier), nil
}

// ChargerConfig reads `api.json`. A missing, unreadable or partly filled
// file is never blocking: the missing values take their default
// (same tolerance as `load_api_config`).
func ChargerConfig(chemin string) Config {
	cfg := ConfigDefaut()
	if chemin == "" {
		if defaut, err := CheminConfigDefaut(); err == nil {
			chemin = defaut
		} else {
			return cfg
		}
	}
	donnees, err := os.ReadFile(chemin)
	if err != nil {
		return cfg
	}
	var brut map[string]any
	if err := json.Unmarshal(donnees, &brut); err != nil {
		return cfg
	}
	if valeur, ok := brut["actif"].(bool); ok {
		cfg.Actif = valeur
	}
	if valeur, ok := brut["hote"].(string); ok {
		cfg.Hote = valeur
	}
	if valeur, ok := brut["port"].(float64); ok {
		cfg.Port = int(valeur)
	}
	if valeur, ok := brut["cors_origins"].([]any); ok {
		origines := make([]string, 0, len(valeur))
		for _, item := range valeur {
			if origine, ok := item.(string); ok {
				origines = append(origines, origine)
			}
		}
		cfg.CORSOrigines = origines
	}
	if valeur, ok := brut["rate_limit_rpm"].(float64); ok {
		cfg.LimiteRPM = int(valeur)
	}
	if valeur, ok := brut["titre"].(string); ok {
		cfg.Titre = valeur
	}
	return cfg
}

// SauvegarderConfig validates then writes `api.json` (indented, like Python).
func SauvegarderConfig(cfg Config, chemin string) (string, error) {
	if erreurs := cfg.Valider(); len(erreurs) > 0 {
		return "", nouvelleErreurAPI(http.StatusBadRequest, "invalid_config",
			"Configuration API invalide : "+strings.Join(erreurs, "; "), nil)
	}
	if chemin == "" {
		defaut, err := CheminConfigDefaut()
		if err != nil {
			return "", err
		}
		chemin = defaut
	}
	if err := os.MkdirAll(filepath.Dir(chemin), 0o700); err != nil {
		return "", fmt.Errorf("api: création du dossier de configuration: %w", err)
	}
	if cfg.CORSOrigines == nil {
		cfg.CORSOrigines = []string{}
	}
	donnees, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", fmt.Errorf("api: sérialisation: %w", err)
	}
	if err := os.WriteFile(chemin, donnees, 0o600); err != nil {
		return "", fmt.Errorf("api: écriture de %s: %w", chemin, err)
	}
	return chemin, nil
}

// ─── Routage ───────────────────────────────────────────────────────────────

// motifParam replaces `{name}` with a named capture group.
var motifParam = regexp.MustCompile(`\{([a-zA-Z_][a-zA-Z0-9_]*)\}`)

// HandlerAPI handles a request and returns (status, JSON payload).
type HandlerAPI func(*Requete) (int, any)

// Route ties together a method, a pattern and a handler.
type Route struct {
	Methode string
	Motif   string
	Handler HandlerAPI
	// Publique: route reachable without an API key (OpenAPI documentation).
	Publique  bool
	regex     *regexp.Regexp
	paramNoms []string
}

// Routeur is the registry of the API routes.
type Routeur struct {
	routes []Route
}

// NouveauRouteur builds an empty router.
func NouveauRouteur() *Routeur { return &Routeur{} }

// Ajouter registers a route protected by an API key (`/users/{sam}`).
func (r *Routeur) Ajouter(methode, motif string, handler HandlerAPI) {
	r.ajouter(methode, motif, handler, false)
}

// AjouterPublique registers a route reachable without an API key.
func (r *Routeur) AjouterPublique(methode, motif string, handler HandlerAPI) {
	r.ajouter(methode, motif, handler, true)
}

// ajouter compiles the pattern and registers the route.
func (r *Routeur) ajouter(methode, motif string, handler HandlerAPI, publique bool) {
	compile := "^" + motifParam.ReplaceAllString(motif, `(?P<$1>[^/]+)`) + "$"
	route := Route{
		Methode:  strings.ToUpper(methode),
		Motif:    motif,
		Handler:  handler,
		Publique: publique,
		regex:    regexp.MustCompile(compile),
	}
	for _, trouve := range motifParam.FindAllStringSubmatch(motif, -1) {
		route.paramNoms = append(route.paramNoms, trouve[1])
	}
	// The parameters are read from the named groups: `paramNoms` serves to
	// document the route (UI page, OpenAPI).
	r.routes = append(r.routes, route)
}

// Routes returns the declared routes (documentation, UI page).
func (r *Routeur) Routes() []Route {
	return append([]Route{}, r.routes...)
}

// Resoudre returns the matching route and the path parameters, or
// (nil, nil) when no route matches.
func (r *Routeur) Resoudre(methode, chemin string) (*Route, map[string]string) {
	for index := range r.routes {
		route := &r.routes[index]
		if route.Methode != strings.ToUpper(methode) {
			continue
		}
		trouve := route.regex.FindStringSubmatch(chemin)
		if trouve == nil {
			continue
		}
		parametres := map[string]string{}
		for position, nom := range route.regex.SubexpNames() {
			if position == 0 || nom == "" {
				continue
			}
			parametres[nom] = trouve[position]
		}
		return route, parametres
	}
	return nil, nil
}

// Existe tells whether a path matches at least one route, whatever the
// method (to tell 404 from 405).
func (r *Routeur) Existe(chemin string) bool {
	for index := range r.routes {
		if r.routes[index].regex.MatchString(chemin) {
			return true
		}
	}
	return false
}

// ─── Request ───────────────────────────────────────────────────────────────

// Requete wraps the HTTP request received.
type Requete struct {
	Methode   string
	Chemin    string
	Entetes   http.Header
	Corps     []byte
	Requete   url.Values
	Params    map[string]string
	CleAPI    string
	InfoCle   *CleAPIInfo
	corpsJSON any
	corpsLu   bool
}

// ValeurRequete returns the first value of a query parameter.
func (r *Requete) ValeurRequete(nom, defaut string) string {
	if r.Requete == nil {
		return defaut
	}
	valeurs, ok := r.Requete[nom]
	if !ok || len(valeurs) == 0 {
		return defaut
	}
	if valeurs[0] == "" {
		return defaut
	}
	return valeurs[0]
}

// EntierRequete returns an integer query parameter.
func (r *Requete) EntierRequete(nom string, defaut int) int {
	valeur := r.ValeurRequete(nom, "")
	if valeur == "" {
		return defaut
	}
	nombre, err := strconv.Atoi(valeur)
	if err != nil {
		return defaut
	}
	return nombre
}

// JSON decodes the JSON body (nil if the body is empty).
func (r *Requete) JSON() (any, error) {
	if r.corpsLu {
		return r.corpsJSON, nil
	}
	r.corpsLu = true
	if len(strings.TrimSpace(string(r.Corps))) == 0 {
		r.corpsJSON = nil
		return nil, nil
	}
	var valeur any
	if err := json.Unmarshal(r.Corps, &valeur); err != nil {
		return nil, ErrValidation("Corps JSON invalide : "+err.Error(), nil)
	}
	r.corpsJSON = valeur
	return valeur, nil
}

// ObjetJSON decodes the JSON body to an object (error if it is not one).
func (r *Requete) ObjetJSON() (map[string]any, error) {
	valeur, err := r.JSON()
	if err != nil {
		return nil, err
	}
	if valeur == nil {
		return map[string]any{}, nil
	}
	objet, ok := valeur.(map[string]any)
	if !ok {
		return nil, ErrValidation("Le corps doit être un objet JSON",
			map[string]any{"recu": valeur})
	}
	return objet, nil
}

// Texte returns a string of a JSON object (`""` if missing).
func Texte(objet map[string]any, cle string) string {
	valeur, ok := objet[cle]
	if !ok {
		return ""
	}
	texte, _ := valeur.(string)
	return strings.TrimSpace(texte)
}

// TexteOu returns a string of a JSON object, or a default.
func TexteOu(objet map[string]any, cle, defaut string) string {
	if texte := Texte(objet, cle); texte != "" {
		return texte
	}
	return defaut
}

// Booleen returns a boolean of a JSON object, or a default.
func Booleen(objet map[string]any, cle string, defaut bool) bool {
	valeur, ok := objet[cle]
	if !ok {
		return defaut
	}
	drapeau, ok := valeur.(bool)
	if !ok {
		return defaut
	}
	return drapeau
}

// ─── Responses ─────────────────────────────────────────────────────────────

// ReponseOK builds a 200 response `{"success":true,"data":…}`.
func ReponseOK(donnees any) (int, any) {
	reponse := map[string]any{"success": true}
	if donnees != nil {
		reponse["data"] = donnees
	}
	return http.StatusOK, reponse
}

// ReponseOKMeta builds a 200 response with metadata.
func ReponseOKMeta(donnees, meta any) (int, any) {
	reponse := map[string]any{"success": true}
	if donnees != nil {
		reponse["data"] = donnees
	}
	if meta != nil {
		reponse["meta"] = meta
	}
	return http.StatusOK, reponse
}

// ReponseCree builds a 201 response `{"success":true,"data":…}`.
func ReponseCree(donnees any, emplacement string) (int, any) {
	reponse := map[string]any{"success": true, "data": donnees}
	if emplacement != "" {
		reponse["meta"] = map[string]any{"location": emplacement}
	}
	return http.StatusCreated, reponse
}

// ReponseErreur builds the body of a structured error response.
//
// The HTTP status code is set by the caller: the route returns it
// (`repondreErreur`) or the server writes it directly.
func ReponseErreur(code, message string, details map[string]any) any {
	if details == nil {
		details = map[string]any{}
	}
	return map[string]any{
		"success": false,
		"error": map[string]any{
			"code":    code,
			"message": message,
			"details": details,
		},
	}
}

// paginer cuts out a slice of results and returns the JSON envelope.
//
// `page` and `taille` are normalized as in the Python routes: the page
// starts at 1, the size is bounded to 500 items.
func paginer[T any](elements []T, page, taille int) ([]T, int, int, int) {
	if page < 1 {
		page = 1
	}
	if taille <= 0 {
		taille = 50
	}
	if taille > 500 {
		taille = 500
	}
	total := len(elements)
	debut := (page - 1) * taille
	if debut > total {
		debut = total
	}
	fin := debut + taille
	if fin > total {
		fin = total
	}
	return elements[debut:fin], total, page, taille
}

// EvenementsDisponibles returns the list of the webhook events.
func EvenementsDisponibles() []string {
	return webhooks.EvenementsTries()
}
