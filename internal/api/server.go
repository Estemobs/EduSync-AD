package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Serveur is the HTTP server of the REST API.
//
// It relies on the standard library (`net/http`): no external dependency,
// like the rest of the project. Each request goes through the same steps
// as on the Python side: security headers, CORS, key authentication,
// rate limiting, routing then JSON serialization.
type Serveur struct {
	// Config: listening settings (host, port, CORS, rate limit).
	Config Config
	// Routeur: declared routes.
	Routeur *Routeur
	// Magasin: API keys (nil = authentication impossible).
	Magasin *MagasinCles
	// Version: application version returned by /health.
	Version string
	// Journalise enables the trace of the requests on the standard output.
	Journalise bool

	mu       sync.Mutex
	serveur  *http.Server
	ecouteur net.Listener
	compteur *compteurDebit
}

// NouveauServeur builds a server for a configuration and a router.
func NouveauServeur(cfg Config, routeur *Routeur, magasin *MagasinCles) *Serveur {
	if routeur == nil {
		routeur = NouveauRouteur()
	}
	return &Serveur{
		Config:   cfg,
		Routeur:  routeur,
		Magasin:  magasin,
		compteur: nouveauCompteurDebit(),
	}
}

// URL returns the listening address, for display.
func (s *Serveur) URL() string {
	return s.Config.BaseURL()
}

// EnEcoute tells whether the server accepts connections.
func (s *Serveur) EnEcoute() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ecouteur != nil
}

// Demarrer makes the server listen (idempotent).
func (s *Serveur) Demarrer() error {
	if erreurs := s.Config.Valider(); len(erreurs) > 0 {
		return nouvelleErreurAPI(http.StatusBadRequest, "invalid_config",
			"Configuration API invalide : "+strings.Join(erreurs, "; "), nil)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ecouteur != nil {
		return nil
	}

	adresse := fmt.Sprintf("%s:%d", s.Config.Hote, s.Config.Port)
	ecouteur, err := net.Listen("tcp", adresse)
	if err != nil {
		return fmt.Errorf("api: écoute sur %s: %w", adresse, err)
	}
	// Port 0 lets the system choose: the tests and the interface
	// then show the address really opened.
	if tcp, ok := ecouteur.Addr().(*net.TCPAddr); ok {
		s.Config.Port = tcp.Port
	}

	serveur := &http.Server{
		Handler:           http.HandlerFunc(s.servir),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	s.serveur = serveur
	s.ecouteur = ecouteur
	go func() {
		if err := serveur.Serve(ecouteur); err != nil && err != http.ErrServerClosed {
			if s.Journalise {
				log.Printf("api: serveur arrêté: %v", err)
			}
		}
	}()
	return nil
}

// Arreter closes the server (idempotent).
func (s *Serveur) Arreter() error {
	s.mu.Lock()
	serveur, ecouteur := s.serveur, s.ecouteur
	s.serveur, s.ecouteur = nil, nil
	s.mu.Unlock()
	if serveur == nil {
		return nil
	}
	// `Close` rather than `Shutdown`: the server must return at once,
	// without waiting for the requests being read.
	_ = ecouteur.Close()
	return serveur.Close()
}

// servir handles an HTTP request: security, CORS, authentication, routing.
func (s *Serveur) servir(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")

	// CORS: the origin is only sent back if it is allowed.
	origine := r.Header.Get("Origin")
	if origine != "" && s.origineAutorisee(origine) {
		autorisee := origine
		if contientOrigine(s.Config.CORSOrigines, "*") {
			autorisee = "*"
		}
		w.Header().Set("Access-Control-Allow-Origin", autorisee)
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers",
			"Content-Type, X-API-Key, Authorization")
		w.Header().Set("Access-Control-Max-Age", "600")
	}

	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	chemin := strings.TrimSuffix(r.URL.Path, "/")
	if chemin == "" {
		chemin = "/"
	}
	route, parametres := s.Routeur.Resoudre(r.Method, chemin)
	if route == nil {
		// A known path with another method deserves an explicit 405.
		if s.Routeur.Existe(chemin) {
			s.ecrire(w, http.StatusMethodNotAllowed,
				ReponseErreur("method_not_allowed",
					"Méthode non autorisée pour cette ressource", nil))
			return
		}
		s.ecrire(w, http.StatusNotFound,
			ReponseErreur("not_found",
				fmt.Sprintf("Route inconnue : %s %s", r.Method, chemin), nil))
		return
	}

	corps, err := lireCorps(r)
	if err != nil {
		s.ecrire(w, http.StatusRequestEntityTooLarge,
			ReponseErreur("payload_too_large", err.Error(), nil))
		return
	}

	requete := &Requete{
		Methode: r.Method,
		Chemin:  chemin,
		Entetes: r.Header.Clone(),
		Corps:   corps,
		Requete: r.URL.Query(),
		Params:  parametres,
	}

	// The public routes (OpenAPI documentation) are reachable without a key;
	// all the others require a valid key.
	if !route.Publique {
		if s.Magasin == nil {
			s.ecrire(w, http.StatusUnauthorized,
				ReponseErreur("unauthorized", "Clé API invalide ou absente", nil))
			return
		}
		cle := extraireCle(r)
		info := s.Magasin.Valider(cle, time.Now().UTC())
		if info == nil {
			s.ecrire(w, http.StatusUnauthorized,
				ReponseErreur("unauthorized", "Clé API invalide ou absente", nil))
			return
		}
		requete.CleAPI = cle
		requete.InfoCle = info

		if limite := s.Config.LimiteRPM; limite > 0 {
			if reste, ok := s.compteur.autoriser(info.ID, limite); !ok {
				w.Header().Set("Retry-After", "60")
				s.ecrire(w, http.StatusTooManyRequests,
					ReponseErreur("rate_limited",
						fmt.Sprintf("Limite de %d requêtes/minute atteinte", limite), nil))
				return
			} else {
				w.Header().Set("X-RateLimit-Limit", fmt.Sprintf("%d", limite))
				w.Header().Set("X-RateLimit-Remaining", fmt.Sprintf("%d", reste))
			}
		}
	}

	if s.Journalise {
		log.Printf("api: %s %s (%s)", r.Method, chemin, requete.NomCle())
	}

	debut := time.Now()
	statut, charge := s.executer(route.Handler, requete)
	w.Header().Set("X-Duration-Ms", fmt.Sprintf("%d", time.Since(debut).Milliseconds()))
	s.ecrire(w, statut, charge)
}

// executer calls the handler and converts a panic to a 500 error.
func (s *Serveur) executer(handler HandlerAPI, requete *Requete) (statut int, charge any) {
	defer func() {
		if probleme := recover(); probleme != nil {
			if s.Journalise {
				log.Printf("api: panique sur %s : %v", requete.Chemin, probleme)
			}
			statut, charge = http.StatusInternalServerError,
				ReponseErreur("internal_error", "Erreur interne du serveur", nil)
		}
	}()
	return handler(requete)
}

// ecrire serializes a JSON response.
func (s *Serveur) ecrire(w http.ResponseWriter, statut int, charge any) {
	donnees, err := json.Marshal(charge)
	if err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"success":false,"error":{"code":"internal_error",` +
			`"message":"Erreur de sérialisation","details":{}}}`))
		return
	}
	donnees = append(donnees, '\n')
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(donnees)))
	w.WriteHeader(statut)
	_, _ = w.Write(donnees)
}

// origineAutorisee tells whether the origin may receive a CORS response.
func (s *Serveur) origineAutorisee(origine string) bool {
	origines := s.Config.CORSOrigines
	if len(origines) == 0 {
		return false
	}
	return contientOrigine(origines, "*") || contientOrigine(origines, origine)
}

// extraireCle reads the API key in `X-API-Key` or `Authorization: Bearer`.
func extraireCle(r *http.Request) string {
	if cle := strings.TrimSpace(r.Header.Get("X-API-Key")); cle != "" {
		return cle
	}
	entete := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(entete) > 7 && strings.EqualFold(entete[:7], "bearer ") {
		return strings.TrimSpace(entete[7:])
	}
	return ""
}

// lireCorps reads the request body and refuses anything over `CorpsMax`.
func lireCorps(r *http.Request) ([]byte, error) {
	if r.Body == nil {
		return nil, nil
	}
	if r.ContentLength > CorpsMax {
		return nil, fmt.Errorf("corps trop volumineux (maximum %d octets)", CorpsMax)
	}
	limite := io.LimitReader(r.Body, CorpsMax+1)
	corps, err := io.ReadAll(limite)
	if err != nil {
		return nil, fmt.Errorf("lecture du corps impossible : %w", err)
	}
	if len(corps) > CorpsMax {
		return nil, fmt.Errorf("corps trop volumineux (maximum %d octets)", CorpsMax)
	}
	return corps, nil
}

// NomCle returns a label of the key fit for logs (never the whole key).
func (r *Requete) NomCle() string {
	if r.InfoCle == nil {
		return "anonyme"
	}
	return r.InfoCle.Nom + " (" + r.InfoCle.Prefixe + "…)"
}

// contientOrigine tells whether the list holds the value.
func contientOrigine(origines []string, valeur string) bool {
	for _, origine := range origines {
		if origine == valeur {
			return true
		}
	}
	return false
}

// ─── Rate limiting ─────────────────────────────────────────────────────────

// compteurDebit counts the requests per key over a sliding window of one
// minute.
type compteurDebit struct {
	mu      sync.Mutex
	fenetre map[string]*fenetreDebit
}

// fenetreDebit remembers the start of the window and the number of requests.
type fenetreDebit struct {
	debut  time.Time
	nombre int
}

// nouveauCompteurDebit builds an empty counter.
func nouveauCompteurDebit() *compteurDebit {
	return &compteurDebit{fenetre: map[string]*fenetreDebit{}}
}

// autoriser increments the counter and tells whether the request passes, with
// the number of requests left.
func (c *compteurDebit) autoriser(cle string, limite int) (int, bool) {
	moment := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	// Opportunistic purge of the elapsed windows: the number of keys is small,
	// but it must not grow forever.
	for identifiant, fenetre := range c.fenetre {
		if moment.Sub(fenetre.debut) >= time.Minute {
			delete(c.fenetre, identifiant)
		}
	}
	fenetre, ok := c.fenetre[cle]
	if !ok || moment.Sub(fenetre.debut) >= time.Minute {
		fenetre = &fenetreDebit{debut: moment}
		c.fenetre[cle] = fenetre
	}
	if fenetre.nombre >= limite {
		return 0, false
	}
	fenetre.nombre++
	restant := limite - fenetre.nombre
	if restant < 0 {
		restant = 0
	}
	return restant, true
}

// ─── Dry test ──────────────────────────────────────────────────────────────

// ClientTest exercises the router without opening a port (tests, CLI).
// It shares exactly the same processing chain as the HTTP server.
func (s *Serveur) ClientTest(cleAPI string) *http.Client {
	return &http.Client{
		Timeout: 30 * time.Second,
		Transport: &transportTest{
			serveur: s,
			cleAPI:  cleAPI,
		},
	}
}

// transportTest runs the requests of the test client in memory.
type transportTest struct {
	serveur *Serveur
	cleAPI  string
}

// RoundTrip implements http.RoundTripper.
func (t *transportTest) RoundTrip(r *http.Request) (*http.Response, error) {
	enregistreur := &enregistreurReponse{entetes: http.Header{}}
	requete := r.Clone(context.Background())
	if t.cleAPI != "" && requete.Header.Get("X-API-Key") == "" {
		requete.Header.Set("X-API-Key", t.cleAPI)
	}
	t.serveur.servir(enregistreur, requete)
	return enregistreur.reponse(requete), nil
}

// enregistreurReponse captures a response in memory.
type enregistreurReponse struct {
	entetes     http.Header
	corps       []byte
	statut      int
	enteteEcrit bool
}

// Header implements http.ResponseWriter.
func (e *enregistreurReponse) Header() http.Header { return e.entetes }

// WriteHeader implements http.ResponseWriter.
func (e *enregistreurReponse) WriteHeader(statut int) {
	if e.enteteEcrit {
		return
	}
	e.enteteEcrit = true
	e.statut = statut
}

// Write implements http.ResponseWriter.
func (e *enregistreurReponse) Write(donnees []byte) (int, error) {
	if !e.enteteEcrit {
		e.WriteHeader(http.StatusOK)
	}
	e.corps = append(e.corps, donnees...)
	return len(donnees), nil
}

// reponse builds the HTTP response from the capture.
func (e *enregistreurReponse) reponse(requete *http.Request) *http.Response {
	statut := e.statut
	if statut == 0 {
		statut = http.StatusOK
	}
	return &http.Response{
		StatusCode:    statut,
		Status:        fmt.Sprintf("%d %s", statut, http.StatusText(statut)),
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        e.entetes,
		Body:          io.NopCloser(strings.NewReader(string(e.corps))),
		ContentLength: int64(len(e.corps)),
		Request:       requete,
	}
}
