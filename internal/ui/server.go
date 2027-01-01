// Package ui serves the graphical interface of EduSync-AD: HTML pages rendered
// on the server side (html/template) + HTMX for the partial updates.
//
// Principle: the server does the work, the browser only holds the
// bare minimum (theme, language). No JavaScript framework, no parallel
// REST API to maintain.
//
// All the routes can be reached by normal navigation (classic
// form): the application stays usable without JavaScript, which
// makes the automated tests (Go) and the AI-driven tests easier.
package ui

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/go-ldap/ldap/v3"
	"html"
	"html/template"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/estemobs/EduSync-AD/internal/ad"
	"github.com/estemobs/EduSync-AD/internal/api"
	"github.com/estemobs/EduSync-AD/internal/audit"
	"github.com/estemobs/EduSync-AD/internal/backup"
	"github.com/estemobs/EduSync-AD/internal/classspaces"
	"github.com/estemobs/EduSync-AD/internal/compliance"
	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/estemobs/EduSync-AD/internal/csvfile"
	"github.com/estemobs/EduSync-AD/internal/exchange"
	"github.com/estemobs/EduSync-AD/internal/graph"
	"github.com/estemobs/EduSync-AD/internal/grouptemplates"
	"github.com/estemobs/EduSync-AD/internal/label"
	"github.com/estemobs/EduSync-AD/internal/m365"
	"github.com/estemobs/EduSync-AD/internal/mailer"
	"github.com/estemobs/EduSync-AD/internal/models"
	"github.com/estemobs/EduSync-AD/internal/multisite"
	"github.com/estemobs/EduSync-AD/internal/portal"
	"github.com/estemobs/EduSync-AD/internal/progress"
	"github.com/estemobs/EduSync-AD/internal/rbac"
	"github.com/estemobs/EduSync-AD/internal/rds"
	"github.com/estemobs/EduSync-AD/internal/updater"
	"github.com/estemobs/EduSync-AD/internal/vault"
	"github.com/estemobs/EduSync-AD/web"
)

const (
	// cookieSession carries the session identifier (HttpOnly).
	cookieSession = "edusync_sid"
	// cookieLangue / cookieTheme keep the display preferences
	// even outside a session (login page).
	cookieLangue = "edusync_langue"
	cookieTheme  = "edusync_theme"

	// dureeSession is the validity period of an administrator session.
	dureeSession = 12 * time.Hour
)

// Options allows injecting alternative paths (tests) and the version.
type Options struct {
	// Empty ConfigPath = default path (~/.config/EduSyncAD/config.json).
	ConfigPath string
	// Empty AuditPath = default path (~/.local/share/EduSyncAD/journal.db).
	AuditPath string
	// Version is displayed in the header and the dashboard.
	Version string
	// UpdaterAPIURL is the URL of the GitHub releases API (empty = GitHub default).
	UpdaterAPIURL string
}

// noeudArbre wraps a node of the AD tree with the language of the page. The
// nested templates ({{template}}) start again with their own context ($ is
// bound to the argument of the called template): the language must therefore travel
// with the node for {{tr}} to work in explorer_tree_node.
// The fields of ExplorerNode are promoted: the template syntax stays
// the same ({{.DN}}, {{.Children}}…).
type noeudArbre struct {
	*ad.ExplorerNode
	Langue string
}

// noeudArbreConstruct builds the wrapper for the explorer_tree_node template.
func noeudArbreConstruct(langue string, n *ad.ExplorerNode) noeudArbre {
	return noeudArbre{ExplorerNode: n, Langue: langue}
}

// PageData is the model passed to the templates.
type PageData struct {
	CheminCourant string // request path, highlights the active menu entry
	Titre         string
	Langue        string
	Theme         string
	Version       string
	Connecte      bool
	LDAPFallback  bool // true if the LDAP 389 fallback was used
	ADOffline     bool // no controller answered at sign-in

	// Departures page: planned deletions, and the step shown ("" for the list,
	// "check" before the deletion, "done" after it).
	Deletions    []deletionLine
	DeletionStep string

	// Settings page: saved values shown in the form.
	Config config.AppConfig

	// Updates page: nil Update means up to date, unless the check failed.
	Update       *updater.UpdateInfo
	UpdateFailed bool

	// Current session
	Utilisateur string
	Domaine     string
	Controleur  string

	// Fragment is true for an HTMX request: rendre() then only emits the
	// root of the template, without a layout (otherwise a whole page is nested
	// in the HTMX target).
	Fragment bool
	// ModePwd selects the form displayed on the password page.
	ModePwd string

	// Form errors (displayed without a reload through HTMX)
	Erreurs []string

	// Sign-in page
	VerifyCert bool
	CACertPath string

	// Dashboard
	CheminConfig  string
	CheminDonnees string
	NbActions     int
	Actions       []audit.Entry
	StatutAD      string

	// Arrivals: simulation
	Simulation *SimulationResult
	ForcerMdp  string

	// Arrivals: execution
	Resultat *ExecuteResult

	// Password — simulation
	SimulationPwd *PasswordSimResult
	ForceChange   bool

	// Password: execution
	ResultatPwd *PasswordExecResult

	// Migration — plan
	PlanMigration *MigrationPlanResult

	// Migration — simulation
	SimulationMigration *MigrationSimResult

	// Migration: execution
	MigrationExecute *MigrationExecResult

	// Explorer
	SearchResult  *ad.SearchResult
	ExplorerTree  *ad.ExplorerNode
	ExplorerNodes []*ad.ExplorerNode
	// ListedOU is the name of the OU whose direct content is shown, empty for
	// a search.
	ListedOU      string
	ExplorerUser  *ad.User
	ExplorerGroup *ad.Group
	ExplorerOU    *ad.OU
	// Actions allowed on ExplorerUser, and the one being prepared.
	ExplorerActions []string
	ExplorerAction  *explorerActionView

	// Export (M6)
	ExportOU  string   // pre-filled OU of the form
	ExportOUs []*ad.OU // first-level OUs for the datalist

	// Progression (A12)
	Operations []*progress.Operation // mass operations in progress

	// Class spaces (M18)
	ConfigClassSpaces classspaces.Config

	// Cache AD (T2)
	StatsCache         ad.CacheStats
	CheminCacheAD      string
	CacheADPerime      bool
	ResultatCacheOUs   []ad.CacheOU
	ResultatCacheUsers []ad.CacheUser

	// Advanced import/export (M22)
	ConfigAdvIO ad.ConfigAdvIO

	// RDS / Remote Desktop (M21)
	ConfigRDS rds.Config

	// Microsoft Exchange (M20)
	ConfigExchange exchange.Config

	// Microsoft 365 / Entra ID (M19)
	ConfigM365 ConfigM365UI

	// Local password vault
	NombreCoffre int
	CoffreSAMs   []string

	// Backup / restore (M32)
	SauvegardesDossier    string
	SauvegardesArchives   []ArchiveUI
	RestaurationEnAttente bool
	RestaurationErreur    string

	// Multisite / multi-domaine (M25)
	Sites           []multisite.ProfilDomaine
	DomainesJournal []string

	// RBAC: delegation of administration (M26)
	Grants    []rbac.Grant
	RolesRBAC []RoleRBACUI

	// Advanced labels (M24)
	ModelesLabel []label.ModeleLabel
	MailLabel    mailer.MailConfig

	// Group templates (M23)
	ModelesGT []grouptemplates.ModeleGroupe

	// Self-service portal (M27)
	PortailConfig       portal.Config
	PortailDemandes     []portal.Demande
	PortailEnEcoute     bool
	PortailURL          string
	PortailCheminConfig string
	PortailCheminBase   string

	// REST API and webhooks (M28)
	APIConfig           api.Config
	APICles             []CleAPIVue
	APIWebhooks         []WebhookVue
	APILivraisons       []LivraisonVue
	APINombreLivraisons int
	APIEnEcoute         bool
	APIURL              string
	APICheminConfig     string
	APICheminCles       string
	APICheminWebhooks   string
	APICheminLivraisons string
	APIPermissions      []api.PermissionLookup
	APIRoutes           []api.Route
	APIEvenements       []string

	// Assistant IA (M29)
	AssistantFormats       []string
	AssistantADDisponible  bool
	AssistantAvertissement string

	// Compliance & security (M30)
	ComplianceConfig       compliance.Config
	ComplianceCheminConfig string
}

// importRow represents a row of the import CSV (package level, for reuse).
type importRow struct {
	Prenom, Nom, OU, Classe, Email string
}

// SimulationResult holds the complete result of the simulation
type SimulationResult struct {
	Lignes  []SimulatedUserLine
	Valides int
	Erreurs int
	Total   int
	// MissingOUs are the class OUs that can be created with the accounts.
	MissingOUs []string
}

// SimulatedUserLine represents a simulation row for the template
type SimulatedUserLine struct {
	Prenom        string
	Nom           string
	Identifiant   string
	Mail          string
	MotDePasse    string
	OUCible       string
	Groupe        string
	DoublonResolu bool
	DoublonAD     bool
	Erreur        string
}

// ExecuteResult holds the result of the execution
type ExecuteResult struct {
	Crees  int
	Echecs int
	Lignes []MigrationExecLine
}

// ExecuteLine represents a row of the execution result
type ExecuteLine struct {
	Prenom, Nom, Identifiant string
	NouveauMDP               string
	Statut                   string // "succes" or "echec"
	Detail                   string
}

// PasswordSimLine represents a password simulation row
type PasswordSimLine struct {
	Prenom      string
	Nom         string
	Identifiant string
	Mail        string
	NouveauMDP  string
	OUCible     string
	Erreur      string
}

// PasswordSimResult holds the result of the password simulation
type PasswordSimResult struct {
	Lignes  []PasswordSimLine
	Valides int
	Erreurs int
	Total   int
}

// PasswordExecResult holds the result of the password execution
type PasswordExecResult struct {
	Crees  int
	Echecs int
	Lignes []MigrationExecLine
}

// MigrationPlanLine represents a row of the migration plan
type MigrationPlanLine struct {
	Identifiant string
	NomComplet  string
	OUSource    string
	OUCible     string
	Action      string
	Erreur      string
}

// MigrationPlanResult holds the migration plan
type MigrationPlanResult struct {
	Lignes   []MigrationPlanLine
	Total    int
	WillMove int
	WillSkip int
}

// MigrationSimLine represents a migration simulation row
type MigrationSimLine struct {
	Identifiant string
	NomComplet  string
	OUSource    string
	OUCible     string
	Action      string
	Erreur      string
}

// MigrationSimResult holds the result of the migration simulation
type MigrationSimResult struct {
	Lignes  []MigrationSimLine
	Total   int
	Valides int
	Erreurs int
}

// MigrationExecResult holds the migration execution result

// MigrationExecLine represents a row of the migration execution result
type MigrationExecLine struct {
	NouveauMDP  string
	Prenom      string
	Nom         string
	Identifiant string
	NomComplet  string
	OUSource    string
	OUCible     string
	Statut      string
	Detail      string
}

// MigrationExecResult holds the migration execution result
type MigrationExecResult struct {
	Crees  int
	Echecs int
	Lignes []MigrationExecLine
}

type session struct {
	ID                        string // session token, also the key of its AD pool
	Utilisateur               string
	Domaine                   string
	Controleur                string
	MotDePasse                string // in memory only, never persisted
	SkipCertCheck             bool   // the controller certificate is not verified
	CACertPath                string // authority of the controller certificate, empty = the ones the computer trusts
	LDAPFallback              bool   // true if the LDAP 389 fallback was used
	Offline                   bool   // no controller answered at sign-in: password not checked
	DerniereSimulation        []models.GeneratedUser
	DerniereSimPassword       []ad.PasswordResetResult
	DerniereSimPasswordParams ad.PasswordResetParams
	ExplorerPlan              *explorerPlan // simulated explorer action, waiting for its confirmation
	DernierPlanMigration      *ad.MigrationPlan
	// Handouts holds the accounts just processed, by operation, with their new
	// passwords: in memory only, never persisted.
	Handouts map[string][]map[string]any
	// PlanMigrationSimule is the plan restricted to the rows ticked on the
	// plan page; execute works on it. DernierPlanMigration stays whole so the
	// plan page indices keep matching if the user simulates again.
	PlanMigrationSimule *ad.MigrationPlan
	CreeLe              time.Time
}

// Server implements http.Handler.
type Server struct {
	pages   map[string]*template.Template
	racines map[string]string // file → name of the first {{define}} of the file
	mux     *http.ServeMux
	journal *audit.Log
	opts    Options

	mu       sync.Mutex
	sessions map[string]*session
	adPools  map[string]*ad.Pool // key = sessionID
	progress *progress.Tracker   // tracking of the mass operations

	// HTTP server of the self-service portal (M27), shared by the application.
	portailMu sync.Mutex
	portail   *portailEnCours

	// REST API server and webhook dispatcher (M28).
	apiMu sync.Mutex
	api   *apiEnCours

	// Serialises delegation reads and read-modify-write edits (M26).
	delegationsMu sync.Mutex
}

// New prepares the UI server (templates, assets, log).
func New(opts Options) (*Server, error) {
	// A restore staged from the UI is applied now, before the journal and
	// the vault are opened (M32).
	// The restored journal must land where audit.Open will read it.
	cheminJournal := opts.AuditPath
	if cheminJournal == "" && opts.ConfigPath != "" {
		cheminJournal = filepath.Join(dossierCoffreOpts(opts), backup.NomJournal)
	}
	if cheminJournal == "" {
		var err error
		if cheminJournal, err = audit.DefaultPath(); err != nil {
			return nil, fmt.Errorf("ui: path of the log: %w", err)
		}
	}
	restaures, errRestauration := backup.AppliquerRestaurationEnAttente(dossierConfigOpts(opts), dossierCoffreOpts(opts), cheminJournal)
	if errRestauration != nil {
		fmt.Fprintf(os.Stderr, "ui: pending restore not applied: %v\n", errRestauration)
	}

	journal, err := audit.Open(opts.AuditPath)
	if err != nil {
		return nil, fmt.Errorf("ui: opening the log: %w", err)
	}
	switch {
	case errRestauration != nil:
		_ = journal.Record(nouvelleEntree("restauration_appliquee", "", "echec", errRestauration.Error()))
	case len(restaures) > 0:
		_ = journal.Record(nouvelleEntree("restauration_appliquee", "", "succes", fmt.Sprintf("%d file(s)", len(restaures))))
	}

	base, err := template.New("layout.html").
		Funcs(template.FuncMap{"tr": Tr, "horodatage": horodatage, "noeud": noeudArbreConstruct,
			"menu": func() []GroupeMenu { return menuModules }, "menuActif": menuActif, "groupeActif": groupeActif, "actionTypes": func() []string { return actionTypes }, "actionLabel": actionLabel, "resultLabel": resultLabel, "libelleMenu": libelleMenu}).
		ParseFS(web.FS, "templates/layout.html")
	if err != nil {
		_ = journal.Close()
		return nil, fmt.Errorf("ui: reading the layout template: %w", err)
	}

	// Discovery of all the templates: the files that define "content"
	// are complete pages (rendered in the layout), the others are
	// shared fragments (explorer_tree, explorer_results…) referenced by
	// the pages through {{template}} and rendered alone in the HTMX targets.
	chemins, err := fs.Glob(web.FS, "templates/*.html")
	if err != nil {
		_ = journal.Close()
		return nil, fmt.Errorf("ui: listing the templates: %w", err)
	}
	var fichiersPages, fichiersFragments []string
	racines := make(map[string]string, len(chemins))
	for _, chemin := range chemins {
		nom := filepath.Base(chemin)
		if nom == "layout.html" {
			continue
		}
		brut, err := fs.ReadFile(web.FS, chemin)
		if err != nil {
			_ = journal.Close()
			return nil, fmt.Errorf("ui: reading %s: %w", nom, err)
		}
		racines[nom] = premierDefine(brut)
		if bytes.Contains(brut, []byte(`{{define "content"}}`)) {
			fichiersPages = append(fichiersPages, chemin)
		} else {
			fichiersFragments = append(fichiersFragments, chemin)
		}
	}
	if len(fichiersPages) == 0 {
		_ = journal.Close()
		return nil, fmt.Errorf("ui: no page template found")
	}

	// Each set = layout + shared fragments + the current file. The
	// fragments never define "content": no clash is possible
	// with the page of the set.
	pages := make(map[string]*template.Template, len(fichiersPages)+len(fichiersFragments))
	jeu := func(nom, fichier string) error {
		page, err := base.Clone()
		if err != nil {
			return fmt.Errorf("duplicating the template: %w", err)
		}
		if len(fichiersFragments) > 0 {
			if _, err := page.ParseFS(web.FS, fichiersFragments...); err != nil {
				return fmt.Errorf("reading the fragments for %s: %w", nom, err)
			}
		}
		if fichier != "" {
			if _, err := page.ParseFS(web.FS, fichier); err != nil {
				return fmt.Errorf("reading the template %s: %w", nom, err)
			}
		}
		pages[nom] = page
		return nil
	}
	// …then one set per page (already holding the fragments, + its page).
	for _, chemin := range fichiersPages {
		nom := filepath.Base(chemin)
		if err := jeu(nom, chemin); err != nil {
			_ = journal.Close()
			return nil, fmt.Errorf("ui: %w", err)
		}
	}
	for _, chemin := range fichiersFragments {
		nom := filepath.Base(chemin)
		jeuFrag, err := base.Clone()
		if err != nil {
			_ = journal.Close()
			return nil, fmt.Errorf("ui: duplicating the template: %w", err)
		}
		if _, err := jeuFrag.ParseFS(web.FS, fichiersFragments...); err != nil {
			_ = journal.Close()
			return nil, fmt.Errorf("ui: reading the fragments for %s: %w", nom, err)
		}
		pages[nom] = jeuFrag
	}

	s := &Server{
		pages:    pages,
		racines:  racines,
		journal:  journal,
		opts:     opts,
		sessions: map[string]*session{},
		adPools:  map[string]*ad.Pool{},
		progress: progress.NewTracker(),
	}
	s.mux = s.routes()
	return s, nil
}

// Close releases the log database.
func (s *Server) Close() error {
	s.fermerPortail()
	s.fermerAPI()
	if s.journal == nil {
		return nil
	}
	return s.journal.Close()
}

// routes declares the entry points. Each route exists in GET and/or POST
// to stay usable with pure HTML forms.
func (s *Server) routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.accueil)
	mux.HandleFunc("GET /login", s.pageLogin)
	mux.HandleFunc("POST /login", s.connexion)
	mux.HandleFunc("GET /app", s.tableauBord)
	mux.HandleFunc("POST /logout", s.deconnexion)
	mux.HandleFunc("POST /theme", s.changerTheme)
	mux.HandleFunc("POST /langue", s.changerLangue)

	// AD modules (protected by a session)
	mux.HandleFunc("GET /app/users", s.requireAuth(s.pageUsers))
	mux.HandleFunc("POST /app/users/import", s.requireAuth(s.usersImport))
	mux.HandleFunc("POST /app/users/simulate", s.requireAuth(s.usersSimulate))
	mux.HandleFunc("POST /app/users/execute", s.requireAuth(s.usersExecute))

	mux.HandleFunc("GET /app/password", s.requireAuth(s.pagePassword))
	mux.HandleFunc("POST /app/password/simulate", s.requireAuth(s.passwordSimulate))
	mux.HandleFunc("POST /app/password/execute", s.requireAuth(s.passwordExecute))

	mux.HandleFunc("GET /app/migration", s.requireAuth(s.pageMigration))
	mux.HandleFunc("POST /app/migration/plan", s.requireAuth(s.migrationPlan))
	mux.HandleFunc("POST /app/migration/simulate", s.requireAuth(s.migrationSimulate))
	mux.HandleFunc("POST /app/migration/execute", s.requireAuth(s.migrationExecute))

	// Departures (M3)
	mux.HandleFunc("GET /app/departs", s.requireAuth(s.pageDeparts))
	mux.HandleFunc("POST /app/departs/simulate", s.requireAuth(s.departsSimulate))
	mux.HandleFunc("POST /app/departs/execute", s.requireAuth(s.departsExecute))
	mux.HandleFunc("POST /app/departs/pending/simulate", s.requireAuth(s.exigerAD("delete_user", s.deletionsSimulate)))
	mux.HandleFunc("POST /app/departs/pending/execute", s.requireAuth(s.exigerAD("delete_user", s.deletionsExecute)))
	mux.HandleFunc("POST /app/departs/pending/cancel", s.requireAuth(s.exigerAD("disable_account", s.deletionsCancel)))

	// Global settings (M8)
	mux.HandleFunc("GET /app/parametres", s.requireAuth(s.exigerAD("admin", s.pageParametres)))
	mux.HandleFunc("POST /app/parametres/comptes", s.requireAuth(s.exigerAD("admin", s.parametresComptes)))
	mux.HandleFunc("POST /app/parametres/mots_de_passe", s.requireAuth(s.exigerAD("admin", s.parametresMotsDePasse)))
	mux.HandleFunc("POST /app/parametres/apparence", s.requireAuth(s.exigerAD("admin", s.parametresApparence)))

	mux.HandleFunc("GET /app/explorer", s.requireAuth(s.pageExplorer))
	mux.HandleFunc("POST /app/explorer/search", s.requireAuth(s.explorerSearch))
	mux.HandleFunc("POST /app/explorer/tree", s.requireAuth(s.explorerTree))
	mux.HandleFunc("POST /app/explorer/details", s.requireAuth(s.explorerDetails))
	mux.HandleFunc("POST /app/explorer/action/form", s.requireAuth(s.explorerActionForm))
	mux.HandleFunc("POST /app/explorer/action/simulate", s.requireAuth(s.explorerActionSimulate))
	mux.HandleFunc("POST /app/explorer/action/execute", s.requireAuth(s.explorerActionExecute))

	mux.HandleFunc("GET /app/export", s.requireAuth(s.pageExport))
	mux.HandleFunc("POST /app/export/csv", s.requireAuth(s.exportCSV))
	mux.HandleFunc("POST /app/export/handout", s.requireAuthSession(s.exportHandout))
	mux.HandleFunc("POST /app/export/pdf", s.requireAuth(s.exportPDF))
	mux.HandleFunc("POST /app/export/trombinoscope", s.requireAuth(s.exportTrombinoscope))

	// Audit / Journal
	mux.HandleFunc("GET /app/audit", s.requireAuth(s.pageAudit))
	mux.HandleFunc("POST /app/audit/filter", s.requireAuth(s.auditFilter))

	// Built-in update (M10)
	mux.HandleFunc("GET /app/updater/check", s.requireAuth(s.pageUpdaterCheck))
	mux.HandleFunc("POST /app/updater/install", s.requireAuth(s.exigerAD("admin", s.pageUpdaterInstall)))

	// Progress / cancellation of the mass operations (A12)
	mux.HandleFunc("GET /app/progress", s.requireAuthSession(s.pageProgress))
	mux.HandleFunc("GET /app/progress/list", s.requireAuthSession(s.progressList))
	mux.HandleFunc("POST /app/progress/cancel", s.requireAuthSession(s.progressCancel))

	// User profiles (M13)
	mux.HandleFunc("GET /app/profils", s.requireAuthSession(s.pageProfils))
	mux.HandleFunc("POST /app/profils/simulate", s.requireAuthSession(s.profilsSimulate))
	mux.HandleFunc("POST /app/profils/execute", s.requireAuthSession(s.profilsExecute))

	// Logon hours (M16)
	mux.HandleFunc("GET /app/logon-hours", s.requireAuthSession(s.pageLogonHours))
	mux.HandleFunc("POST /app/logon-hours/simulate", s.requireAuthSession(s.logonHoursSimulate))
	mux.HandleFunc("POST /app/logon-hours/execute", s.requireAuthSession(s.logonHoursExecute))

	// Logon scripts (M15)
	mux.HandleFunc("GET /app/logon-scripts", s.requireAuthSession(s.pageLogonScripts))
	mux.HandleFunc("POST /app/logon-scripts/simulate", s.requireAuthSession(s.logonScriptsSimulate))
	mux.HandleFunc("POST /app/logon-scripts/execute", s.requireAuthSession(s.logonScriptsExecute))

	// Home folders (M17)
	mux.HandleFunc("GET /app/homedirs", s.requireAuthSession(s.pageHomeDirs))
	mux.HandleFunc("POST /app/homedirs/simulate", s.requireAuthSession(s.homeDirsSimulate))
	mux.HandleFunc("POST /app/homedirs/execute", s.requireAuthSession(s.homeDirsExecute))

	// ID photos (M12)
	mux.HandleFunc("GET /app/photos", s.requireAuthSession(s.pagePhotos))
	mux.HandleFunc("POST /app/photos/simulate", s.requireAuthSession(s.photosSimulate))
	mux.HandleFunc("POST /app/photos/execute", s.requireAuthSession(s.photosExecute))

	// Shared class spaces (M18)
	mux.HandleFunc("GET /app/class-spaces", s.requireAuthSession(s.pageClassSpaces))
	mux.HandleFunc("POST /app/class-spaces/config", s.requireAuthSession(s.classSpacesConfig))
	mux.HandleFunc("POST /app/class-spaces/plan", s.requireAuthSession(s.classSpacesPlan))
	mux.HandleFunc("POST /app/class-spaces/creation-script", s.requireAuthSession(s.classSpacesCreationScript))
	mux.HandleFunc("POST /app/class-spaces/sync-script", s.requireAuthSession(s.classSpacesSyncScript))
	mux.HandleFunc("POST /app/class-spaces/mark-synced", s.requireAuthSession(s.classSpacesMarkSynced))

	// Cache AD SQLite (T2)
	mux.HandleFunc("GET /app/ad-cache", s.requireAuthSession(s.pageADCache))
	mux.HandleFunc("POST /app/ad-cache/sync", s.requireAuthSession(s.adCacheSync))
	mux.HandleFunc("POST /app/ad-cache/search", s.requireAuthSession(s.adCacheSearch))
	mux.HandleFunc("POST /app/ad-cache/ous", s.requireAuthSession(s.adCacheOUs))

	// Advanced import/export (M22)
	mux.HandleFunc("GET /app/advanced-io", s.requireAuthSession(s.pageAdvancedIO))
	mux.HandleFunc("POST /app/advanced-io/validate-filter", s.requireAuthSession(s.advioValidateFilter))
	mux.HandleFunc("POST /app/advanced-io/source", s.requireAuthSession(s.advioSource))
	mux.HandleFunc("POST /app/advanced-io/import", s.requireAuthSession(s.advioImport))
	mux.HandleFunc("POST /app/advanced-io/gep-mapping", s.requireAuthSession(s.advioGEPMapping))
	mux.HandleFunc("POST /app/advanced-io/config", s.requireAuthSession(s.advioConfig))

	// RDS / Remote Desktop (M21)
	mux.HandleFunc("GET /app/rds", s.requireAuthSession(s.pageRDS))
	mux.HandleFunc("POST /app/rds/config", s.requireAuthSession(s.rdsConfigForm))
	mux.HandleFunc("POST /app/rds/collection-script", s.requireAuthSession(s.rdsCollectionScript))
	mux.HandleFunc("POST /app/rds/remoteapp-script", s.requireAuthSession(s.rdsRemoteAppScript))
	mux.HandleFunc("POST /app/rds/fslogix-script", s.requireAuthSession(s.rdsFSLogixScript))

	// Microsoft Exchange (M20)
	mux.HandleFunc("GET /app/exchange", s.requireAuthSession(s.pageExchange))
	mux.HandleFunc("POST /app/exchange/config", s.requireAuthSession(s.exchangeConfigForm))
	mux.HandleFunc("POST /app/exchange/plans", s.requireAuthSession(s.exchangePlans))
	mux.HandleFunc("POST /app/exchange/onprem-script", s.requireAuthSession(s.exchangeOnpremScript))
	mux.HandleFunc("POST /app/exchange/online-script", s.requireAuthSession(s.exchangeOnlineScript))
	mux.HandleFunc("POST /app/exchange/policy-script", s.requireAuthSession(s.exchangePolicyScript))

	// Microsoft 365 / Entra ID (M19)
	mux.HandleFunc("GET /app/m365", s.requireAuthSession(s.pageM365))
	mux.HandleFunc("POST /app/m365/config", s.requireAuthSession(s.m365ConfigForm))
	mux.HandleFunc("POST /app/m365/user-plans", s.requireAuthSession(s.m365UserPlans))
	mux.HandleFunc("POST /app/m365/group-plans", s.requireAuthSession(s.m365GroupPlans))

	// Backup / restore (M32)
	mux.HandleFunc("GET /app/backup", s.requireAuthSession(s.exiger("admin", s.pageBackup)))
	mux.HandleFunc("POST /app/backup/create", s.requireAuthSession(s.exiger("admin", s.backupCreate)))
	mux.HandleFunc("POST /app/backup/verify", s.requireAuthSession(s.exiger("admin", s.backupVerify)))
	mux.HandleFunc("POST /app/backup/restore", s.requireAuthSession(s.exiger("admin", s.backupRestore)))

	// Local password vault
	mux.HandleFunc("GET /app/vault", s.requireAuthSession(s.exiger("reset_password", s.pageVault)))
	mux.HandleFunc("POST /app/vault/rechercher", s.requireAuthSession(s.exiger("reset_password", s.vaultRechercher)))
	mux.HandleFunc("POST /app/vault/supprimer", s.requireAuthSession(s.exiger("admin", s.vaultSupprimer)))
	mux.HandleFunc("POST /app/vault/purger", s.requireAuthSession(s.exiger("admin", s.vaultPurger)))

	// Multisite / multi-domaine (M25)
	mux.HandleFunc("GET /app/multisite", s.requireAuthSession(s.exiger("admin", s.pageMultisite)))
	mux.HandleFunc("POST /app/multisite/ajouter", s.requireAuthSession(s.exiger("admin", s.multisiteAjouter)))
	mux.HandleFunc("POST /app/multisite/supprimer", s.requireAuthSession(s.exiger("admin", s.multisiteSupprimer)))

	// RBAC: delegation of administration (M26)
	mux.HandleFunc("GET /app/rbac", s.requireAuthSession(s.exiger("admin", s.pageRBAC)))
	mux.HandleFunc("POST /app/rbac/ajouter", s.requireAuthSession(s.exiger("admin", s.rbacAjouter)))
	mux.HandleFunc("POST /app/rbac/supprimer", s.requireAuthSession(s.exiger("admin", s.rbacSupprimer)))

	// Advanced labels (M24)
	mux.HandleFunc("GET /app/label", s.requireAuthSession(s.pageLabel))
	mux.HandleFunc("POST /app/label/apercu", s.requireAuthSession(s.labelApercu))
	mux.HandleFunc("POST /app/label/trombinoscope", s.requireAuthSession(s.labelTrombinoscope))
	mux.HandleFunc("POST /app/label/mail", s.requireAuthSession(s.labelMail))
	mux.HandleFunc("POST /app/label/supprimer", s.requireAuthSession(s.labelSupprimer))

	// Group templates (M23)
	mux.HandleFunc("GET /app/group-templates", s.requireAuthSession(s.pageGroupTemplates))
	mux.HandleFunc("POST /app/group-templates/apercu", s.requireAuthSession(s.groupTemplatesApercu))
	mux.HandleFunc("POST /app/group-templates/instancier", s.requireAuthSession(s.groupTemplatesInstancier))
	mux.HandleFunc("POST /app/group-templates/dupliquer", s.requireAuthSession(s.groupTemplatesDupliquer))
	mux.HandleFunc("POST /app/group-templates/supprimer", s.requireAuthSession(s.groupTemplatesSupprimer))
	mux.HandleFunc("GET /app/group-templates/export", s.requireAuthSession(s.groupTemplatesExporter))

	// Self-service portal (M27)
	mux.HandleFunc("GET /app/portal", s.requireAuthSession(s.pagePortail))
	mux.HandleFunc("POST /app/portal/config", s.requireAuthSession(s.portailConfigForm))
	mux.HandleFunc("POST /app/portal/demarrer", s.requireAuthSession(s.portailDemarrer))
	mux.HandleFunc("POST /app/portal/arreter", s.requireAuthSession(s.portailArreter))
	mux.HandleFunc("POST /app/portal/approuver", s.requireAuthSession(s.portailApprouver))
	mux.HandleFunc("POST /app/portal/refuser", s.requireAuthSession(s.portailRefuser))
	mux.HandleFunc("GET /app/portal/etat", s.requireAuthSession(s.portailEtat))

	mux.HandleFunc("GET /app/api", s.requireAuthSession(s.exiger("admin", s.pageAPI)))
	mux.HandleFunc("POST /app/api/config", s.requireAuthSession(s.exiger("admin", s.apiConfigForm)))
	mux.HandleFunc("POST /app/api/demarrer", s.requireAuthSession(s.exiger("admin", s.apiDemarrer)))
	mux.HandleFunc("POST /app/api/arreter", s.requireAuthSession(s.exiger("admin", s.apiArreter)))
	mux.HandleFunc("GET /app/api/etat", s.requireAuthSession(s.exiger("admin", s.apiEtat)))
	mux.HandleFunc("POST /app/api/cles/creer", s.requireAuthSession(s.exiger("admin", s.apiCreerCle)))
	mux.HandleFunc("POST /app/api/cles/revoquer", s.requireAuthSession(s.exiger("admin", s.apiRevoquerCle)))
	mux.HandleFunc("POST /app/api/cles/supprimer", s.requireAuthSession(s.exiger("admin", s.apiSupprimerCle)))
	mux.HandleFunc("POST /app/api/webhooks/ajouter", s.requireAuthSession(s.exiger("admin", s.apiAjouterWebhook)))
	mux.HandleFunc("POST /app/api/webhooks/supprimer", s.requireAuthSession(s.exiger("admin", s.apiSupprimerWebhook)))
	mux.HandleFunc("POST /app/api/webhooks/tester", s.requireAuthSession(s.exiger("admin", s.apiTesterWebhook)))

	// Assistant IA (M29)
	mux.HandleFunc("GET /app/assistant", s.requireAuthSession(s.pageAssistant))
	mux.HandleFunc("POST /app/assistant/identifiant", s.requireAuthSession(s.assistantIdentifiant))
	mux.HandleFunc("POST /app/assistant/anomalies", s.requireAuthSession(s.assistantAnomalies))
	mux.HandleFunc("POST /app/assistant/cleanup", s.requireAuthSession(s.assistantCleanup))
	mux.HandleFunc("POST /app/assistant/securite", s.requireAuthSession(s.assistantSecurite))
	mux.HandleFunc("POST /app/assistant/journal", s.requireAuthSession(s.assistantJournal))

	// Compliance & security (M30)
	mux.HandleFunc("GET /app/compliance", s.requireAuthSession(s.exiger("admin", s.pageCompliance)))
	mux.HandleFunc("POST /app/compliance/config", s.requireAuthSession(s.exiger("admin", s.complianceConfigForm)))
	mux.HandleFunc("POST /app/compliance/mfa/status", s.requireAuthSession(s.exiger("admin", s.complianceMFAStatus)))
	mux.HandleFunc("POST /app/compliance/mfa/init", s.requireAuthSession(s.exiger("admin", s.complianceMFAInit)))
	mux.HandleFunc("POST /app/compliance/rgpd", s.requireAuthSession(s.exiger("admin", s.complianceRGPD)))
	mux.HandleFunc("POST /app/compliance/pso", s.requireAuthSession(s.exiger("admin", s.compliancePSO)))

	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.FS(mustSub("static")))))
	return mux
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

// accueil redirects to the dashboard if the session is open,
// to the login page otherwise.
func (s *Server) accueil(w http.ResponseWriter, r *http.Request) {
	if s.session(r) != nil {
		rediriger(w, r, "/app")
		return
	}
	s.renderSignIn(w, r)
}

func (s *Server) pageLogin(w http.ResponseWriter, r *http.Request) {
	if s.session(r) != nil {
		rediriger(w, r, "/app")
		return
	}
	s.renderSignIn(w, r)
}

// renderSignIn shows the sign-in page with the saved certificate settings.
func (s *Server) renderSignIn(w http.ResponseWriter, r *http.Request) {
	d := s.donnees(r, Tr(s.langue(r), "login.titre"))
	cfg, err := config.Load(s.opts.ConfigPath)
	d.VerifyCert = err != nil || cfg.LDAPSVerifierCertificat
	d.CACertPath = cfg.LDAPSCheminCertificatCA
	s.rendre(w, http.StatusOK, "login.html", d)
}

// connexion opens an administrator session and tests the AD link.
func (s *Server) connexion(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}

	langue := s.langue(r)
	domaine := strings.TrimSpace(r.PostFormValue("domaine"))
	controleur := strings.TrimSpace(r.PostFormValue("controleur"))
	utilisateur := strings.TrimSpace(r.PostFormValue("utilisateur"))
	motDePasse := r.PostFormValue("motdepasse") // never logged, never persisted to disk

	var erreurs []string
	if domaine == "" {
		erreurs = append(erreurs, Tr(langue, "erreur.domaine"))
	}
	if controleur == "" {
		erreurs = append(erreurs, Tr(langue, "erreur.controleur"))
	}
	if utilisateur == "" {
		erreurs = append(erreurs, Tr(langue, "erreur.utilisateur"))
	}
	caPath := strings.TrimSpace(r.PostFormValue("ca_cert_path"))
	if caPath != "" {
		if _, err := ad.LoadCA(caPath); err != nil {
			erreurs = append(erreurs, Tr(langue, "erreur.certificat_ca", err.Error()))
		}
	}
	if len(erreurs) > 0 {
		s.erreurs(w, erreurs)
		return
	}

	sess := &session{
		ID:          nouveauJeton(),
		Utilisateur: utilisateur,
		Domaine:     domaine,
		Controleur:  controleur,
		MotDePasse:  motDePasse,
		CreeLe:      time.Now(),

		SkipCertCheck: certCheckUnticked(r),
		CACertPath:    caPath,
	}
	pool, err := s.connectAD(r.Context(), sess)
	if err != nil && sess.MotDePasse != "" && unreachable(err) {
		// No controller answers: the modules that do not need the directory
		// stay usable, and getPool checks the password when one that does is
		// opened.
		sess.Offline = true
		err = nil
	}
	if err != nil {
		if s.journal != nil {
			entree := nouvelleEntree("connexion", utilisateur, "echec",
				fmt.Sprintf("Domain %s, controller %s: %v", domaine, controleur, err))
			entree.Utilisateur = utilisateur
			entree.Domaine = domaine
			_ = s.journal.Record(entree)
		}
		s.erreurs(w, []string{formaterErreurConnexion(err, langue)})
		return
	}

	s.mu.Lock()
	s.sessions[sess.ID] = sess
	if pool != nil {
		s.adPools[sess.ID] = pool
	}
	s.mu.Unlock()
	if pool != nil {
		s.saveCertSettings(sess)
	}

	http.SetCookie(w, &http.Cookie{
		Name:     cookieSession,
		Value:    sess.ID,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(dureeSession.Seconds()),
	})

	// Traceability: every login is logged (append-only).
	if s.journal != nil {
		detail := fmt.Sprintf("Domain %s, controller %s", domaine, controleur)
		if sess.LDAPFallback {
			detail += " (fallback to LDAP 389)"
		}
		if sess.Offline {
			detail += " (controller unreachable, password not checked)"
		}
		entree := nouvelleEntree("connexion", utilisateur, "succes", detail)
		entree.Utilisateur = utilisateur
		entree.Domaine = domaine
		_ = s.journal.Record(entree)
	}

	rediriger(w, r, "/app")
}

// certCheckUnticked tells whether the sign-in form asks not to verify the
// controller certificate. A browser does not send an unticked box, so a hidden
// field goes with it: a request without either one is verified.
func certCheckUnticked(r *http.Request) bool {
	values := r.PostForm["verify_cert"]
	return len(values) > 0 && !contains(values, "1")
}

// saveCertSettings keeps the certificate settings that have just worked for the
// next sign-in.
func (s *Server) saveCertSettings(sess *session) {
	cfg, err := config.Load(s.opts.ConfigPath)
	if err != nil || (cfg.LDAPSVerifierCertificat == !sess.SkipCertCheck && cfg.LDAPSCheminCertificatCA == sess.CACertPath) {
		return
	}
	if err := s.majConfig(func(c *config.AppConfig) {
		c.LDAPSVerifierCertificat = !sess.SkipCertCheck
		c.LDAPSCheminCertificatCA = sess.CACertPath
	}); err != nil {
		log.Printf("sign-in: saving the certificate settings: %v", err)
	}
}

// signInTimeout bounds each attempt to reach the controller at sign-in.
const signInTimeout = 5 * time.Second

// connectAD checks the password of sess against the controller, over LDAPS
// then over LDAP + StartTLS, and returns the pool it opened.
func (s *Server) connectAD(ctx context.Context, sess *session) (*ad.Pool, error) {
	if sess.MotDePasse == "" {
		// A directory may accept a bind without password as anonymous.
		return nil, ldap.NewError(ldap.LDAPResultInvalidCredentials, errors.New("empty password"))
	}
	pool, err := s.openPool(ctx, sess)
	if err == nil || refusedByDirectory(err) || certificateError(err) {
		return pool, err
	}
	var dnsErr *net.DNSError
	if !errors.As(err, &dnsErr) {
		sess.LDAPFallback = true
		var errLDAP error
		if pool, errLDAP = s.openPool(ctx, sess); errLDAP == nil {
			return pool, nil
		}
		sess.LDAPFallback = false
		if refusedByDirectory(errLDAP) || certificateError(errLDAP) {
			return nil, errLDAP
		}
	}
	return nil, err
}

// openPool opens the AD pool of a session and checks it with a first bind.
func (s *Server) openPool(ctx context.Context, sess *session) (*ad.Pool, error) {
	port := 636
	if sess.LDAPFallback {
		port = 389
	}
	pool, err := ad.NewPoolNoValidate(ad.Config{
		Domain:        sess.Domaine,
		Controller:    sess.Controleur,
		Port:          port,
		UseLDAPS:      !sess.LDAPFallback,
		AuthMethod:    ad.AuthSimple,
		BindDN:        sess.Utilisateur,
		BindPassword:  sess.MotDePasse,
		TLSSkipVerify: sess.SkipCertCheck,
		TLSCAPath:     sess.CACertPath,
		Timeout:       10 * time.Second,
		MaxConns:      10,
	})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, signInTimeout)
	defer cancel()
	conn, err := pool.Get(ctx)
	if err != nil {
		return nil, err
	}
	pool.Put(conn)
	utilisateur, domaine := sess.Utilisateur, sess.Domaine
	pool.SetPolicyProvider(func() ad.Policy { return s.politiquePour(utilisateur, domaine) })
	return pool, nil
}

// refusedByDirectory tells whether the controller answered and said no, as
// opposed to a connection that could not be set up.
func refusedByDirectory(err error) bool {
	var e *ldap.Error
	return errors.As(err, &e) && e.ResultCode != ldap.ErrorNetwork
}

// certificateError tells whether the controller certificate was refused. The
// LDAP library reports it as a network error, and as plain text for StartTLS.
func certificateError(err error) bool {
	var certErr *tls.CertificateVerificationError
	return errors.As(err, &certErr) || strings.Contains(err.Error(), "failed to verify certificate")
}

// unreachable tells whether err comes from the network, not from the
// controller's answer or its certificate.
func unreachable(err error) bool {
	if certificateError(err) {
		return false
	}
	var netErr net.Error
	return errors.As(err, &netErr) || errors.Is(err, context.DeadlineExceeded) ||
		ldap.IsErrorWithCode(err, ldap.ErrorNetwork)
}

// formaterErreurConnexion turns an AD error into a localized user message.
func formaterErreurConnexion(err error, langue string) string {
	msg := err.Error()
	msgLower := strings.ToLower(msg)

	switch {
	case certificateError(err) || strings.Contains(msgLower, "certificat") || strings.Contains(msgLower, "x509"):
		return Tr(langue, "erreur.connexion_ad_certificat", msg)
	case strings.Contains(msgLower, "invalid credentials") || strings.Contains(msgLower, "invalid dn") || strings.Contains(msgLower, "wrong password") || strings.Contains(msgLower, "account locked") || strings.Contains(msgLower, "logon failure") || strings.Contains(msgLower, "identifiant") || strings.Contains(msgLower, "verrouill"):
		return Tr(langue, "erreur.connexion_ad_bind")
	case strings.Contains(msgLower, "connection refused") || strings.Contains(msgLower, "timeout") || strings.Contains(msgLower, "no route") || strings.Contains(msgLower, "unreachable") || strings.Contains(msgLower, "refus") || strings.Contains(msgLower, "inaccessible") || strings.Contains(msgLower, "network"):
		return Tr(langue, "erreur.connexion_ad_reseau")
	case strings.Contains(msgLower, "tls"):
		// A controller without a certificate refuses StartTLS: nothing to verify.
		return Tr(langue, "erreur.connexion_ad_tls", msg)
	default:
		return Tr(langue, "erreur.connexion_ad") + ": " + msg
	}
}

// tableauBord displays the home page of the application.
func (s *Server) tableauBord(w http.ResponseWriter, r *http.Request) {
	sess := s.session(r)
	if sess == nil {
		rediriger(w, r, "/login")
		return
	}

	langue := s.langue(r)
	d := s.donnees(r, Tr(langue, "dash.titre"))
	d.Connecte = true
	d.Utilisateur = sess.Utilisateur
	d.Domaine = sess.Domaine
	d.Controleur = sess.Controleur
	d.LDAPFallback = sess.LDAPFallback

	// Statut AD avec avertissement si repli LDAP
	s.mu.Lock()
	d.ADOffline = sess.Offline
	s.mu.Unlock()
	switch {
	case d.ADOffline:
		d.StatutAD = Tr(langue, "statut.ad_hors_ligne")
	case sess.LDAPFallback:
		d.StatutAD = Tr(langue, "avertissement.ldap_fallback")
	default:
		d.StatutAD = Tr(langue, "statut.ad")
	}

	if s.journal != nil {
		entries, err := s.journal.List(audit.Filter{Limit: 8})
		if err == nil {
			d.Actions = entries
		}
		if n, err := s.journal.Count(); err == nil {
			d.NbActions = n
		}
	}

	s.rendre(w, http.StatusOK, "dashboard.html", d)
}

// deconnexion closes the session.
func (s *Server) deconnexion(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieSession); err == nil && c.Value != "" {
		s.mu.Lock()
		sess := s.sessions[c.Value]
		if pool, ok := s.adPools[c.Value]; ok {
			_ = pool.Close()
			delete(s.adPools, c.Value)
		}
		delete(s.sessions, c.Value)
		s.mu.Unlock()

		if s.journal != nil && sess != nil {
			entree := nouvelleEntree("deconnexion", sess.Utilisateur, "succes", "")
			entree.Utilisateur = sess.Utilisateur
			entree.Domaine = sess.Domaine
			_ = s.journal.Record(entree)
		}
	}
	http.SetCookie(w, &http.Cookie{Name: cookieSession, Value: "", Path: "/", MaxAge: -1})
	rediriger(w, r, "/login")
}

// changerTheme persists the chosen theme (the UI is switched on the client side by Alpine).
func (s *Server) changerTheme(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	valeur := strings.TrimSpace(r.PostFormValue("theme"))
	if valeur != "clair" && valeur != "sombre" {
		http.Error(w, "invalid theme", http.StatusBadRequest)
		return
	}
	if err := s.majConfig(func(c *config.AppConfig) { c.Theme = valeur }); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookieTheme, Value: valeur, Path: "/", MaxAge: 31536000})
	w.WriteHeader(http.StatusNoContent)
}

// changerLangue changes the language of the interface and reloads the current page.
func (s *Server) changerLangue(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	valeur := strings.TrimSpace(r.PostFormValue("langue"))
	if valeur != "fr" && valeur != "en" {
		http.Error(w, "invalid language", http.StatusBadRequest)
		return
	}
	if err := s.majConfig(func(c *config.AppConfig) { c.Langue = valeur }); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookieLangue, Value: valeur, Path: "/", MaxAge: 31536000})

	vers := cheminSeul(r.Header.Get("Hx-Current-URL"))
	if vers == "" {
		vers = cheminSeul(r.Referer())
	}
	if vers == "" {
		vers = "/login"
	}
	rediriger(w, r, vers)
}

// cheminSeul reduces a URL (absolute or relative) to its local path:
// only the current page is a valid redirection target, which rules out
// any open redirect coming from the client headers.
func cheminSeul(u string) string {
	if u == "" {
		return ""
	}
	parsed, err := url.Parse(u)
	if err != nil || parsed.Path == "" {
		return ""
	}
	if parsed.RawQuery != "" {
		return parsed.Path + "?" + parsed.RawQuery
	}
	return parsed.Path
}

// majConfig applies a change to the persisted configuration.
func (s *Server) majConfig(maj func(*config.AppConfig)) error {
	cfg, err := config.Load(s.opts.ConfigPath)
	if err != nil {
		return err
	}
	maj(&cfg)
	return config.Save(cfg, s.opts.ConfigPath)
}

// donnees builds the base model of a page.
func (s *Server) donnees(r *http.Request, titre string) PageData {
	langue := s.langue(r)
	theme := s.themeCourant(r)

	d := PageData{
		CheminCourant: r.URL.Path,
		Titre:         titre,
		Langue:        langue,
		Theme:         theme,
		Version:       s.opts.Version,
		Fragment:      r.Header.Get("HX-Request") == "true",
	}

	if chemin, err := s.cheminConfig(); err == nil {
		d.CheminConfig = chemin
	}
	// The injected log (tests, CLI) takes priority over the default path: what is
	// displayed is what is actually read.
	if s.opts.AuditPath != "" {
		d.CheminDonnees = s.opts.AuditPath
	} else if dir, err := config.DataDir(); err == nil {
		d.CheminDonnees = filepath.Join(dir, "journal.db")
	}
	return d
}

func (s *Server) cheminConfig() (string, error) {
	if s.opts.ConfigPath != "" {
		return s.opts.ConfigPath, nil
	}
	return config.DefaultPath()
}

// getPool returns the AD pool for the current session, or creates it if needed.
func (s *Server) getPool(sess *session) (*ad.Pool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// One pool per session: sharing it by user name would hand the access of a
	// signed-in administrator to a session opened with another password.
	if pool, ok := s.adPools[sess.ID]; ok {
		return pool, nil
	}
	open := s.openPool
	if sess.Offline {
		open = s.connectAD // the port to use is not known yet
	}
	pool, err := open(context.Background(), sess)
	if err != nil {
		return nil, err
	}
	// Keep nothing for a session closed in the meantime.
	if s.sessions[sess.ID] != sess {
		_ = pool.Close()
		return nil, errors.New("session closed")
	}
	sess.Offline = false
	s.adPools[sess.ID] = pool
	return pool, nil
}

// session returns the session tied to the request, or nil.
func (s *Server) session(r *http.Request) *session {
	c, err := r.Cookie(cookieSession)
	if err != nil || c.Value == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[c.Value]
	if !ok {
		return nil
	}
	if time.Since(sess.CreeLe) > dureeSession {
		delete(s.sessions, c.Value)
		// The portal or the API may still be running on this pool: it stays
		// usable, and only its idle connections are closed.
		if pool, ok := s.adPools[c.Value]; ok {
			pool.CloseIdle()
			delete(s.adPools, c.Value)
		}
		return nil
	}
	return sess
}

// langue reads the language cookie then the configuration.
func (s *Server) langue(r *http.Request) string {
	if c, err := r.Cookie(cookieLangue); err == nil {
		if c.Value == "fr" || c.Value == "en" {
			return c.Value
		}
	}
	if cfg, err := config.Load(s.opts.ConfigPath); err == nil && (cfg.Langue == "fr" || cfg.Langue == "en") {
		return cfg.Langue
	}
	return "en"
}

// themeCourant reads the theme cookie then the configuration.
func (s *Server) themeCourant(r *http.Request) string {
	if c, err := r.Cookie(cookieTheme); err == nil {
		if c.Value == "clair" || c.Value == "sombre" {
			return c.Value
		}
	}
	if cfg, err := config.Load(s.opts.ConfigPath); err == nil && (cfg.Theme == "clair" || cfg.Theme == "sombre") {
		return cfg.Theme
	}
	return "clair"
}

// rendre executes a page template (with the complete layout).
func (s *Server) rendre(w http.ResponseWriter, status int, page string, d PageData) {
	t, ok := s.pages[page]
	if !ok {
		http.Error(w, "unknown page: "+page, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	nom := "layout"
	if d.Fragment {
		nom = s.racines[page]
	}
	if err := t.ExecuteTemplate(w, nom, d); err != nil {
		// The stream has already started: trace rather than crash.
		fmt.Fprintf(os.Stderr, "ui: rendering %s: %v\n", page, err)
	}
}

// rendreFragment only executes the root template of a file (first
// {{define}}: "content" for a page, the name of the fragment otherwise), without
// a layout. This is the rendering meant for the HTMX targets (innerHTML) and the fetch()
// of the explorer: the response must be a standalone fragment, never a
// complete nested document.
func (s *Server) rendreFragment(w http.ResponseWriter, status int, fichier string, d PageData) {
	t, ok := s.pages[fichier]
	if !ok {
		http.Error(w, "unknown template: "+fichier, http.StatusInternalServerError)
		return
	}
	nom := s.racines[fichier]
	if nom == "" {
		http.Error(w, "template without {{define}}: "+fichier, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := t.ExecuteTemplate(w, nom, d); err != nil {
		fmt.Fprintf(os.Stderr, "ui: rendering fragment %s (%s): %v\n", fichier, nom, err)
	}
}

// regexpDefine extracts the {{define "nom"}} of a template.
var regexpDefine = regexp.MustCompile(`{{\s*define\s+"([^"]+)"\s*}}`)

// premierDefine returns the name of the first {{define}} of a template file
// (root of this file). Returns "" if the file defines none.
func premierDefine(brut []byte) string {
	// Ignoring the {{define}} nested in a Go comment does not apply
	// here: the templates of the repository do not comment out their definitions.
	if m := regexpDefine.FindSubmatch(brut); m != nil {
		return string(m[1])
	}
	return ""
}

// erreurs returns an HTML validation fragment (HTMX use, #erreurs target).
// The 422 status is interpreted by HTMX thanks to the
// "htmx:beforeSwap" fix of the layout template.
func (s *Server) erreurs(w http.ResponseWriter, messages []string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusUnprocessableEntity)
	var b strings.Builder
	for _, m := range messages {
		fmt.Fprintf(&b, `<p class="mt-1 text-sm font-medium text-red-600 dark:text-red-400">%s</p>`, html.EscapeString(m))
	}
	_, _ = w.Write([]byte(b.String()))
}

// erreur returns a single message (simple variant of erreurs).
func (s *Server) erreur(w http.ResponseWriter, message string) {
	s.erreurs(w, []string{message})
}

// rediriger answers with HX-Redirect when the request comes from HTMX, otherwise with
// a classic 303 redirection (form navigation).
func rediriger(w http.ResponseWriter, r *http.Request, vers string) {
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", vers)
		w.WriteHeader(http.StatusOK)
		return
	}
	http.Redirect(w, r, vers, http.StatusSeeOther)
}

// nouvelleEntree builds a log entry timestamped in UTC.
func nouvelleEntree(action, compte, resultat, detail string) models.ActionLogEntry {
	return models.ActionLogEntry{
		Timestamp:  time.Now().UTC().Format(time.RFC3339),
		ActionType: action,
		Compte:     compte,
		Resultat:   resultat,
		Detail:     detail,
	}
}

// nouveauJeton produces a random session identifier (128 bits).
func nouveauJeton() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

// horodatage formats an ISO 8601 timestamp for display
// (locales not supported: explicit numeric format).
func horodatage(valeur string) string {
	t, err := time.Parse(time.RFC3339, valeur)
	if err != nil {
		return valeur
	}
	return t.Local().Format("02/01/2006 15:04:05")
}

func mustSub(name string) fs.FS {
	sub, err := fs.Sub(web.FS, name)
	if err != nil {
		panic("ui: missing assets: " + err.Error())
	}
	return sub
}

// requireAuth checks the session and injects the AD pool into the context.
func (s *Server) requireAuth(handler func(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess := s.session(r)
		if sess == nil {
			if r.Header.Get("HX-Request") == "true" {
				w.Header().Set("HX-Redirect", "/login")
				w.WriteHeader(http.StatusOK)
			} else {
				http.Redirect(w, r, "/login", http.StatusSeeOther)
			}
			return
		}

		pool, err := s.getPool(sess)
		if err != nil {
			s.erreur(w, Tr(s.langue(r), "erreur.connexion_ad")+": "+err.Error())
			return
		}
		if r.Method == http.MethodPost && !strings.HasPrefix(r.URL.Path, "/app/explorer/") {
			// The action may change the directory: do not keep an old tree.
			defer pool.InvalidateCache()
		}
		handler(w, r, sess, pool)
	}
}

// requireAuthSession only checks the session, without requiring an AD pool.
// Useful for the routes that do not need the AD (progress, etc.).
func (s *Server) requireAuthSession(handler func(w http.ResponseWriter, r *http.Request, sess *session)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess := s.session(r)
		if sess == nil {
			if r.Header.Get("HX-Request") == "true" {
				w.Header().Set("HX-Redirect", "/login")
				w.WriteHeader(http.StatusOK)
			} else {
				http.Redirect(w, r, "/login", http.StatusSeeOther)
			}
			return
		}
		handler(w, r, sess)
	}
}

// ─── Users page ────────────────────────────────────────────────────────

func (s *Server) pageUsers(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	d := s.donnees(r, Tr(s.langue(r), "users.titre"))
	d.Connecte = true
	d.Utilisateur = sess.Utilisateur
	d.Domaine = sess.Domaine
	d.Controleur = sess.Controleur

	// Default OU for the import
	if cfg, err := config.Load(s.opts.ConfigPath); err == nil && cfg.OUParenteClasses != "" {
		d.CheminConfig = cfg.OUParenteClasses
	}

	s.rendre(w, http.StatusOK, "users.html", d)
}

// usersImport loads a CSV and builds the import plan (simulation).
func (s *Server) usersImport(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	if err := r.ParseMultipartForm(10 << 20); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.fichier_trop_gros"))
		return
	}

	file, _, err := r.FormFile("csv_file")
	if err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.csv_manquant"))
		return
	}
	defer file.Close()

	// Parse the CSV (encoding and separator are detected)
	records, err := csvfile.Read(file)
	if err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.csv_invalide"))
		return
	}

	if len(records) < 2 {
		s.erreur(w, Tr(s.langue(r), "erreur.csv_vide"))
		return
	}

	// Header → indices
	header := records[0]
	indices := csvfile.Indexes(header)

	get := func(row []string, key string) string {
		if idx, ok := indices[key]; ok && idx < len(row) {
			return strings.TrimSpace(row[idx])
		}
		return ""
	}

	// Build the raw rows
	var rows []importRow
	for _, rec := range records[1:] {
		rows = append(rows, importRow{
			Prenom: get(rec, "prenom"),
			Nom:    get(rec, "nom"),
			OU:     get(rec, "ou"),
			Classe: get(rec, "classe"),
			Email:  get(rec, "email"),
		})
	}

	// Load the config for the identifier/password/mail generation
	cfg, _ := config.Load(s.opts.ConfigPath)

	// Complete simulation: generation + duplicate detection + AD check
	simulated := s.simulerCreationUsers(sess, pool, rows, cfg, s.langue(r))

	// Store the simulation in the session for the later execution
	sid := s.getSessionID(r)
	if sid != "" {
		s.mu.Lock()
		if sess, ok := s.sessions[sid]; ok {
			sess.DerniereSimulation = simulated
			s.sessions[sid] = sess
		}
		s.mu.Unlock()
	}

	// Render the simulation template (HTMX fragment or complete page).
	s.rendreSimulationUsers(w, r, sess, simulated)
}

// simulerCreationUsers performs the complete simulation of the user creation
func (s *Server) simulerCreationUsers(sess *session, pool *ad.Pool, rows []importRow, cfg config.AppConfig, langue string) []models.GeneratedUser {
	var simulated []models.GeneratedUser
	var usedIdents []string
	var usedEmails []string

	// Determine the account type (student by default)
	accountType := models.AccountEleve

	existingIdents, identsErr := s.getExistingSAMAccountNames(sess, pool)

	hasOU := ouExists(context.Background(), pool)
	findGroups := findClassGroups(context.Background(), pool, config.DomaineToBaseDN(sess.Domaine))
	for _, row := range rows {
		gu := models.GeneratedUser{
			Source: models.RawUserRow{
				Prenom: row.Prenom, Nom: row.Nom, OU: row.OU, Classe: row.Classe, Email: row.Email,
			},
		}

		// Basic validation
		if row.Prenom == "" || row.Nom == "" {
			gu.Erreur = Tr(langue, "erreur.csv_invalide") + ": missing first/last name"
			simulated = append(simulated, gu)
			continue
		}

		// Identifier generation + resolution of the duplicates in the batch (same
		// engine as the Python version: formats, duplicate rules, 20-character
		// limit of the sAMAccountName).
		existant := make(map[string]bool, len(usedIdents))
		for _, ident := range usedIdents {
			existant[ident] = true
		}
		engine := cfg.MoteurIdentifiants(accountType)
		identifiant, doublon, err := engine.GenererUnique(row.Prenom, row.Nom, existant)
		if err != nil {
			gu.Erreur = err.Error()
			simulated = append(simulated, gu)
			continue
		}
		gu.Identifiant, gu.DoublonResolu = identifiant, doublon
		usedIdents = append(usedIdents, gu.Identifiant)

		// Check against the existing AD accounts, also under the identifier
		// that version 1.x gave to the same name
		if existingIdents[strings.ToLower(gu.Identifiant)] ||
			existingIdents[strings.ToLower(engine.V1Identifier(row.Prenom, row.Nom))] {
			gu.DoublonAD = true
			gu.Erreur = Tr(langue, "users.doublon_ad")
		} else if identsErr != nil {
			// Without the list, a duplicate would only show up at the creation.
			gu.Erreur = Tr(langue, "erreur.connexion_ad") + ": " + identsErr.Error()
		}

		// Password generation
		mdp, _ := cfg.GeneratePassword(cfg.PolitiqueMDPEleve)
		gu.MotDePasse = mdp

		// Mail generation
		domaineMail := cfg.DomaineMail
		if domaineMail == "" {
			domaineMail = strings.ToLower(sess.Domaine)
		}
		gu.AdresseMail = cfg.GenerateEmail(row.Prenom, row.Nom, domaineMail)
		if contains(usedEmails, gu.AdresseMail) {
			// Resolve a duplicate mail
			base := strings.Split(gu.AdresseMail, "@")[0]
			domain := strings.Split(gu.AdresseMail, "@")[1]
			resolved, _ := cfg.ResolveDuplicate(base, usedEmails, cfg.RegleDoublons)
			gu.AdresseMail = resolved + "@" + domain
		}
		usedEmails = append(usedEmails, gu.AdresseMail)

		// Target OU
		gu.OUCible = config.NormalizeOU(row.OU, config.DomaineToBaseDN(sess.Domaine))
		if gu.OUCible == "" && row.Classe != "" {
			gu.OUCible = config.ClassOU(row.Classe, cfg.OUParenteClasses, config.DomaineToBaseDN(sess.Domaine))
			gu.ClassOUMissing = !hasOU(gu.OUCible)
		} else if gu.OUCible == "" {
			gu.OUCible = "OU=Eleves," + config.DomaineToBaseDN(sess.Domaine)
		}

		// Automatic class group
		if cfg.GroupesClasseAuto && row.Classe != "" {
			group, err := classGroupDN(row.Classe, gu.OUCible, config.DomaineToBaseDN(sess.Domaine), hasOU, findGroups)
			if errors.Is(err, errProtectedGroup) {
				gu.Erreur = Tr(langue, "users.groupe_protege")
			} else if err != nil {
				gu.Erreur = Tr(langue, "erreur.connexion_ad") + ": " + err.Error()
			}
			gu.Groupe = group
		}

		simulated = append(simulated, gu)
	}

	return simulated
}

// getExistingSAMAccountNames gets all the sAMAccountName values existing in the AD
func (s *Server) getExistingSAMAccountNames(sess *session, pool *ad.Pool) (map[string]bool, error) {
	result := make(map[string]bool)
	// Search in the domain base
	baseDN := config.DomaineToBaseDN(sess.Domaine)
	users, err := pool.UserSearch(context.Background(), baseDN, "", nil, 1000)
	if err != nil {
		return nil, err
	}
	for _, u := range users {
		result[strings.ToLower(u.SAMAccountName)] = true
	}
	return result, nil
}

// contains checks whether a string is in a slice
func contains(slice []string, item string) bool {
	for _, s := range slice {
		if strings.EqualFold(s, item) {
			return true
		}
	}
	return false
}

// getSessionID extracts the session ID from the request
func (s *Server) getSessionID(r *http.Request) string {
	c, err := r.Cookie(cookieSession)
	if err != nil || c.Value == "" {
		return ""
	}
	return c.Value
}

// ─── Users: simulation & execution ─────────────────────────────────────

func (s *Server) usersSimulate(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	// Get the simulation stored in the session
	sid := s.getSessionID(r)
	if sid == "" {
		s.erreur(w, Tr(s.langue(r), "users.aucune_simulation"))
		return
	}

	s.mu.Lock()
	sessionData, ok := s.sessions[sid]
	s.mu.Unlock()

	if !ok || sessionData.DerniereSimulation == nil {
		s.erreur(w, Tr(s.langue(r), "users.aucune_simulation"))
		return
	}

	s.rendreSimulationUsers(w, r, sess, sessionData.DerniereSimulation)
}

func (s *Server) usersExecute(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	sid := s.getSessionID(r)
	if sid == "" {
		s.erreur(w, Tr(s.langue(r), "users.aucune_simulation"))
		return
	}

	// Get the simulation
	s.mu.Lock()
	sessionData, ok := s.sessions[sid]
	s.mu.Unlock()

	if !ok || sessionData.DerniereSimulation == nil {
		s.erreur(w, Tr(s.langue(r), "users.aucune_simulation"))
		return
	}

	// Parse the form
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}

	forcerMdp := r.FormValue("forcer_mdp") == "1"

	// Only the rows left ticked in the simulation table are executed.
	sel, err := lignesSelectionnees(r, len(sessionData.DerniereSimulation))
	if err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	erreursLignes := make([]string, len(sessionData.DerniereSimulation))
	for i, gu := range sessionData.DerniereSimulation {
		erreursLignes[i] = gu.Erreur
	}
	if aucuneLigneValide(erreursLignes, sel) {
		s.erreur(w, Tr(s.langue(r), "simulation.aucune_ligne"))
		return
	}

	// Create a tracking operation with a cancellable context (A12).
	opID, opCtx := s.nouvelOperation("users")
	total := len(sessionData.DerniereSimulation)

	var resultLines []MigrationExecLine
	groupesVus := make(map[string]bool)
	classOUs := &classOUCreator{exists: ouExists(r.Context(), pool), create: pool.OUCreate}
	if r.FormValue("create_ous") == "1" {
		classOUs.missing = missingClassOUs(sessionData.DerniereSimulation)
	}
	passwords := &passwordKeeper{open: s.ouvrirCoffreUI}
	defer passwords.close()
	crees, echecs := 0, 0
	var handout []map[string]any
	// Also shown after a cancellation: the accounts already created stay.
	showResult := func() {
		s.setHandout(sid, handoutUsers, handout)
		d := s.donnees(r, Tr(s.langue(r), "users.execute_titre"))
		d.Resultat = &ExecuteResult{Crees: crees, Echecs: echecs, Lignes: resultLines}
		d.LDAPFallback = sess.LDAPFallback
		s.rendre(w, http.StatusOK, "users_execute.html", d)
	}
	failed := func(gu models.GeneratedUser, detail string) {
		resultLines = append(resultLines, MigrationExecLine{
			Prenom: gu.Source.Prenom, Nom: gu.Source.Nom, Identifiant: gu.Identifiant,
			Statut: "echec", Detail: detail,
		})
		echecs++
	}
	record := func(gu models.GeneratedUser, result, detail string) {
		if s.journal == nil {
			return
		}
		entree := nouvelleEntree("creation_utilisateur", gu.Identifiant, result,
			fmt.Sprintf("First name: %s, Last name: %s. %s", gu.Source.Prenom, gu.Source.Nom, detail))
		entree.Utilisateur = sess.Utilisateur
		entree.Domaine = sess.Domaine
		_ = s.journal.Record(entree)
	}

	for i, gu := range sessionData.DerniereSimulation {
		// Check for a cancellation before each row (A12).
		if progress.Annulable(opCtx) {
			s.terminerOperation(opID, false, Tr(s.langue(r), "progress.annulee"), "")
			showResult()
			return
		}

		s.majProgression(opID, i, fmt.Sprintf("%s %s", gu.Identifiant, gu.NomComplet()))

		if gu.Erreur != "" {
			// Row in error, do not try to create it
			failed(gu, gu.Erreur)
			continue
		}
		if !sel[i] {
			continue
		}
		gu = applyRowEdits(r.Form, i, gu)

		// Build the creation parameters
		params := ad.UserCreateParams{
			SAMAccountName:    gu.Identifiant,
			UserPrincipalName: gu.Identifiant + "@" + sess.Domaine,
			DisplayName:       gu.Source.Prenom + " " + gu.Source.Nom,
			GivenName:         gu.Source.Prenom,
			SN:                gu.Source.Nom,
			InitialPassword:   gu.MotDePasse,
			OU:                gu.OUCible,
			Description:       "Created with EduSync-AD",
			Email:             gu.AdresseMail,
			Enabled:           true,
			Groups:            []string{},
		}
		// Before the group, which may have to be created in this OU.
		ouCreated, err := classOUs.ensure(opCtx, gu.OUCible)
		if err != nil {
			failed(gu, err.Error())
			record(gu, "echec", err.Error())
			continue
		}
		if gu.Groupe != "" {
			// Class groups are created on first use (groupes_classe_auto):
			// a missing one would otherwise make the account creation fail.
			if err := assurerGroupe(opCtx, pool, gu.Groupe, groupesVus); err != nil {
				failed(gu, err.Error())
				record(gu, "echec", err.Error())
				continue
			}
			params.Groups = []string{gu.Groupe}
		}

		// AD simulation (final check)
		simResult, err := pool.UserCreateSimulate(opCtx, params)
		if err != nil || !simResult.WouldSucceed {
			detail := ""
			if err != nil {
				detail = err.Error()
			} else {
				detail = simResult.Error
			}
			failed(gu, detail)
			record(gu, "echec", detail)
			continue
		}

		// Real execution
		createdUser, err := pool.UserCreate(opCtx, params)
		if err != nil {
			failed(gu, err.Error())
			record(gu, "echec", err.Error())
			continue
		}

		// Profile and home folder of the OU: a failure does not undo the account.
		detail := "Created in " + gu.OUCible
		if ouCreated {
			detail += " ; OU created"
		}
		if note := passwords.keep(createdUser.SAMAccountName, gu.MotDePasse); note != "" {
			detail += " ; " + note
		}
		if forcerMdp {
			if err := pool.PasswordExpire(opCtx, createdUser.DN); err != nil {
				detail += " ; password change at first sign-in not set: " + err.Error()
			}
		}
		applied, err := grouptemplates.ApplyToAccount(opCtx, pool, s.dossierConfig(), createdUser.DN, gu.Identifiant)
		for _, item := range applied {
			detail += " ; " + item
		}
		if err != nil {
			detail += " ; " + strings.ReplaceAll(err.Error(), "\n", " ; ")
		}

		record(gu, "succes", detail)

		resultLines = append(resultLines, MigrationExecLine{
			Prenom: gu.Source.Prenom, Nom: gu.Source.Nom, Identifiant: gu.Identifiant,
			Statut: "succes", Detail: detail,
		})
		handout = append(handout, handoutRow(createdUser.DN, createdUser.SAMAccountName, gu.NomComplet(), gu.MotDePasse))
		crees++
	}

	// Mark the operation as finished.
	s.majProgression(opID, total, Tr(s.langue(r), "progress.termine"))
	s.terminerOperation(opID, true, Tr(s.langue(r), "progress.termine"), "")

	// Clean up the simulation
	s.mu.Lock()
	if sessionData, ok := s.sessions[sid]; ok {
		sessionData.DerniereSimulation = nil
		s.sessions[sid] = sessionData
	}
	s.mu.Unlock()

	showResult()
}

// ─── Password page ─────────────────────────────────────────────────────

func (s *Server) pagePassword(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	d := s.donnees(r, Tr(s.langue(r), "pwd.titre"))
	d.Connecte = true
	d.Utilisateur = sess.Utilisateur
	d.Domaine = sess.Domaine
	d.Controleur = sess.Controleur
	d.ModePwd = r.URL.Query().Get("mode")
	if d.ModePwd != "group" && d.ModePwd != "csv" {
		d.ModePwd = "ou"
	}
	s.rendre(w, http.StatusOK, "password.html", d)
}

func (s *Server) passwordSimulate(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	// The CSV form is multipart, the OU and group forms are not. ParseForm alone
	// would leave the multipart fields, "mode" included, out of r.Form.
	if err := r.ParseMultipartForm(10 << 20); err != nil && !errors.Is(err, http.ErrNotMultipart) {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}

	mode := r.FormValue("mode")
	ou := r.FormValue("ou")
	groupDN := r.FormValue("group_dn")
	policyName := r.FormValue("policy")
	forceChange := r.FormValue("force_change") == "1"

	cfg, _ := config.Load(s.opts.ConfigPath)

	// Determine the policy
	policy := cfg.PolitiqueMDPEleve
	if policyName == "personnel" {
		policy = cfg.PolitiqueMDPPersonnel
	}

	// Reset parameters
	params := ad.PasswordResetParams{
		OU:          ou,
		GroupDN:     groupDN,
		Policy:      s.configPolicyToADPolicy(policy),
		ForceChange: forceChange,
		DryRun:      true, // Simulation
	}

	var results []ad.PasswordResetResult
	var err error

	switch mode {
	case "ou":
		if ou == "" {
			s.erreur(w, Tr(s.langue(r), "pwd.erreur_ou_vide"))
			return
		}
		params.OU = ou
		results, err = pool.PasswordResetBulk(r.Context(), params)
	case "group":
		if groupDN == "" {
			s.erreur(w, Tr(s.langue(r), "pwd.erreur_groupe_vide"))
			return
		}
		params.GroupDN = groupDN
		results, err = pool.PasswordResetBulk(r.Context(), params)
	case "csv":
		file, _, err := r.FormFile("csv_file")
		if err != nil {
			s.erreur(w, Tr(s.langue(r), "erreur.csv_manquant"))
			return
		}
		defer file.Close()

		records, err := csvfile.Read(file)
		if err != nil {
			s.erreur(w, Tr(s.langue(r), "erreur.csv_invalide"))
			return
		}

		if len(records) < 2 {
			s.erreur(w, Tr(s.langue(r), "erreur.csv_vide"))
			return
		}

		header := records[0]
		indices := csvfile.Indexes(header)

		get := func(row []string, key string) string {
			if idx, ok := indices[key]; ok && idx < len(row) {
				return strings.TrimSpace(row[idx])
			}
			return ""
		}

		var targetDNs []string
		for _, rec := range records[1:] {
			dn := get(rec, "identifiant")
			if dn == "" {
				dn = get(rec, "samaccountname")
			}
			if dn != "" {
				targetDNs = append(targetDNs, dn)
			}
		}

		if len(targetDNs) == 0 {
			s.erreur(w, Tr(s.langue(r), "erreur.csv_vide"))
			return
		}

		// For each DN, run an individual simulation
		results = make([]ad.PasswordResetResult, 0, len(targetDNs))
		for _, dn := range targetDNs {
			singleParams := params
			singleParams.TargetDN = dn
			singleParams.OU = ""
			singleParams.GroupDN = ""
			r, err := pool.PasswordResetBulk(r.Context(), singleParams)
			if err != nil {
				results = append(results, ad.PasswordResetResult{
					UserDN: dn, Error: fmt.Sprintf("simulation: %v", err),
				})
			} else if len(r) > 0 {
				results = append(results, r[0])
			}
		}
	default:
		s.erreur(w, Tr(s.langue(r), "pwd.erreur_mode_invalide"))
		return
	}

	if err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.connexion_ad")+": "+err.Error())
		return
	}

	// Convert for the template
	lines := make([]PasswordSimLine, len(results))
	valides, erreurs := 0, 0
	for i, res := range results {
		generated := res.Generated
		if res.NewPassword == "" && generated {
			// Generate a password for display (simulation)
			pwd, _ := params.Policy.Generate()
			res.NewPassword = pwd
		}
		lines[i] = PasswordSimLine{
			Prenom:      res.DisplayName, // The first/last names are not available separately here
			Nom:         "",
			Identifiant: res.SAMAccountName,
			Mail:        "",
			NouveauMDP:  res.NewPassword,
			OUCible:     res.UserDN,
			Erreur:      res.Error,
		}
		if res.Error != "" {
			erreurs++
		} else {
			valides++
		}
	}

	// Store the simulation in the session
	sid := s.getSessionID(r)
	if sid != "" {
		s.mu.Lock()
		if sess, ok := s.sessions[sid]; ok {
			sess.DerniereSimPassword = results
			sess.DerniereSimPasswordParams = params
			s.sessions[sid] = sess
		}
		s.mu.Unlock()
	}

	d := s.donnees(r, Tr(s.langue(r), "pwd.simulate_titre"))
	d.SimulationPwd = &PasswordSimResult{
		Lignes:  lines,
		Valides: valides,
		Erreurs: erreurs,
		Total:   len(lines),
	}
	d.LDAPFallback = sess.LDAPFallback
	d.ForceChange = forceChange

	s.rendre(w, http.StatusOK, "password_simulate.html", d)
}

func (s *Server) passwordExecute(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}

	forceChange := r.FormValue("force_change") == "1"

	sid := s.getSessionID(r)
	if sid == "" {
		s.erreur(w, Tr(s.langue(r), "pwd.aucune_simulation"))
		return
	}

	s.mu.Lock()
	sessionData, ok := s.sessions[sid]
	s.mu.Unlock()

	if !ok || sessionData.DerniereSimPassword == nil {
		s.erreur(w, Tr(s.langue(r), "pwd.aucune_simulation"))
		return
	}

	// Only the rows left ticked in the simulation table are executed.
	sim := sessionData.DerniereSimPassword
	sel, err := lignesSelectionnees(r, len(sim))
	if err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	erreursLignes := make([]string, len(sim))
	for i, res := range sim {
		erreursLignes[i] = res.Error
	}
	if aucuneLigneValide(erreursLignes, sel) {
		s.erreur(w, Tr(s.langue(r), "simulation.aucune_ligne"))
		return
	}

	// Reset exactly the accounts shown in the simulation, one by one, instead
	// of resolving the OU, group or CSV target again (it may have changed, and
	// a CSV run has no OU or group to replay).
	params := sessionData.DerniereSimPasswordParams
	params.DryRun = false
	params.ForceChange = forceChange
	params.OU, params.GroupDN = "", ""

	var results []ad.PasswordResetResult
	for i, simRes := range sim {
		if simRes.Error != "" {
			results = append(results, simRes)
			continue
		}
		if !sel[i] {
			continue
		}
		if r.Context().Err() != nil {
			break // client gone: stop instead of resetting the remaining rows
		}
		if simRes.UserDN == "" {
			// Never call PasswordResetBulk without a target: with no DN, OU
			// or group it would reset every account under the base DN.
			simRes.Error = "no account DN in the simulation"
			results = append(results, simRes)
			continue
		}
		single := params
		single.TargetDN = simRes.UserDN
		res, err := pool.PasswordResetBulk(r.Context(), single)
		if err != nil {
			results = append(results, ad.PasswordResetResult{
				UserDN: simRes.UserDN, SAMAccountName: simRes.SAMAccountName,
				DisplayName: simRes.DisplayName, Error: err.Error(),
			})
			continue
		}
		results = append(results, res...)
	}

	var resultLines []MigrationExecLine
	crees, echecs := 0, 0
	var handout []map[string]any
	passwords := &passwordKeeper{open: s.ouvrirCoffreUI}
	defer passwords.close()

	for _, res := range results {
		if res.Error != "" {
			resultLines = append(resultLines, MigrationExecLine{
				Identifiant: res.SAMAccountName,
				NouveauMDP:  res.NewPassword,
				Statut:      "echec",
				Detail:      res.Error,
			})
			echecs++
		} else {
			// Log
			if s.journal != nil {
				entree := nouvelleEntree("reinitialisation_mdp", res.SAMAccountName, "succes",
					fmt.Sprintf("OU: %s, generated: %v", res.UserDN, res.Generated))
				entree.Utilisateur = sess.Utilisateur
				entree.Domaine = sess.Domaine
				_ = s.journal.Record(entree)
			}
			detail := "Reset successfully"
			if note := passwords.keep(res.SAMAccountName, res.NewPassword); note != "" {
				detail += " ; " + note
			}
			resultLines = append(resultLines, MigrationExecLine{
				Identifiant: res.SAMAccountName,
				NouveauMDP:  res.NewPassword,
				Statut:      "succes",
				Detail:      detail,
			})
			handout = append(handout, handoutRow(res.UserDN, res.SAMAccountName, res.DisplayName, res.NewPassword))
			crees++
		}
	}

	s.setHandout(sid, handoutPassword, handout)

	// Clean up the simulation
	s.mu.Lock()
	if sessionData, ok := s.sessions[sid]; ok {
		sessionData.DerniereSimPassword = nil
		sessionData.DerniereSimPasswordParams = ad.PasswordResetParams{}
		s.sessions[sid] = sessionData
	}
	s.mu.Unlock()

	d := s.donnees(r, Tr(s.langue(r), "pwd.execute_titre"))
	d.ResultatPwd = &PasswordExecResult{
		Crees:  crees,
		Echecs: echecs,
		Lignes: resultLines,
	}
	d.LDAPFallback = sess.LDAPFallback

	s.rendre(w, http.StatusOK, "password_execute.html", d)
}

// configPolicyToADPolicy converts models.PasswordPolicy to ad.PasswordPolicy
func (s *Server) configPolicyToADPolicy(p models.PasswordPolicy) ad.PasswordPolicy {
	return ad.PasswordPolicy{
		Length:           p.Longueur,
		RequireUppercase: p.Majuscules,
		RequireDigits:    p.Chiffres,
		RequireSpecial:   p.CaracteresSpeciaux,
		ForbidUserInfo:   p.MotDePasseIdentique,
		MaxAgeDays:       0,
		HistorySize:      0,
		MinAgeDays:       0,
	}
}

// ─── Migration page ────────────────────────────────────────────────────

func (s *Server) pageMigration(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	d := s.donnees(r, Tr(s.langue(r), "migration.titre"))
	d.Connecte = true
	d.Utilisateur = sess.Utilisateur
	d.Domaine = sess.Domaine
	d.Controleur = sess.Controleur
	s.rendre(w, http.StatusOK, "migration.html", d)
}

func (s *Server) migrationPlan(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	if err := r.ParseMultipartForm(10 << 20); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.fichier_trop_gros"))
		return
	}

	file, _, err := r.FormFile("csv_file")
	if err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.csv_manquant"))
		return
	}
	defer file.Close()

	records, err := csvfile.Read(file)
	if err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.csv_invalide"))
		return
	}

	if len(records) < 2 {
		s.erreur(w, Tr(s.langue(r), "erreur.csv_vide"))
		return
	}

	// Header → indices
	header := records[0]
	indices := csvfile.Indexes(header)

	get := func(row []string, key string) string {
		if idx, ok := indices[key]; ok && idx < len(row) {
			return strings.TrimSpace(row[idx])
		}
		return ""
	}

	type importRow struct {
		Identifiant, OUSource, OUCible, Prenom, Nom string
	}
	var rows []importRow
	for _, rec := range records[1:] {
		rows = append(rows, importRow{
			Identifiant: get(rec, "identifiant"),
			OUSource:    get(rec, "ou_source"),
			OUCible:     get(rec, "ou_cible"),
			Prenom:      get(rec, "prenom"),
			Nom:         get(rec, "nom"),
		})
	}

	// Build the migration plan
	var adRows []ad.MigrationRow
	for _, row := range rows {
		adRows = append(adRows, ad.MigrationRow{
			SAMAccountName: row.Identifiant,
			SourceOU:       row.OUSource,
			TargetOU:       row.OUCible,
		})
	}

	plan, err := pool.MigrationPlanFromCSV(r.Context(), adRows)
	if err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.connexion_ad")+": "+err.Error())
		return
	}

	// Convert for the template
	lines := make([]MigrationPlanLine, len(plan.Rows))
	for i, row := range plan.Rows {
		lines[i] = MigrationPlanLine{
			Identifiant: row.SAMAccountName,
			NomComplet:  row.DisplayName,
			OUSource:    row.SourceOU,
			OUCible:     row.TargetOU,
			Action:      s.actionLabel(row, s.langue(r)),
			Erreur:      row.Error,
		}
	}

	// Store the plan in the session
	sid := s.getSessionID(r)
	if sid != "" {
		s.mu.Lock()
		if sess, ok := s.sessions[sid]; ok {
			sess.DernierPlanMigration = plan
			s.sessions[sid] = sess
		}
		s.mu.Unlock()
	}

	d := s.donnees(r, Tr(s.langue(r), "migration.plan_titre"))
	d.PlanMigration = &MigrationPlanResult{
		Lignes:   lines,
		Total:    plan.Total,
		WillMove: plan.WillMove,
		WillSkip: plan.WillSkip,
	}
	d.LDAPFallback = sess.LDAPFallback

	s.rendre(w, http.StatusOK, "migration_plan.html", d)
}

func (s *Server) migrationSimulate(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	sid := s.getSessionID(r)
	if sid == "" {
		s.erreur(w, Tr(s.langue(r), "migration.aucune_plan"))
		return
	}

	s.mu.Lock()
	sessionData, ok := s.sessions[sid]
	s.mu.Unlock()

	if !ok || sessionData.DernierPlanMigration == nil {
		s.erreur(w, Tr(s.langue(r), "migration.aucune_plan"))
		return
	}

	// Only the rows left ticked in the plan go on to the simulation; the
	// filtered plan replaces the stored one so execute works on the same rows.
	sel, err := lignesSelectionnees(r, len(sessionData.DernierPlanMigration.Rows))
	if err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	plan := filtrerPlanMigration(sessionData.DernierPlanMigration, sel)
	if plan.WillMove+plan.WillSkip == 0 {
		s.erreur(w, Tr(s.langue(r), "simulation.aucune_ligne"))
		return
	}
	s.mu.Lock()
	sessionData.PlanMigrationSimule = plan
	s.mu.Unlock()

	_, err = pool.MigrationSimulate(r.Context(), plan)
	if err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.connexion_ad")+": "+err.Error())
		return
	}

	// Convert for the template
	lines := make([]MigrationSimLine, len(plan.Rows))
	valides, erreurs := 0, 0
	for i, row := range plan.Rows {
		lines[i] = MigrationSimLine{
			Identifiant: row.SAMAccountName,
			NomComplet:  row.DisplayName,
			OUSource:    row.SourceOU,
			OUCible:     row.TargetOU,
			Action:      s.actionLabel(row, s.langue(r)),
			Erreur:      row.Error,
		}
		if row.Error != "" {
			erreurs++
		} else if row.SourceOU != row.TargetOU {
			valides++
		} else {
			valides++ // skip is also counted as valid
		}
	}

	d := s.donnees(r, Tr(s.langue(r), "migration.simulation_titre"))
	d.SimulationMigration = &MigrationSimResult{
		Lignes:  lines,
		Total:   len(lines),
		Valides: valides,
		Erreurs: erreurs,
	}
	d.LDAPFallback = sess.LDAPFallback

	s.rendre(w, http.StatusOK, "migration_simulate.html", d)
}

func (s *Server) migrationExecute(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	sid := s.getSessionID(r)
	if sid == "" {
		s.erreur(w, Tr(s.langue(r), "migration.aucune_plan"))
		return
	}

	s.mu.Lock()
	sessionData, ok := s.sessions[sid]
	s.mu.Unlock()

	if !ok || sessionData.PlanMigrationSimule == nil {
		s.erreur(w, Tr(s.langue(r), "migration.aucune_plan"))
		return
	}

	// Only the rows left ticked in the simulation table are executed.
	sel, err := lignesSelectionnees(r, len(sessionData.PlanMigrationSimule.Rows))
	if err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	plan := filtrerPlanMigration(sessionData.PlanMigrationSimule, sel)
	if plan.WillMove+plan.WillSkip == 0 {
		s.erreur(w, Tr(s.langue(r), "simulation.aucune_ligne"))
		return
	}
	err = pool.MigrationExecute(r.Context(), plan)
	if err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.connexion_ad")+": "+err.Error())
		return
	}

	// Automatic class groups (after migration)
	cfg, _ := config.Load(s.opts.ConfigPath)
	if cfg.GroupesClasseAuto {
		// For each target OU that received students, sync the group
		targetOUs := make(map[string]bool)
		for _, row := range plan.Rows {
			if row.Error == "" && row.SourceOU != row.TargetOU {
				targetOUs[row.TargetOU] = true
			}
		}
		for ou := range targetOUs {
			_ = pool.MigrationGroupsByOU(r.Context(), ou, "Classe")
		}
	}

	var resultLines []MigrationExecLine
	crees, echecs := 0, 0
	var handout []map[string]any

	for _, row := range plan.Rows {
		if row.Error != "" {
			resultLines = append(resultLines, MigrationExecLine{
				Identifiant: row.SAMAccountName,
				NomComplet:  row.DisplayName,
				OUSource:    row.SourceOU,
				OUCible:     row.TargetOU,
				Statut:      "echec",
				Detail:      row.Error,
			})
			echecs++
		} else if row.SourceOU == row.TargetOU {
			resultLines = append(resultLines, MigrationExecLine{
				Identifiant: row.SAMAccountName,
				NomComplet:  row.DisplayName,
				OUSource:    row.SourceOU,
				OUCible:     row.TargetOU,
				Statut:      "skip",
				Detail:      "Already in the target OU",
			})
		} else {
			// Log
			if s.journal != nil {
				entree := nouvelleEntree("migration", row.SAMAccountName, "succes",
					fmt.Sprintf("Moved from %s to %s", row.SourceOU, row.TargetOU))
				entree.Utilisateur = sess.Utilisateur
				entree.Domaine = sess.Domaine
				_ = s.journal.Record(entree)
			}
			resultLines = append(resultLines, MigrationExecLine{
				Identifiant: row.SAMAccountName,
				NomComplet:  row.DisplayName,
				OUSource:    row.SourceOU,
				OUCible:     row.TargetOU,
				Statut:      "succes",
				Detail:      "Moved successfully",
			})
			handout = append(handout, handoutRow("CN="+row.SAMAccountName+","+row.TargetOU, row.SAMAccountName, row.DisplayName, ""))
			crees++
		}
	}

	s.setHandout(sid, handoutMigration, handout)

	// Clean up the plan
	s.mu.Lock()
	if sessionData, ok := s.sessions[sid]; ok {
		sessionData.DernierPlanMigration = nil
		sessionData.PlanMigrationSimule = nil
		s.sessions[sid] = sessionData
	}
	s.mu.Unlock()

	d := s.donnees(r, Tr(s.langue(r), "migration.execute_titre"))
	d.MigrationExecute = &MigrationExecResult{
		Crees:  crees,
		Echecs: echecs,
		Lignes: resultLines,
	}
	d.LDAPFallback = sess.LDAPFallback

	s.rendre(w, http.StatusOK, "migration_execute.html", d)
}

// ─── Departures page ───────────────────────────────────────────────────

func (s *Server) pageDeparts(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	d := s.donnees(r, Tr(s.langue(r), "departs.titre"))
	d.Connecte = true
	d.Utilisateur = sess.Utilisateur
	d.Domaine = sess.Domaine
	d.Controleur = sess.Controleur
	cfg, err := config.Load(s.opts.ConfigPath)
	if err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.config")+": "+err.Error())
		return
	}
	d.Config = cfg
	if d.Deletions, err = s.plannedDeletions(cfg); err != nil {
		s.erreur(w, err.Error())
		return
	}
	s.rendre(w, http.StatusOK, "departs.html", d)
}

func (s *Server) departsSimulate(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}

	langue := s.langue(r)
	params, err := s.departParams(r)
	if err != nil {
		s.erreur(w, err.Error())
		return
	}

	result, err := pool.DepartSimulate(r.Context(), params)
	if err != nil {
		s.erreur(w, Tr(langue, "erreur.connexion_ad")+": "+err.Error())
		return
	}

	s.rendreDepartResultat(w, langue, result)
}

func (s *Server) departsExecute(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}

	langue := s.langue(r)
	params, err := s.departParams(r)
	if err != nil {
		s.erreur(w, err.Error())
		return
	}

	result, err := pool.DepartExecute(r.Context(), params)
	if err != nil {
		s.erreur(w, Tr(langue, "erreur.connexion_ad")+": "+err.Error())
		return
	}

	// Log the departure
	if s.journal != nil {
		entree := nouvelleEntree("depart", result.SAMAccountName, result.Statut,
			fmt.Sprintf("Mode: %s, delay: %d days, reason: %s. %s. Groups removed: %s",
				params.Mode, result.DelaiJours, params.Motif, result.Detail, strings.Join(result.Groups, " | ")))
		entree.Utilisateur = sess.Utilisateur
		entree.Domaine = sess.Domaine
		_ = s.journal.Record(entree)
	}

	s.updatePlannedDeletions(s.getSessionID(r), sess, params, result)
	w.Header().Set("HX-Trigger", "planned-deletions-changed")

	s.rendreDepartResultat(w, langue, result)
}

// rendreDepartResultat displays the result of a departure (simulation or execution).
func (s *Server) rendreDepartResultat(w http.ResponseWriter, langue string, result *ad.DepartResult) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var b strings.Builder
	b.WriteString(`<div class="rounded-xl border border-slate-200 bg-white p-6 shadow-sm dark:border-slate-800 dark:bg-slate-900">`)
	line := func(class, key, value string) {
		fmt.Fprintf(&b, `<p class="text-sm%s"><strong>%s</strong> %s</p>`, class, html.EscapeString(Tr(langue, key)), html.EscapeString(value))
	}
	fmt.Fprintf(&b, `<h2 class="text-lg font-semibold">%s</h2>`, html.EscapeString(Tr(langue, "departs.resultat")))
	b.WriteString(`<div class="mt-2 space-y-2">`)
	line("", "departs.resultat_identifiant", result.SAMAccountName)
	line("", "departs.resultat_nom", result.DisplayName)
	line("", "departs.resultat_mode", Tr(langue, "departs.mode_"+string(result.Mode)))
	if result.DelaiJours > 0 {
		line("", "departs.resultat_delai", strconv.Itoa(result.DelaiJours))
	}
	line(" font-medium", "departs.resultat_statut", Tr(langue, "statut."+result.Statut))
	line(" text-slate-500", "departs.resultat_detail", result.Detail)
	b.WriteString(`</div></div>`)
	w.Write([]byte(b.String()))
}

// ─── Global settings page ──────────────────────────────────────────────

func (s *Server) pageParametres(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	// The form must show the saved values: it posts every field of a tab,
	// so anything else displayed would overwrite the configuration.
	cfg, err := config.Load(s.opts.ConfigPath)
	if err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.config")+": "+err.Error())
		return
	}
	d := s.donnees(r, Tr(s.langue(r), "parametres.titre"))
	d.Connecte = true
	d.Utilisateur = sess.Utilisateur
	d.Domaine = sess.Domaine
	d.Controleur = sess.Controleur

	// The cookies win over the configuration: show the choice in effect.
	cfg.Theme, cfg.Langue = s.themeCourant(r), s.langue(r)
	d.Config = cfg

	s.rendre(w, http.StatusOK, "parametres.html", d)
}

// parametresComptes saves the Accounts tab (identifier generation,
// duplicates, class groups, OUs).
func (s *Server) parametresComptes(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}

	// An empty identifier format or duplicate rule would break every account
	// generation: refuse the form instead of saving it (a stale page or a
	// script posting nothing used to wipe these settings).
	for _, champ := range []string{"format_eleve", "format_personnel", "regle_doublons"} {
		if strings.TrimSpace(r.FormValue(champ)) == "" {
			s.erreur(w, Tr(s.langue(r), "parametres.champ_requis")+": "+champ)
			return
		}
	}

	maj := func(cfg *config.AppConfig) {
		cfg.IdentifiantFormatEleve = strings.TrimSpace(r.FormValue("format_eleve"))
		cfg.IdentifiantFormatPersonnel = strings.TrimSpace(r.FormValue("format_personnel"))
		cfg.RegleDoublons = models.DoublonRule(strings.TrimSpace(r.FormValue("regle_doublons")))
		cfg.ReglePrenomCompose = models.PrenomComposeRule(strings.TrimSpace(r.FormValue("regle_prenom")))
		cfg.GroupesClasseAuto = r.FormValue("groupes_auto") == "1"
		cfg.OUParenteClasses = strings.TrimSpace(r.FormValue("ou_parente"))
		cfg.OUArchive = strings.TrimSpace(r.FormValue("ou_archive"))
		if v := r.FormValue("delai_suppression"); v != "" {
			fmt.Sscanf(v, "%d", &cfg.DelaiSuppressionJours)
		}
		cfg.DomaineMail = strings.TrimSpace(r.FormValue("domaine_mail"))
		cfg.FormatMail = strings.TrimSpace(r.FormValue("format_mail"))
	}
	if err := s.majConfig(maj); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.config")+": "+err.Error())
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusNoContent)
}

// parametresMotsDePasse saves the Passwords tab (policies).
func (s *Server) parametresMotsDePasse(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}

	maj := func(cfg *config.AppConfig) {
		// Student policy
		if v := r.FormValue("pwd_eleve_longueur"); v != "" {
			fmt.Sscanf(v, "%d", &cfg.PolitiqueMDPEleve.Longueur)
		}
		cfg.PolitiqueMDPEleve.Majuscules = r.FormValue("pwd_eleve_majuscules") == "1"
		cfg.PolitiqueMDPEleve.Chiffres = r.FormValue("pwd_eleve_chiffres") == "1"
		cfg.PolitiqueMDPEleve.CaracteresSpeciaux = r.FormValue("pwd_eleve_speciaux") == "1"
		cfg.PolitiqueMDPEleve.MotDePasseIdentique = r.FormValue("pwd_eleve_interdit_info") == "1"

		// Staff policy
		if v := r.FormValue("pwd_personnel_longueur"); v != "" {
			fmt.Sscanf(v, "%d", &cfg.PolitiqueMDPPersonnel.Longueur)
		}
		cfg.PolitiqueMDPPersonnel.Majuscules = r.FormValue("pwd_personnel_majuscules") == "1"
		cfg.PolitiqueMDPPersonnel.Chiffres = r.FormValue("pwd_personnel_chiffres") == "1"
		cfg.PolitiqueMDPPersonnel.CaracteresSpeciaux = r.FormValue("pwd_personnel_speciaux") == "1"
		cfg.PolitiqueMDPPersonnel.MotDePasseIdentique = r.FormValue("pwd_personnel_interdit_info") == "1"
	}
	if err := s.majConfig(maj); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.config")+": "+err.Error())
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusNoContent)
}

// parametresApparence saves the Appearance tab (theme, language).
func (s *Server) parametresApparence(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}

	maj := func(cfg *config.AppConfig) {
		theme := strings.TrimSpace(r.FormValue("theme"))
		if theme == "clair" || theme == "sombre" {
			cfg.Theme = theme
		}
		langue := strings.TrimSpace(r.FormValue("langue"))
		if langue == "fr" || langue == "en" {
			cfg.Langue = langue
		}
	}
	if err := s.majConfig(maj); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.config")+": "+err.Error())
		return
	}

	// The cookies take precedence over the configuration: align them, then
	// reload the page to apply the choice.
	if v := r.FormValue("theme"); v == "clair" || v == "sombre" {
		http.SetCookie(w, &http.Cookie{Name: cookieTheme, Value: v, Path: "/", MaxAge: 31536000})
	}
	if v := r.FormValue("langue"); v == "fr" || v == "en" {
		http.SetCookie(w, &http.Cookie{Name: cookieLangue, Value: v, Path: "/", MaxAge: 31536000})
	}
	w.Header().Set("HX-Refresh", "true")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusNoContent)
}

// actionLabel returns the action label for a migration row
func (s *Server) actionLabel(row ad.MigrationRow, langue string) string {
	if row.Error != "" {
		return Tr(langue, "migration.action.erreur")
	}
	if row.SourceOU == row.TargetOU {
		return Tr(langue, "migration.action.skip")
	}
	return Tr(langue, "migration.action.move")
}

// ─── Explorer page ─────────────────────────────────────────────────────

func (s *Server) pageExplorer(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	d := s.donnees(r, Tr(s.langue(r), "explorer.titre"))
	d.Connecte = true
	d.Utilisateur = sess.Utilisateur
	d.Domaine = sess.Domaine
	d.Controleur = sess.Controleur

	// Tree rendered on the server side (immediate display, usable without JS);
	// on failure, the client retries an empty load.
	tree, err := pool.BuildTree(r.Context(), pool.BaseDN(), 3, true)
	if err != nil {
		d.Erreurs = append(d.Erreurs, Tr(s.langue(r), "erreur.connexion_ad")+": "+err.Error())
	} else {
		d.ExplorerTree = tree
	}
	s.rendre(w, http.StatusOK, "explorer.html", d)
}

// maxSearchResults bounds one search: beyond it, the page asks to refine.
const maxSearchResults = 500

func (s *Server) explorerSearch(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	// The page sends a FormData (multipart), which ParseForm ignores.
	if err := r.ParseMultipartForm(1 << 20); err != nil && !errors.Is(err, http.ErrNotMultipart) {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}

	langue := s.langue(r)

	filter := ad.SearchFilter{
		Query:           strings.TrimSpace(r.PostFormValue("q")),
		ObjectTypes:     r.Form["object_types"],
		BaseDN:          r.FormValue("base_dn"),
		PageSize:        maxSearchResults,
		IncludeDisabled: r.FormValue("include_disabled") == "1",
		DirectChildren:  r.FormValue("direct") == "1",
	}

	result, err := pool.Search(r.Context(), filter)
	if err != nil {
		s.erreur(w, Tr(langue, "erreur.connexion_ad")+": "+err.Error())
		return
	}

	d := s.donnees(r, Tr(langue, "explorer.results_title"))
	d.SearchResult = result
	if filter.DirectChildren {
		d.ListedOU = config.DNName(filter.BaseDN)
	}
	d.LDAPFallback = sess.LDAPFallback
	s.rendreFragment(w, http.StatusOK, "explorer_results.html", d)
}

func (s *Server) explorerTree(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	langue := s.langue(r)
	parentDN := r.FormValue("parent_dn")
	includeGroups := r.FormValue("include_groups") == "1"

	if r.FormValue("refresh") == "1" {
		pool.InvalidateCache()
	}

	if parentDN == "" {
		tree, err := pool.BuildTree(r.Context(), pool.BaseDN(), 3, includeGroups)
		if err != nil {
			s.erreur(w, Tr(langue, "erreur.connexion_ad")+": "+err.Error())
			return
		}
		d := s.donnees(r, Tr(langue, "explorer.tree_title"))
		d.ExplorerTree = tree
		d.LDAPFallback = sess.LDAPFallback
		s.rendreFragment(w, http.StatusOK, "explorer_tree.html", d)
		return
	}

	nodes, err := pool.GetSubTree(r.Context(), parentDN, true)
	if err != nil {
		s.erreur(w, Tr(langue, "erreur.connexion_ad")+": "+err.Error())
		return
	}

	d := s.donnees(r, "")
	d.ExplorerNodes = nodes
	d.LDAPFallback = sess.LDAPFallback
	s.rendreFragment(w, http.StatusOK, "explorer_tree.html", d)
}

func (s *Server) explorerDetails(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	dn := r.FormValue("dn")
	if dn == "" {
		s.erreur(w, Tr(s.langue(r), "explorer.erreur_dn_manquant"))
		return
	}

	langue := s.langue(r)
	user, err := pool.UserGet(r.Context(), dn)
	if err == nil {
		d := s.donnees(r, Tr(langue, "explorer.details_title"))
		d.ExplorerUser = user
		d.ExplorerActions = s.explorerActionsFor(sess, user)
		d.LDAPFallback = sess.LDAPFallback
		s.rendreFragment(w, http.StatusOK, "explorer_details.html", d)
		return
	}

	group, err := pool.GroupGet(r.Context(), dn)
	if err == nil {
		d := s.donnees(r, Tr(langue, "explorer.details_title"))
		d.ExplorerGroup = group
		d.LDAPFallback = sess.LDAPFallback
		s.rendreFragment(w, http.StatusOK, "explorer_details.html", d)
		return
	}

	// Neither a user nor a group: maybe an OU (case of the search
	// results that include the OUs).
	ou, err := pool.OUGet(r.Context(), dn)
	if err == nil {
		d := s.donnees(r, Tr(langue, "explorer.details_title"))
		d.ExplorerOU = ou
		d.LDAPFallback = sess.LDAPFallback
		s.rendreFragment(w, http.StatusOK, "explorer_details.html", d)
		return
	}

	s.erreur(w, Tr(langue, "explorer.erreur_dn_manquant")+": "+dn)
}

// ─── Export page ───────────────────────────────────────────────────────

func (s *Server) pageExport(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	d := s.donnees(r, Tr(s.langue(r), "export.titre"))
	d.Connecte = true
	d.Utilisateur = sess.Utilisateur
	d.Domaine = sess.Domaine
	d.Controleur = sess.Controleur

	// Pre-filled OU + first-level list for the datalist
	// (better odds than free typing, without depending on a complete tree).
	d.ExportOU = "OU=Eleves," + pool.BaseDN()
	if ous, err := pool.OUSearch(r.Context(), pool.BaseDN(), ""); err == nil {
		d.ExportOUs = ous
	}
	s.rendre(w, http.StatusOK, "export.html", d)
}

// champsExport converts the form values to valid export fields.
// The password and the QR code are left out here: the first can never be
// read from the AD (write-only attribute), the second only makes sense
// in a PDF (exportPDF adds it explicitly).
func champsExport(valeurs, defauts []string) []ad.ExportField {
	permis := map[ad.ExportField]bool{}
	for _, f := range ad.AllExportFields {
		permis[f] = true
	}
	var out []ad.ExportField
	for _, v := range valeurs {
		f := ad.ExportField(v)
		if permis[f] && f != ad.FieldPassword {
			out = append(out, f)
		}
	}
	if len(out) == 0 {
		for _, d := range defauts {
			out = append(out, ad.ExportField(d))
		}
	}
	return out
}

// chercheUsersExport loads the users of an OU (sub-OUs included).
func chercheUsersExport(r *http.Request, pool *ad.Pool, ou string) ([]*ad.User, error) {
	return pool.UserSearch(r.Context(), ou,
		"(&(objectClass=user)(objectCategory=person))",
		[]string{"dn", "sAMAccountName", "displayName", "givenName", "sn", "mail",
			"ou", "userPrincipalName", "description", "title", "department",
			"employeeID", "telephoneNumber", "mobile"},
		0)
}

// journaliseExport writes a traceability entry for a generated export.
func (s *Server) journaliseExport(sess *session, action, ou string, nb, nbChamps int) {
	if s.journal == nil {
		return
	}
	entree := nouvelleEntree(action, sess.Utilisateur, "succes",
		fmt.Sprintf("OU: %s, %d users, %d fields", ou, nb, nbChamps))
	entree.Utilisateur = sess.Utilisateur
	entree.Domaine = sess.Domaine
	_ = s.journal.Record(entree)
}

func (s *Server) exportCSV(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)

	ou := strings.TrimSpace(r.FormValue("ou"))
	if ou == "" {
		s.erreur(w, Tr(langue, "export.ou_requise"))
		return
	}
	fields := champsExport(r.Form["champs"], []string{"sAMAccountName", "displayName", "mail"})

	sep := ';'
	switch r.FormValue("separateur") {
	case ",":
		sep = ','
	case "tab":
		sep = '\t'
	}

	users, err := chercheUsersExport(r, pool, ou)
	if err != nil {
		s.erreur(w, Tr(langue, "erreur.connexion_ad")+": "+err.Error())
		return
	}

	params := ad.ExportParams{
		Fields:        fields,
		IncludeHeader: r.FormValue("en_tete") != "",
		Separator:     sep,
		Users:         users,
	}

	data, err := pool.ExportCSV(r.Context(), params)
	if err != nil {
		s.erreur(w, Tr(langue, "erreur.export")+": "+err.Error())
		return
	}
	s.journaliseExport(sess, "export_csv", ou, len(users), len(fields))

	nom := "export_" + time.Now().Format("20060102-1504") + ".csv"
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+nom+`"`)
	// UTF-8 BOM: Excel (Windows) then opens the accents correctly.
	_, _ = w.Write([]byte("\xEF\xBB\xBF"))
	_, _ = w.Write(data)
}

func (s *Server) exportPDF(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)

	ou := strings.TrimSpace(r.FormValue("ou"))
	if ou == "" {
		s.erreur(w, Tr(langue, "export.ou_requise"))
		return
	}
	fields := champsExport(r.Form["champs"], []string{"displayName", "sAMAccountName", "mail", "ou"})
	modele := label.ModelePourChamps(r.FormValue("template") == "L7163", champsEtiquette(fields), r.FormValue("qrcode") != "")

	users, err := chercheUsersExport(r, pool, ou)
	if err != nil {
		s.erreur(w, Tr(langue, "erreur.connexion_ad")+": "+err.Error())
		return
	}

	if len(users) == 0 {
		s.erreur(w, Tr(langue, "export.aucun_compte"))
		return
	}

	data, _, err := label.RendreEtiquettesPDF(lignesExport(users), modele, nil)
	if err != nil {
		s.erreur(w, Tr(langue, "erreur.export")+": "+err.Error())
		return
	}
	s.journaliseExport(sess, "export_etiquettes", ou, len(users), len(fields))

	nom := "etiquettes_" + time.Now().Format("20060102-1504") + ".pdf"
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="`+nom+`"`)
	_, _ = w.Write(data)
}

// exportTrombinoscope generates a photo directory PDF (grid of photos + names).
func (s *Server) exportTrombinoscope(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)

	ou := strings.TrimSpace(r.FormValue("ou"))
	if ou == "" {
		s.erreur(w, Tr(langue, "export.ou_requise"))
		return
	}
	titre := strings.TrimSpace(r.FormValue("titre"))
	if titre == "" {
		titre = "Trombinoscope"
	}

	users, err := chercheUsersExport(r, pool, ou)
	if err != nil {
		s.erreur(w, Tr(langue, "erreur.connexion_ad")+": "+err.Error())
		return
	}

	if len(users) == 0 {
		s.erreur(w, Tr(langue, "export.aucun_compte"))
		return
	}
	photos, err := pool.UserPhotos(r.Context(), ou)
	if err != nil {
		s.erreur(w, Tr(langue, "erreur.connexion_ad")+": "+err.Error())
		return
	}

	data, _, err := label.GenererTrombinoscopePDF(lignesExport(users), label.OptionsTrombinoscope{Titre: titre, Photos: photos})
	if err != nil {
		s.erreur(w, Tr(langue, "erreur.export")+": "+err.Error())
		return
	}
	s.journaliseExport(sess, "export_trombinoscope", ou, len(users), 2)

	nom := "trombinoscope_" + time.Now().Format("20060102-1504") + ".pdf"
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="`+nom+`"`)
	_, _ = w.Write(data)
}

// ─── Audit page ────────────────────────────────────────────────────────

func (s *Server) pageAudit(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	d := s.donnees(r, Tr(s.langue(r), "audit.titre"))
	d.Connecte = true
	d.Utilisateur = sess.Utilisateur
	d.Domaine = sess.Domaine
	d.Controleur = sess.Controleur

	if s.journal != nil {
		entries, _ := s.journal.List(audit.Filter{Limit: 50})
		d.Actions = entries
	}
	s.rendre(w, http.StatusOK, "audit.html", d)
}

func (s *Server) auditFilter(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}

	f := audit.Filter{
		From:       strings.TrimSpace(r.FormValue("date_debut")),
		To:         strings.TrimSpace(r.FormValue("date_fin")),
		ActionType: strings.TrimSpace(r.FormValue("type_action")),
		Resultat:   strings.TrimSpace(r.FormValue("resultat")),
		Operateur:  strings.TrimSpace(r.FormValue("operateur")),
		Recherche:  strings.TrimSpace(r.FormValue("recherche")),
		Limit:      200,
	}

	entries, err := s.journal.List(f)
	if err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.journal")+": "+err.Error())
		return
	}

	d := s.donnees(r, Tr(s.langue(r), "audit.titre"))
	d.Actions = entries
	d.LDAPFallback = sess.LDAPFallback
	s.rendreFragment(w, http.StatusOK, "audit_results.html", d)
}

// updaterAPIURLDefault is the default URL of the GitHub releases API. The list
// is needed: releases/latest skips prereleases and returns the last Python one.
const updaterAPIURLDefault = "https://api.github.com/repos/estemobs/EduSync-AD/releases?per_page=100"

// checkForUpdate asks GitHub for a newer version of the application.
func (s *Server) checkForUpdate(ctx context.Context) (*updater.UpdateInfo, error) {
	apiURL := s.opts.UpdaterAPIURL
	if apiURL == "" {
		apiURL = updaterAPIURLDefault
	}
	return updater.CheckForUpdate(ctx, apiURL, s.opts.Version)
}

// pageUpdaterCheck shows whether a newer version exists.
func (s *Server) pageUpdaterCheck(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	d := s.donnees(r, Tr(s.langue(r), "updater.titre"))
	d.Connecte = true
	d.Utilisateur = sess.Utilisateur
	d.Domaine = sess.Domaine
	d.Controleur = sess.Controleur
	d.LDAPFallback = sess.LDAPFallback

	info, err := s.checkForUpdate(r.Context())
	d.Update = info
	d.UpdateFailed = err != nil
	s.rendre(w, http.StatusOK, "updater.html", d)
}

// pageUpdaterInstall downloads, verifies and installs the newest version. The
// server looks the release up again: it never takes a URL from the request.
func (s *Server) pageUpdaterInstall(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	langue := s.langue(r)
	info, err := s.checkForUpdate(r.Context())
	if err != nil {
		s.erreur(w, Tr(langue, "updater.verification_impossible"))
		return
	}
	if info == nil {
		s.erreur(w, Tr(langue, "updater.a_jour"))
		return
	}

	finalize, err := updater.Download(r.Context(), info.DownloadURL, info.ChecksumURL)
	if err == nil {
		// The click on "Install" is the user's confirmation.
		err = finalize()
	}
	if err != nil {
		s.erreur(w, Tr(langue, "updater.echec_preparation")+": "+err.Error())
		return
	}

	// Windows closes and restarts the application by itself, Linux does not.
	message := "updater.installation_lancee"
	if runtime.GOOS == "linux" {
		message = "updater.installee_relancer"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, `<p class="text-sm font-medium">%s</p>`, Tr(langue, message))
}

// ─── Progress / cancellation (A12) ────────────────────────────────────

func (s *Server) pageProgress(w http.ResponseWriter, r *http.Request, sess *session) {
	d := s.donnees(r, Tr(s.langue(r), "progress.titre"))
	d.Connecte = true
	d.Utilisateur = sess.Utilisateur
	d.Domaine = sess.Domaine
	d.Controleur = sess.Controleur
	s.rendre(w, http.StatusOK, "progress.html", d)
}

func (s *Server) progressList(w http.ResponseWriter, r *http.Request, sess *session) {
	liste := s.progress.Liste()
	if liste == nil {
		liste = []*progress.Operation{}
	}
	d := s.donnees(r, "")
	d.Operations = liste
	s.rendreFragment(w, http.StatusOK, "progress_list.html", d)
}

func (s *Server) progressCancel(w http.ResponseWriter, r *http.Request, sess *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}

	id := strings.TrimSpace(r.FormValue("id"))
	if id == "" {
		s.erreur(w, Tr(s.langue(r), "erreur.id_manquant"))
		return
	}

	if s.progress.Annuler(id) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]string{"ok": "annule"})
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	_ = json.NewEncoder(w).Encode(map[string]string{"erreur": Tr(s.langue(r), "progress.introuvable")})
}

// ─── User profiles (M13) ─────────────────────────────────────────────

func (s *Server) pageProfils(w http.ResponseWriter, r *http.Request, sess *session) {
	d := s.donnees(r, Tr(s.langue(r), "profils.titre"))
	d.Connecte = true
	d.Utilisateur = sess.Utilisateur
	d.Domaine = sess.Domaine
	d.Controleur = sess.Controleur
	s.rendre(w, http.StatusOK, "profils.html", d)
}

func (s *Server) profilsSimulate(w http.ResponseWriter, r *http.Request, sess *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}

	langue := s.langue(r)
	userDN := strings.TrimSpace(r.FormValue("user_dn"))
	typ := ad.ProfileType(strings.TrimSpace(r.FormValue("type")))
	chemin := strings.TrimSpace(r.FormValue("chemin"))

	params := ad.ProfileParams{
		UserDN: userDN,
		Type:   typ,
		Chemin: chemin,
	}

	// Get the AD pool (may be nil outside a valid AD session).
	pool, err := s.getPool(sess)
	if err != nil {
		// No AD connection: return a pending result.
		s.profilsResultatFragment(w, langue, &ad.ProfileResult{
			UserDN:        params.UserDN,
			Type:          params.Type,
			CheminResolve: params.Chemin,
			Statut:        "attente_ad",
			Detaille:      "AD connection required to check that the account exists",
		})
		return
	}

	result, err := pool.ProfileSimulate(r.Context(), params)
	if err != nil {
		s.erreur(w, Tr(langue, "erreur.connexion_ad")+": "+err.Error())
		return
	}

	s.profilsResultatFragment(w, langue, result)
}

func (s *Server) profilsExecute(w http.ResponseWriter, r *http.Request, sess *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}

	langue := s.langue(r)
	userDN := strings.TrimSpace(r.FormValue("user_dn"))
	typ := ad.ProfileType(strings.TrimSpace(r.FormValue("type")))
	chemin := strings.TrimSpace(r.FormValue("chemin"))

	params := ad.ProfileParams{
		UserDN: userDN,
		Type:   typ,
		Chemin: chemin,
	}

	// Get the AD pool (may be nil outside a valid AD session).
	pool, err := s.getPool(sess)
	if err != nil {
		s.profilsResultatFragment(w, langue, &ad.ProfileResult{
			UserDN:        params.UserDN,
			Type:          params.Type,
			CheminResolve: params.Chemin,
			Statut:        "attente_ad",
			Detaille:      "AD connection required to apply the profile",
		})
		return
	}

	result, err := pool.ProfileExecute(r.Context(), params)
	if err != nil {
		s.erreur(w, Tr(langue, "erreur.connexion_ad")+": "+err.Error())
		return
	}

	// Log the application of the profile
	if s.journal != nil {
		entree := nouvelleEntree("profil_utilisateur", result.SAMAccountName, result.Statut,
			fmt.Sprintf("Type: %s, path: %s", params.Type, result.CheminResolve))
		entree.Utilisateur = sess.Utilisateur
		entree.Domaine = sess.Domaine
		_ = s.journal.Record(entree)
	}

	s.profilsResultatFragment(w, langue, result)
}

// profilsResultatFragment renders the HTML fragment of a profile result.
func (s *Server) profilsResultatFragment(w http.ResponseWriter, langue string, result *ad.ProfileResult) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var b strings.Builder
	b.WriteString(`<div class="rounded-xl border border-slate-200 bg-white p-6 shadow-sm dark:border-slate-800 dark:bg-slate-900">`)
	b.WriteString(`<h2 class="text-lg font-semibold">` + Tr(langue, "profils.resultat") + `</h2>`)
	b.WriteString(fmt.Sprintf(`<p class="text-sm"><strong>%s:</strong> %s</p>`, Tr(langue, "profils.utilisateur"), html.EscapeString(result.SAMAccountName)))
	b.WriteString(fmt.Sprintf(`<p class="text-sm"><strong>%s:</strong> %s</p>`, Tr(langue, "profils.type"), html.EscapeString(string(result.Type))))
	if result.CheminResolve != "" {
		b.WriteString(fmt.Sprintf(`<p class="text-sm"><strong>%s:</strong> %s</p>`, Tr(langue, "profils.chemin"), html.EscapeString(result.CheminResolve)))
	}
	b.WriteString(fmt.Sprintf(`<p class="text-sm font-medium"><strong>%s:</strong> %s</p>`, Tr(langue, "profils.statut"), html.EscapeString(result.Statut)))
	b.WriteString(fmt.Sprintf(`<p class="text-sm text-slate-500"><strong>%s:</strong> %s</p>`, Tr(langue, "profils.detail"), html.EscapeString(result.Detaille)))
	b.WriteString(`</div>`)
	w.Write([]byte(b.String()))
}

// ─── Logon hours (M16) ──────────────────────────────────────────────

func (s *Server) pageLogonHours(w http.ResponseWriter, r *http.Request, sess *session) {
	d := s.donnees(r, Tr(s.langue(r), "logonhours.titre"))
	d.Connecte = true
	d.Utilisateur = sess.Utilisateur
	d.Domaine = sess.Domaine
	d.Controleur = sess.Controleur
	s.rendre(w, http.StatusOK, "logon_hours.html", d)
}

func (s *Server) logonHoursSimulate(w http.ResponseWriter, r *http.Request, sess *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}

	langue := s.langue(r)
	userDN := strings.TrimSpace(r.FormValue("user_dn"))
	preset := strings.TrimSpace(r.FormValue("preset"))

	var heures *ad.LogonHours
	switch preset {
	case "cours":
		h := ad.HeuresCours()
		heures = &h
	case "admin":
		h := ad.HeuresAdmin()
		heures = &h
	case "personnalise":
		// Build the grid from the form
		h := ad.LogonHours{}
		for jour := 0; jour < 7; jour++ {
			for heure := 0; heure < 24; heure++ {
				cle := fmt.Sprintf("h_%d_%d", jour, heure)
				h.Jours[jour][heure] = r.FormValue(cle) == "1"
			}
		}
		heures = &h
	case "":
		// No preset: nothing to apply
	default:
		s.erreur(w, Tr(langue, "logonhours.preset_invalide"))
		return
	}

	params := ad.LogonHoursParams{
		UserDN: userDN,
		Heures: heures,
	}

	pool, err := s.getPool(sess)
	if err != nil {
		s.logonHoursResultatFragment(w, langue, &ad.LogonHoursResult{
			UserDN:   params.UserDN,
			Statut:   "attente_ad",
			Detaille: "AD connection required to check that the account exists",
		})
		return
	}

	result, err := pool.LogonHoursSimulate(r.Context(), params)
	if err != nil {
		s.erreur(w, Tr(langue, "erreur.connexion_ad")+": "+err.Error())
		return
	}

	s.logonHoursResultatFragment(w, langue, result)
}

func (s *Server) logonHoursExecute(w http.ResponseWriter, r *http.Request, sess *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}

	langue := s.langue(r)
	userDN := strings.TrimSpace(r.FormValue("user_dn"))
	preset := strings.TrimSpace(r.FormValue("preset"))

	var heures *ad.LogonHours
	switch preset {
	case "cours":
		h := ad.HeuresCours()
		heures = &h
	case "admin":
		h := ad.HeuresAdmin()
		heures = &h
	case "personnalise":
		h := ad.LogonHours{}
		for jour := 0; jour < 7; jour++ {
			for heure := 0; heure < 24; heure++ {
				cle := fmt.Sprintf("h_%d_%d", jour, heure)
				h.Jours[jour][heure] = r.FormValue(cle) == "1"
			}
		}
		heures = &h
	case "":
	default:
		s.erreur(w, Tr(langue, "logonhours.preset_invalide"))
		return
	}

	params := ad.LogonHoursParams{
		UserDN: userDN,
		Heures: heures,
	}

	pool, err := s.getPool(sess)
	if err != nil {
		s.logonHoursResultatFragment(w, langue, &ad.LogonHoursResult{
			UserDN:   params.UserDN,
			Statut:   "attente_ad",
			Detaille: "AD connection required to apply the hours",
		})
		return
	}

	result, err := pool.LogonHoursExecute(r.Context(), params)
	if err != nil {
		s.erreur(w, Tr(langue, "erreur.connexion_ad")+": "+err.Error())
		return
	}

	// Log
	if s.journal != nil {
		entree := nouvelleEntree("logon_hours", result.UserDN, result.Statut,
			fmt.Sprintf("logon hours applied"))
		entree.Utilisateur = sess.Utilisateur
		entree.Domaine = sess.Domaine
		_ = s.journal.Record(entree)
	}

	s.logonHoursResultatFragment(w, langue, result)
}

// logonHoursResultatFragment renders the HTML fragment of the result.
func (s *Server) logonHoursResultatFragment(w http.ResponseWriter, langue string, result *ad.LogonHoursResult) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var b strings.Builder
	b.WriteString(`<div class="rounded-xl border border-slate-200 bg-white p-6 shadow-sm dark:border-slate-800 dark:bg-slate-900">`)
	b.WriteString(`<h2 class="text-lg font-semibold">` + Tr(langue, "logonhours.resultat") + `</h2>`)
	b.WriteString(fmt.Sprintf(`<p class="text-sm"><strong>%s:</strong> %s</p>`, Tr(langue, "logonhours.utilisateur"), html.EscapeString(result.UserDN)))
	if result.Heures != nil {
		nbAutorises := 0
		for j := 0; j < 7; j++ {
			for hh := 0; hh < 24; hh++ {
				if result.Heures.EstAutorise(j, hh) {
					nbAutorises++
				}
			}
		}
		b.WriteString(fmt.Sprintf(`<p class="text-sm"><strong>%s:</strong> %d hours allowed</p>`, Tr(langue, "logonhours.heures_autorisees"), nbAutorises))
	}
	b.WriteString(fmt.Sprintf(`<p class="text-sm font-medium"><strong>%s:</strong> %s</p>`, Tr(langue, "logonhours.statut"), html.EscapeString(result.Statut)))
	b.WriteString(fmt.Sprintf(`<p class="text-sm text-slate-500"><strong>%s:</strong> %s</p>`, Tr(langue, "logonhours.detail"), html.EscapeString(result.Detaille)))
	b.WriteString(`</div>`)
	w.Write([]byte(b.String()))
}

// ─── Logon scripts (M15) ─────────────────────────────────────────────

func (s *Server) pageLogonScripts(w http.ResponseWriter, r *http.Request, sess *session) {
	d := s.donnees(r, Tr(s.langue(r), "logonscripts.titre"))
	d.Connecte = true
	d.Utilisateur = sess.Utilisateur
	d.Domaine = sess.Domaine
	d.Controleur = sess.Controleur
	s.rendre(w, http.StatusOK, "logon_scripts.html", d)
}

func (s *Server) logonScriptsSimulate(w http.ResponseWriter, r *http.Request, sess *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}

	langue := s.langue(r)
	userDN := strings.TrimSpace(r.FormValue("user_dn"))

	params := ad.ScriptParams{
		UserDN: userDN,
		Script: strings.TrimSpace(r.FormValue("script")),
	}
	if err := params.Validate(); err != nil {
		s.erreur(w, err.Error())
		return
	}

	pool, err := s.getPool(sess)
	if err != nil {
		s.logonScriptsResultatFragment(w, langue, &ad.ScriptResult{
			UserDN:   params.UserDN,
			Script:   params.Script,
			Statut:   "attente_ad",
			Detaille: "AD connection required to check that the account exists",
		})
		return
	}

	result, err := pool.ScriptSimulate(r.Context(), params)
	if err != nil {
		s.erreur(w, Tr(langue, "erreur.connexion_ad")+": "+err.Error())
		return
	}

	s.logonScriptsResultatFragment(w, langue, result)
}

func (s *Server) logonScriptsExecute(w http.ResponseWriter, r *http.Request, sess *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}

	langue := s.langue(r)
	userDN := strings.TrimSpace(r.FormValue("user_dn"))

	params := ad.ScriptParams{
		UserDN: userDN,
		Script: strings.TrimSpace(r.FormValue("script")),
	}
	if err := params.Validate(); err != nil {
		s.erreur(w, err.Error())
		return
	}

	pool, err := s.getPool(sess)
	if err != nil {
		s.logonScriptsResultatFragment(w, langue, &ad.ScriptResult{
			UserDN:   params.UserDN,
			Script:   params.Script,
			Statut:   "attente_ad",
			Detaille: "AD connection required to apply the script",
		})
		return
	}

	result, err := pool.ScriptExecute(r.Context(), params)
	if err != nil {
		s.erreur(w, Tr(langue, "erreur.connexion_ad")+": "+err.Error())
		return
	}

	if s.journal != nil {
		entree := nouvelleEntree("script_logon", result.UserDN, result.Statut,
			fmt.Sprintf("Script: %s", result.Script))
		entree.Utilisateur = sess.Utilisateur
		entree.Domaine = sess.Domaine
		_ = s.journal.Record(entree)
	}

	s.logonScriptsResultatFragment(w, langue, result)
}

// logonScriptsResultatFragment renders the HTML fragment of the result.
func (s *Server) logonScriptsResultatFragment(w http.ResponseWriter, langue string, result *ad.ScriptResult) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var b strings.Builder
	b.WriteString(`<div class="rounded-xl border border-slate-200 bg-white p-6 shadow-sm dark:border-slate-800 dark:bg-slate-900">`)
	b.WriteString(`<h2 class="text-lg font-semibold">` + Tr(langue, "logonscripts.resultat") + `</h2>`)
	b.WriteString(fmt.Sprintf(`<p class="text-sm"><strong>%s:</strong> %s</p>`, Tr(langue, "logonscripts.utilisateur"), html.EscapeString(result.UserDN)))
	b.WriteString(fmt.Sprintf(`<p class="text-sm"><strong>%s:</strong> %s</p>`, Tr(langue, "logonscripts.script"), html.EscapeString(result.Script)))
	b.WriteString(fmt.Sprintf(`<p class="text-sm font-medium"><strong>%s:</strong> %s</p>`, Tr(langue, "logonscripts.statut"), result.Statut))
	b.WriteString(fmt.Sprintf(`<p class="text-sm text-slate-500"><strong>%s:</strong> %s</p>`, Tr(langue, "logonscripts.detail"), html.EscapeString(result.Detaille)))
	b.WriteString(`</div>`)
	w.Write([]byte(b.String()))
}

// ─── Home folders (M17) ─────────────────────────────────────────────

func (s *Server) pageHomeDirs(w http.ResponseWriter, r *http.Request, sess *session) {
	d := s.donnees(r, Tr(s.langue(r), "homedirs.titre"))
	d.Connecte = true
	d.Utilisateur = sess.Utilisateur
	d.Domaine = sess.Domaine
	d.Controleur = sess.Controleur
	s.rendre(w, http.StatusOK, "homedirs.html", d)
}

func (s *Server) homeDirsSimulate(w http.ResponseWriter, r *http.Request, sess *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}

	langue := s.langue(r)
	userDN := strings.TrimSpace(r.FormValue("user_dn"))
	typ := ad.HomeDirType(strings.TrimSpace(r.FormValue("type")))
	chemin := strings.TrimSpace(r.FormValue("chemin"))
	LettreLecteur := strings.TrimSpace(r.FormValue("lettre_lecteur"))

	params := ad.HomeDirParams{
		UserDN:        userDN,
		Type:          typ,
		Chemin:        chemin,
		LettreLecteur: LettreLecteur,
	}

	pool, err := s.getPool(sess)
	if err != nil {
		s.homeDirsResultatFragment(w, langue, &ad.HomeDirResult{
			UserDN:        params.UserDN,
			Type:          params.Type,
			Chemin:        params.Chemin,
			LettreLecteur: params.LettreLecteur,
			Statut:        "attente_ad",
			Detaille:      "AD connection required to check that the account exists",
		})
		return
	}

	result, err := pool.HomeDirSimulate(r.Context(), params)
	if err != nil {
		s.erreur(w, Tr(langue, "erreur.connexion_ad")+": "+err.Error())
		return
	}

	s.homeDirsResultatFragment(w, langue, result)
}

func (s *Server) homeDirsExecute(w http.ResponseWriter, r *http.Request, sess *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}

	langue := s.langue(r)
	userDN := strings.TrimSpace(r.FormValue("user_dn"))
	typ := ad.HomeDirType(strings.TrimSpace(r.FormValue("type")))
	chemin := strings.TrimSpace(r.FormValue("chemin"))
	LettreLecteur := strings.TrimSpace(r.FormValue("lettre_lecteur"))

	params := ad.HomeDirParams{
		UserDN:        userDN,
		Type:          typ,
		Chemin:        chemin,
		LettreLecteur: LettreLecteur,
	}

	pool, err := s.getPool(sess)
	if err != nil {
		s.homeDirsResultatFragment(w, langue, &ad.HomeDirResult{
			UserDN:        params.UserDN,
			Type:          params.Type,
			Chemin:        params.Chemin,
			LettreLecteur: params.LettreLecteur,
			Statut:        "attente_ad",
			Detaille:      "AD connection required to apply the home folder",
		})
		return
	}

	result, err := pool.HomeDirExecute(r.Context(), params)
	if err != nil {
		s.erreur(w, Tr(langue, "erreur.connexion_ad")+": "+err.Error())
		return
	}

	if s.journal != nil {
		entree := nouvelleEntree("home_dir", result.UserDN, result.Statut,
			fmt.Sprintf("Type: %s, path: %s, drive: %s", params.Type, params.Chemin, params.LettreLecteur))
		entree.Utilisateur = sess.Utilisateur
		entree.Domaine = sess.Domaine
		_ = s.journal.Record(entree)
	}

	s.homeDirsResultatFragment(w, langue, result)
}

// homeDirsResultatFragment renders the HTML fragment of the result.
func (s *Server) homeDirsResultatFragment(w http.ResponseWriter, langue string, result *ad.HomeDirResult) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var b strings.Builder
	b.WriteString(`<div class="rounded-xl border border-slate-200 bg-white p-6 shadow-sm dark:border-slate-800 dark:bg-slate-900">`)
	b.WriteString(`<h2 class="text-lg font-semibold">` + Tr(langue, "homedirs.resultat") + `</h2>`)
	b.WriteString(fmt.Sprintf(`<p class="text-sm"><strong>%s:</strong> %s</p>`, Tr(langue, "homedirs.utilisateur"), html.EscapeString(result.UserDN)))
	if result.SAMAccountName != "" {
		b.WriteString(fmt.Sprintf(`<p class="text-sm"><strong>%s:</strong> %s</p>`, Tr(langue, "homedirs.identifiant"), html.EscapeString(result.SAMAccountName)))
	}
	b.WriteString(fmt.Sprintf(`<p class="text-sm"><strong>%s:</strong> %s</p>`, Tr(langue, "homedirs.type"), html.EscapeString(string(result.Type))))
	b.WriteString(fmt.Sprintf(`<p class="text-sm"><strong>%s:</strong> %s</p>`, Tr(langue, "homedirs.chemin"), html.EscapeString(result.Chemin)))
	if result.LettreLecteur != "" {
		b.WriteString(fmt.Sprintf(`<p class="text-sm"><strong>%s:</strong> %s</p>`, Tr(langue, "homedirs.lettre_lecteur"), html.EscapeString(result.LettreLecteur)))
	}
	b.WriteString(fmt.Sprintf(`<p class="text-sm font-medium"><strong>%s:</strong> %s</p>`, Tr(langue, "homedirs.statut"), html.EscapeString(result.Statut)))
	b.WriteString(fmt.Sprintf(`<p class="text-sm text-slate-500"><strong>%s:</strong> %s</p>`, Tr(langue, "homedirs.detail"), html.EscapeString(result.Detaille)))
	b.WriteString(`</div>`)
	w.Write([]byte(b.String()))
}

// ─── ID photos (M12) ──────────────────────────────────────────────

func (s *Server) pagePhotos(w http.ResponseWriter, r *http.Request, sess *session) {
	d := s.donnees(r, Tr(s.langue(r), "photos.titre"))
	d.Connecte = true
	d.Utilisateur = sess.Utilisateur
	d.Domaine = sess.Domaine
	d.Controleur = sess.Controleur
	s.rendre(w, http.StatusOK, "photos.html", d)
}

func (s *Server) photosSimulate(w http.ResponseWriter, r *http.Request, sess *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}

	langue := s.langue(r)
	userDN := strings.TrimSpace(r.FormValue("user_dn"))
	typ := ad.PhotoType(strings.TrimSpace(r.FormValue("type")))
	chemin := strings.TrimSpace(r.FormValue("chemin"))

	params := ad.PhotoParams{
		UserDN: userDN,
		Type:   typ,
		Chemin: chemin,
	}

	pool, err := s.getPool(sess)
	if err != nil {
		s.photosResultatFragment(w, langue, &ad.PhotoResult{
			UserDN:   params.UserDN,
			Type:     params.Type,
			Statut:   "attente_ad",
			Detaille: "AD connection required to check that the account exists",
		})
		return
	}

	result, err := pool.PhotoSimulate(r.Context(), params)
	if err != nil {
		s.erreur(w, Tr(langue, "erreur.connexion_ad")+": "+err.Error())
		return
	}

	s.photosResultatFragment(w, langue, result)
}

func (s *Server) photosExecute(w http.ResponseWriter, r *http.Request, sess *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}

	langue := s.langue(r)
	userDN := strings.TrimSpace(r.FormValue("user_dn"))
	typ := ad.PhotoType(strings.TrimSpace(r.FormValue("type")))
	chemin := strings.TrimSpace(r.FormValue("chemin"))

	params := ad.PhotoParams{
		UserDN: userDN,
		Type:   typ,
		Chemin: chemin,
	}

	pool, err := s.getPool(sess)
	if err != nil {
		s.photosResultatFragment(w, langue, &ad.PhotoResult{
			UserDN:   params.UserDN,
			Type:     params.Type,
			Statut:   "attente_ad",
			Detaille: "AD connection required to apply the photo",
		})
		return
	}

	result, err := pool.PhotoExecute(r.Context(), params)
	if err != nil {
		s.erreur(w, Tr(langue, "erreur.connexion_ad")+": "+err.Error())
		return
	}

	if s.journal != nil {
		entree := nouvelleEntree("photo", result.UserDN, result.Statut,
			fmt.Sprintf("Type: %s, path: %s, size: %s", params.Type, params.Chemin, ad.FormateTaille(params.Taille)))
		entree.Utilisateur = sess.Utilisateur
		entree.Domaine = sess.Domaine
		_ = s.journal.Record(entree)
	}

	s.photosResultatFragment(w, langue, result)
}

// photosResultatFragment renders the HTML fragment of the result.
func (s *Server) photosResultatFragment(w http.ResponseWriter, langue string, result *ad.PhotoResult) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var b strings.Builder
	b.WriteString(`<div class="rounded-xl border border-slate-200 bg-white p-6 shadow-sm dark:border-slate-800 dark:bg-slate-900">`)
	b.WriteString(`<h2 class="text-lg font-semibold">` + Tr(langue, "photos.resultat") + `</h2>`)
	b.WriteString(fmt.Sprintf(`<p class="text-sm"><strong>%s:</strong> %s</p>`, Tr(langue, "photos.utilisateur"), html.EscapeString(result.UserDN)))
	b.WriteString(fmt.Sprintf(`<p class="text-sm"><strong>%s:</strong> %s</p>`, Tr(langue, "photos.type_q"), html.EscapeString(string(result.Type))))
	b.WriteString(fmt.Sprintf(`<p class="text-sm"><strong>%s:</strong> %s</p>`, Tr(langue, "photos.chemin_q"), html.EscapeString(result.Chemin)))
	b.WriteString(fmt.Sprintf(`<p class="text-sm"><strong>%s:</strong> %s</p>`, Tr(langue, "photos.taille_q"), tailleLisible(langue, result.Taille)))
	b.WriteString(fmt.Sprintf(`<p class="text-sm font-medium"><strong>%s:</strong> %s</p>`, Tr(langue, "photos.statut"), html.EscapeString(result.Statut)))
	b.WriteString(fmt.Sprintf(`<p class="text-sm text-slate-500"><strong>%s:</strong> %s</p>`, Tr(langue, "photos.detail"), html.EscapeString(result.Detaille)))
	b.WriteString(`</div>`)
	w.Write([]byte(b.String()))
}

// ─── Shared class spaces (M18) ────────────────────────────────────────────

// dossierClassSpaces returns the configuration folder of the spaces: next
// to config.json (consistent in tests and with Python), otherwise the user folder.
func (s *Server) dossierClassSpaces() string {
	if s.opts.ConfigPath != "" {
		return filepath.Dir(s.opts.ConfigPath)
	}
	if dir, err := classspaces.DossierConfig(); err == nil && dir != "" {
		return dir
	}
	return "."
}

func (s *Server) pageClassSpaces(w http.ResponseWriter, r *http.Request, sess *session) {
	d := s.donnees(r, Tr(s.langue(r), "classspaces.titre"))
	d.Connecte = true
	d.Utilisateur = sess.Utilisateur
	d.Domaine = sess.Domaine
	d.Controleur = sess.Controleur
	d.ConfigClassSpaces = classspaces.ChargerConfig(s.dossierClassSpaces())
	s.rendre(w, http.StatusOK, "class_spaces.html", d)
}

// classSpacesConfig saves the configuration of the class spaces.
func (s *Server) classSpacesConfig(w http.ResponseWriter, r *http.Request, sess *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}

	langue := s.langue(r)
	cfg := classspaces.Config{
		PartageRacine:   strings.TrimSpace(r.FormValue("share_root")),
		ModeleDossier:   strings.TrimSpace(r.FormValue("modele_dossier")),
		GroupeProfs:     strings.TrimSpace(r.FormValue("teachers_group")),
		OUProfs:         strings.TrimSpace(r.FormValue("teachers_ou")),
		AutoSurCreation: r.FormValue("auto_creation") != "",
	}
	if erreurs := cfg.Validate(); len(erreurs) > 0 {
		s.classSpacesMessage(w, langue, strings.Join(erreurs, " "), true)
		return
	}
	if err := classspaces.EnregistrerConfig(s.dossierClassSpaces(), cfg); err != nil {
		s.erreur(w, err.Error())
		return
	}
	if s.journal != nil {
		entree := nouvelleEntree("class_spaces_config", cfg.PartageRacine, "succes",
			fmt.Sprintf("Template: %s, teachers: %s", cfg.ModeleDossier, cfg.GroupeProfs))
		entree.Utilisateur = sess.Utilisateur
		entree.Domaine = sess.Domaine
		_ = s.journal.Record(entree)
	}
	s.classSpacesMessage(w, langue, Tr(langue, "classspaces.config_enregistree"), false)
}

// planClassSpaces completes a plan (members sorted into teachers/students) through the directory.
func (s *Server) planClassSpaces(r *http.Request, pool *ad.Pool, cfg classspaces.Config, plan classspaces.Plan) classspaces.Plan {
	g, err := pool.GroupGet(r.Context(), plan.GroupDN)
	if err != nil {
		return plan
	}
	for _, membreDN := range g.Members {
		u, err := pool.UserGet(r.Context(), membreDN)
		if err != nil {
			continue
		}
		if classspaces.ClasserMembre(u.DN, u.MemberOf, cfg) == classspaces.RoleProf {
			plan.Profs = append(plan.Profs, u.SAMAccountName)
		} else {
			plan.Eleves = append(plan.Eleves, u.SAMAccountName)
		}
	}
	return plan
}

// classSpacesPlan builds and displays the plan of a class space.
func (s *Server) classSpacesPlan(w http.ResponseWriter, r *http.Request, sess *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)
	groupDN := strings.TrimSpace(r.FormValue("group_dn"))
	groupName := strings.TrimSpace(r.FormValue("group_name"))
	if groupDN == "" || groupName == "" {
		s.classSpacesMessage(w, langue, Tr(langue, "classspaces.champs_obligatoires"), true)
		return
	}

	cfg := classspaces.ChargerConfig(s.dossierClassSpaces())
	plan := classspaces.Plan{GroupDN: groupDN, GroupName: groupName, Path: cfg.ResolvePath(groupName)}

	pool, err := s.getPool(sess)
	if err != nil {
		s.classSpacesPlanFragment(w, langue, plan, "attente_ad",
			"AD connection required to list and sort the members")
		return
	}

	plan = s.planClassSpaces(r, pool, cfg, plan)
	entree := classspaces.ChargerEtat(s.dossierClassSpaces())[groupDN]
	diff := classspaces.PlanifierSync(entree.Members, plan.Membres())
	detail := fmt.Sprintf("%d member(s): %d teacher(s), %d student(s) — +%d / -%d since the saved state",
		len(plan.Membres()), len(plan.Profs), len(plan.Eleves), len(diff.Ajoutes), len(diff.Retires))
	s.classSpacesPlanFragment(w, langue, plan, "succes", detail)
}

// classSpacesMarkSynced records the current AD membership as the synchronized
// reference state of a class space.
func (s *Server) classSpacesMarkSynced(w http.ResponseWriter, r *http.Request, sess *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)
	groupDN := strings.TrimSpace(r.FormValue("group_dn"))
	groupName := strings.TrimSpace(r.FormValue("group_name"))
	if groupDN == "" || groupName == "" {
		s.classSpacesMessage(w, langue, Tr(langue, "classspaces.champs_obligatoires"), true)
		return
	}

	pool, err := s.getPool(sess)
	if err != nil {
		s.classSpacesMessage(w, langue, "AD connection required to save the members", true)
		return
	}

	cfg := classspaces.ChargerConfig(s.dossierClassSpaces())
	plan := s.planClassSpaces(r, pool, cfg, classspaces.Plan{
		GroupDN: groupDN, GroupName: groupName, Path: cfg.ResolvePath(groupName),
	})
	if err := classspaces.MarquerSynchronise(s.dossierClassSpaces(), groupDN, plan.Membres()); err != nil {
		s.erreur(w, err.Error())
		return
	}
	s.auditClassSpaces(sess, "class_spaces_marquer_sync", plan)
	s.classSpacesMessage(w, langue,
		fmt.Sprintf("%s (%d membre(s))", Tr(langue, "classspaces.marque_sync"), len(plan.Membres())), false)
}

// classSpacesCreationScript generates the creation script (folder + share + permissions).
func (s *Server) classSpacesCreationScript(w http.ResponseWriter, r *http.Request, sess *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)
	groupDN := strings.TrimSpace(r.FormValue("group_dn"))
	groupName := strings.TrimSpace(r.FormValue("group_name"))
	if groupName == "" {
		s.classSpacesMessage(w, langue, Tr(langue, "classspaces.group_name_obligatoire"), true)
		return
	}

	cfg := classspaces.ChargerConfig(s.dossierClassSpaces())
	plan := classspaces.Plan{GroupDN: groupDN, GroupName: groupName, Path: cfg.ResolvePath(groupName)}
	// The members are only loaded if the group is identified (DN given).
	if groupDN != "" {
		if pool, err := s.getPool(sess); err == nil {
			plan = s.planClassSpaces(r, pool, cfg, plan)
		}
	}

	script := classspaces.ScriptCreation([]classspaces.Plan{plan}, sess.Domaine)
	s.classSpacesScriptFragment(w, langue, plan, script)
	s.auditClassSpaces(sess, "class_spaces_creation_script", plan)
}

// classSpacesSyncScript generates the script that synchronizes AD members ↔ permissions.
func (s *Server) classSpacesSyncScript(w http.ResponseWriter, r *http.Request, sess *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)
	groupDN := strings.TrimSpace(r.FormValue("group_dn"))
	groupName := strings.TrimSpace(r.FormValue("group_name"))
	chemin := strings.TrimSpace(r.FormValue("chemin"))
	if groupDN == "" || groupName == "" {
		s.classSpacesMessage(w, langue, Tr(langue, "classspaces.champs_obligatoires"), true)
		return
	}

	cfg := classspaces.ChargerConfig(s.dossierClassSpaces())
	if chemin == "" {
		chemin = cfg.ResolvePath(groupName)
	}
	plan := classspaces.Plan{GroupDN: groupDN, GroupName: groupName, Path: chemin}

	script := classspaces.ScriptSync(plan, sess.Domaine, cfg.GroupeProfs, cfg.OUProfs)
	s.classSpacesScriptFragment(w, langue, plan, script)
	s.auditClassSpaces(sess, "class_spaces_sync_script", plan)
}

// auditClassSpaces logs the generation of a class space script.
func (s *Server) auditClassSpaces(sess *session, action string, plan classspaces.Plan) {
	if s.journal == nil {
		return
	}
	entree := nouvelleEntree(action, plan.Path, "succes",
		fmt.Sprintf("Group: %s, teachers: %d, students: %d", plan.GroupName, len(plan.Profs), len(plan.Eleves)))
	entree.Utilisateur = sess.Utilisateur
	entree.Domaine = sess.Domaine
	_ = s.journal.Record(entree)
}

// classSpacesMessage renders a simple message (success or error).
func (s *Server) classSpacesMessage(w http.ResponseWriter, langue, message string, erreur bool) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	classe := "text-emerald-600 dark:text-emerald-400"
	if erreur {
		classe = "text-rose-600 dark:text-rose-400"
	}
	fmt.Fprintf(w, `<p class="text-sm %s">%s</p>`, classe, html.EscapeString(message))
}

// classSpacesPlanFragment renders the HTML fragment of a space plan.
func (s *Server) classSpacesPlanFragment(w http.ResponseWriter, langue string, plan classspaces.Plan, statut, detail string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var b strings.Builder
	b.WriteString(`<div class="rounded-xl border border-slate-200 bg-white p-6 shadow-sm dark:border-slate-800 dark:bg-slate-900">`)
	b.WriteString(`<h2 class="text-lg font-semibold">` + Tr(langue, "classspaces.resultat") + `</h2>`)
	b.WriteString(fmt.Sprintf(`<p class="text-sm"><strong>%s:</strong> %s</p>`, Tr(langue, "classspaces.chemin_espace"), html.EscapeString(plan.Path)))
	b.WriteString(fmt.Sprintf(`<p class="text-sm"><strong>%s:</strong> %s</p>`, Tr(langue, "classspaces.partage_nom"), html.EscapeString(plan.ShareName())))
	b.WriteString(fmt.Sprintf(`<p class="text-sm"><strong>%s:</strong> %d</p>`, Tr(langue, "classspaces.profs"), len(plan.Profs)))
	b.WriteString(fmt.Sprintf(`<p class="text-sm"><strong>%s:</strong> %d</p>`, Tr(langue, "classspaces.eleves"), len(plan.Eleves)))
	b.WriteString(fmt.Sprintf(`<p class="text-sm font-medium"><strong>%s:</strong> %s</p>`, Tr(langue, "classspaces.statut"), html.EscapeString(statut)))
	b.WriteString(fmt.Sprintf(`<p class="text-sm text-slate-500"><strong>%s:</strong> %s</p>`, Tr(langue, "classspaces.detail"), html.EscapeString(detail)))
	b.WriteString(`</div>`)
	w.Write([]byte(b.String()))
}

// classSpacesScriptFragment renders the generated PowerShell script.
func (s *Server) classSpacesScriptFragment(w http.ResponseWriter, langue string, plan classspaces.Plan, script string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var b strings.Builder
	b.WriteString(`<div class="rounded-xl border border-slate-200 bg-white p-6 shadow-sm dark:border-slate-800 dark:bg-slate-900">`)
	b.WriteString(`<h2 class="text-lg font-semibold">` + Tr(langue, "classspaces.script") + `</h2>`)
	b.WriteString(fmt.Sprintf(`<p class="text-sm text-slate-500">%s : %s</p>`, Tr(langue, "classspaces.chemin_espace"), html.EscapeString(plan.Path)))
	b.WriteString(`<pre class="mt-3 overflow-x-auto rounded-lg bg-slate-950 p-4 text-xs text-slate-100">`)
	b.WriteString(html.EscapeString(script))
	b.WriteString(`</pre></div>`)
	w.Write([]byte(b.String()))
}

// ─── Microsoft Exchange (M20) ─────────────────────────────────────────────

// dossierExchange returns the Exchange configuration folder.
func (s *Server) dossierExchange() string {
	if s.opts.ConfigPath != "" {
		return filepath.Dir(s.opts.ConfigPath)
	}
	if dir, err := exchange.DossierConfig(); err == nil && dir != "" {
		return dir
	}
	return "."
}

func (s *Server) pageExchange(w http.ResponseWriter, r *http.Request, sess *session) {
	d := s.donnees(r, Tr(s.langue(r), "exchange.titre"))
	d.Connecte = true
	d.Utilisateur = sess.Utilisateur
	d.Domaine = sess.Domaine
	d.Controleur = sess.Controleur
	d.ConfigExchange = exchange.ChargerConfig(filepath.Join(s.dossierExchange(), exchange.FichierConfig))
	s.rendre(w, http.StatusOK, "exchange.html", d)
}

// exchangeConfigDepuisForm builds the Exchange configuration from the form.
func exchangeConfigDepuisForm(r *http.Request) exchange.Config {
	def := exchange.ConfigParDefaut()
	cfg := def
	cfg.Mode = valeurFormulaireOu(r.FormValue("mode"), def.Mode)
	cfg.SMTPDomain = strings.TrimSpace(r.FormValue("smtp_domain"))
	cfg.AliasPattern = valeurFormulaireOu(r.FormValue("alias_pattern"), def.AliasPattern)
	cfg.MailboxQuota = valeurFormulaireOu(r.FormValue("mailbox_quota"), def.MailboxQuota)
	cfg.ArchiveEnabled = r.FormValue("archive_enabled") != ""
	cfg.RetentionPolicy = strings.TrimSpace(r.FormValue("retention_policy"))
	cfg.ExchangeServer = strings.TrimSpace(r.FormValue("exchange_server"))
	cfg.Database = strings.TrimSpace(r.FormValue("database"))
	cfg.TenantID = strings.TrimSpace(r.FormValue("tenant_id"))
	cfg.ClientID = strings.TrimSpace(r.FormValue("client_id"))
	cfg.CertificateThumbprint = strings.TrimSpace(r.FormValue("certificate_thumbprint"))
	cfg.Organization = strings.TrimSpace(r.FormValue("organization"))
	return cfg
}

// valeurFormulaireOu returns the form value, or the default if empty
// (the constrained-choice fields, such as mode, alias pattern and quota, have no
// valid empty value).
func valeurFormulaireOu(valeur, defaut string) string {
	if strings.TrimSpace(valeur) == "" {
		return defaut
	}
	return strings.TrimSpace(valeur)
}

// exchangeConfigForm saves the Exchange configuration.
func (s *Server) exchangeConfigForm(w http.ResponseWriter, r *http.Request, sess *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)
	cfg := exchangeConfigDepuisForm(r)
	if err := exchange.SauvegarderConfig(filepath.Join(s.dossierExchange(), exchange.FichierConfig), cfg); err != nil {
		s.erreur(w, err.Error())
		return
	}
	if s.journal != nil {
		entree := nouvelleEntree("exchange_config", cfg.SMTPDomain, "succes",
			fmt.Sprintf("Mode: %s, quota: %s", cfg.Mode, cfg.MailboxQuota))
		entree.Utilisateur = sess.Utilisateur
		entree.Domaine = sess.Domaine
		_ = s.journal.Record(entree)
	}
	s.exchangeMessage(w, langue, Tr(langue, "exchange.config_enregistree"), false)
}

// lireComptesFormulaire reads the typed list of accounts (one line per account,
// fields separated by ";": sam ; cn ; dn).
func lireComptesFormulaire(r *http.Request) []exchange.UtilisateurBal {
	var comptes []exchange.UtilisateurBal
	for _, ligne := range strings.Split(r.FormValue("comptes"), "\n") {
		ligne = strings.TrimSpace(ligne)
		if ligne == "" {
			continue
		}
		champs := strings.Split(ligne, ";")
		get := func(i int) string {
			if i < len(champs) {
				return strings.TrimSpace(champs[i])
			}
			return ""
		}
		compte := exchange.UtilisateurBal{SAM: get(0), CN: get(1), DN: get(2)}
		if compte.SAM == "" && compte.CN == "" {
			continue
		}
		comptes = append(comptes, compte)
	}
	return comptes
}

// exchangePlansDepuisForm builds the plans from the form.
func (s *Server) exchangePlansDepuisForm(r *http.Request, cfg exchange.Config) []exchange.PlanBal {
	return exchange.ConstruirePlansBals(lireComptesFormulaire(r), cfg, strings.TrimSpace(r.FormValue("domain")))
}

func (s *Server) exchangePlans(w http.ResponseWriter, r *http.Request, _ *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)
	cfg := exchange.ChargerConfig(filepath.Join(s.dossierExchange(), exchange.FichierConfig))
	s.exchangePlansFragment(w, langue, s.exchangePlansDepuisForm(r, cfg))
}

func (s *Server) exchangeOnpremScript(w http.ResponseWriter, r *http.Request, _ *session) {
	s.exchangeScript(w, r, "onprem")
}

func (s *Server) exchangeOnlineScript(w http.ResponseWriter, r *http.Request, _ *session) {
	s.exchangeScript(w, r, "online")
}

// exchangeScript generates a mailbox script (on-premises or online).
func (s *Server) exchangeScript(w http.ResponseWriter, r *http.Request, mode string) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)
	cfg := exchange.ChargerConfig(filepath.Join(s.dossierExchange(), exchange.FichierConfig))
	cfg.Mode = mode
	plans := s.exchangePlansDepuisForm(r, cfg)
	var script string
	if mode == "online" {
		script = exchange.ScriptEnLigne(plans, cfg)
	} else {
		script = exchange.ScriptSurSite(plans, cfg)
	}
	s.exchangeScriptFragment(w, langue, script)
}

func (s *Server) exchangePolicyScript(w http.ResponseWriter, r *http.Request, _ *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)
	cfg := exchange.ChargerConfig(filepath.Join(s.dossierExchange(), exchange.FichierConfig))
	s.exchangeScriptFragment(w, langue, exchange.ScriptPolitiqueAdresses(cfg))
}

// exchangeMessage renders a simple message (success or error).
func (s *Server) exchangeMessage(w http.ResponseWriter, langue, message string, erreur bool) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	classe := "text-emerald-600 dark:text-emerald-400"
	if erreur {
		classe = "text-rose-600 dark:text-rose-400"
	}
	fmt.Fprintf(w, `<p class="text-sm %s">%s</p>`, classe, html.EscapeString(message))
}

// exchangePlansFragment renders the table of the mailbox plans.
func (s *Server) exchangePlansFragment(w http.ResponseWriter, langue string, plans []exchange.PlanBal) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var b strings.Builder
	b.WriteString(`<div class="rounded-lg border border-slate-200 bg-white p-4 text-sm dark:border-slate-800 dark:bg-slate-900">`)
	b.WriteString(fmt.Sprintf(`<p class="font-semibold">%d %s</p>`, len(plans), Tr(langue, "exchange.plans")))
	if len(plans) == 0 {
		b.WriteString(`<p class="text-slate-500">` + Tr(langue, "exchange.aucun") + `</p></div>`)
		w.Write([]byte(b.String()))
		return
	}
	b.WriteString(`<table class="mt-2 w-full text-xs"><thead><tr class="text-left text-slate-500">`)
	b.WriteString(`<th class="py-1 pr-3">` + Tr(langue, "exchange.col_identifiant") + `</th>`)
	b.WriteString(`<th class="py-1 pr-3">` + Tr(langue, "exchange.col_principal") + `</th>`)
	b.WriteString(`<th class="py-1 pr-3">` + Tr(langue, "exchange.col_alias") + `</th>`)
	b.WriteString(`<th class="py-1">` + Tr(langue, "exchange.col_upn") + `</th>`)
	b.WriteString(`</tr></thead><tbody>`)
	for _, plan := range plans {
		identifiant := plan.SAM
		if identifiant == "" {
			identifiant = plan.CN
		}
		b.WriteString(fmt.Sprintf(`<tr class="border-t border-slate-100 dark:border-slate-800"><td class="py-1 pr-3 font-mono">%s</td><td class="py-1 pr-3 font-mono">%s</td><td class="py-1 pr-3 font-mono">%s</td><td class="py-1 font-mono">%s</td></tr>`,
			html.EscapeString(identifiant), html.EscapeString(plan.Primaire),
			html.EscapeString(strings.Join(plan.Alias, ", ")), html.EscapeString(plan.UPN)))
	}
	b.WriteString(`</tbody></table></div>`)
	w.Write([]byte(b.String()))
}

// exchangeScriptFragment renders a generated PowerShell script.
func (s *Server) exchangeScriptFragment(w http.ResponseWriter, langue, script string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var b strings.Builder
	b.WriteString(`<div class="rounded-xl border border-slate-200 bg-white p-6 shadow-sm dark:border-slate-800 dark:bg-slate-900">`)
	b.WriteString(`<h2 class="text-lg font-semibold">` + Tr(langue, "exchange.script") + `</h2>`)
	b.WriteString(`<pre class="mt-3 overflow-x-auto rounded-lg bg-slate-950 p-4 text-xs text-slate-100">`)
	b.WriteString(html.EscapeString(script))
	b.WriteString(`</pre></div>`)
	w.Write([]byte(b.String()))
}

// ─── RBAC: delegation of administration (M26) ────────────────────────────

// RoleRBACUI exposes a role and its permissions to the template.
type RoleRBACUI struct {
	Role        string
	Label       string
	Scoped      bool
	Permissions []string
}

// dossierConfig returns the folder of the shared files (config.json,
// delegations.json, label_templates.json…): next to config.json in tests,
// otherwise the user configuration folder (shared with Python).
func (s *Server) dossierConfig() string { return dossierConfigOpts(s.opts) }

func dossierConfigOpts(opts Options) string {
	if opts.ConfigPath != "" {
		return filepath.Dir(opts.ConfigPath)
	}
	if dir, err := config.ConfigDir(); err == nil && dir != "" {
		return dir
	}
	return "."
}

// cheminDelegations returns the path of delegations.json.
func (s *Server) cheminDelegations() string {
	return filepath.Join(s.dossierConfig(), rbac.NomFichier)
}

func (s *Server) pageRBAC(w http.ResponseWriter, r *http.Request, sess *session) {
	d := s.donnees(r, Tr(s.langue(r), "rbac.titre"))
	d.Connecte = true
	d.Utilisateur = sess.Utilisateur
	d.Domaine = sess.Domaine
	d.Controleur = sess.Controleur

	if grants, err := rbac.ChargerGrants(s.cheminDelegations()); err == nil {
		d.Grants = grants
	}
	for _, role := range rbac.RoleOrder {
		scoped := false
		for _, s := range rbac.ScopedRoles {
			if s == role {
				scoped = true
			}
		}
		perms := make([]string, 0, len(rbac.RolePermissions[role]))
		for permission := range rbac.RolePermissions[role] {
			perms = append(perms, permission)
		}
		d.RolesRBAC = append(d.RolesRBAC, RoleRBACUI{
			Role: string(role), Label: rbac.RoleLabel(role), Scoped: scoped, Permissions: perms,
		})
	}
	s.rendre(w, http.StatusOK, "rbac.html", d)
}

// rbacAjouter saves a new delegate.
func (s *Server) rbacAjouter(w http.ResponseWriter, r *http.Request, sess *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)
	s.delegationsMu.Lock()
	defer s.delegationsMu.Unlock()
	grants, err := rbac.ChargerGrants(s.cheminDelegations())
	if err != nil {
		s.rbacMessage(w, langue, err.Error(), true)
		return
	}
	grant := rbac.Grant{
		ID:        rbac.UniqueGrantID(grants),
		Operateur: strings.TrimSpace(r.FormValue("operateur")),
		Role:      rbac.Role(strings.TrimSpace(r.FormValue("role"))),
		Site:      strings.TrimSpace(r.FormValue("site")),
		OUs:       lignesSimples(r.FormValue("ous")),
		Groupes:   lignesSimples(r.FormValue("groupes")),
		Actif:     r.FormValue("actif") != "",
	}
	if errs := grant.Validate(); len(errs) > 0 {
		s.rbacMessage(w, langue, strings.Join(errs, " "), true)
		return
	}
	grants = append(grants, grant)
	if !s.garderAccesAdmin(sess, grants) {
		s.rbacMessage(w, langue, Tr(langue, "rbac.perte_admin"), true)
		return
	}
	if err := rbac.SauvegarderGrants(grants, s.cheminDelegations()); err != nil {
		s.rbacMessage(w, langue, err.Error(), true)
		return
	}
	if s.journal != nil {
		entree := nouvelleEntree("rbac_ajout", grant.Operateur, "succes",
			fmt.Sprintf("Role %s", grant.Role))
		_ = s.journal.Record(entree)
	}
	s.rbacMessage(w, langue, fmt.Sprintf(Tr(langue, "rbac.ajoute"), grant.Operateur), false)
}

// rbacSupprimer removes a delegate.
func (s *Server) rbacSupprimer(w http.ResponseWriter, r *http.Request, sess *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)
	id := strings.TrimSpace(r.FormValue("id"))
	if id == "" {
		s.rbacMessage(w, langue, Tr(langue, "rbac.id_obligatoire"), true)
		return
	}
	s.delegationsMu.Lock()
	defer s.delegationsMu.Unlock()
	grants, err := rbac.ChargerGrants(s.cheminDelegations())
	if err != nil {
		s.rbacMessage(w, langue, err.Error(), true)
		return
	}
	restants := make([]rbac.Grant, 0, len(grants))
	supprime := false
	for _, grant := range grants {
		if grant.ID == id {
			supprime = true
			continue
		}
		restants = append(restants, grant)
	}
	if !supprime {
		s.rbacMessage(w, langue, Tr(langue, "rbac.introuvable"), true)
		return
	}
	if !s.garderAccesAdmin(sess, restants) {
		s.rbacMessage(w, langue, Tr(langue, "rbac.perte_admin"), true)
		return
	}
	if err := rbac.SauvegarderGrants(restants, s.cheminDelegations()); err != nil {
		s.rbacMessage(w, langue, err.Error(), true)
		return
	}
	s.rbacMessage(w, langue, Tr(langue, "rbac.supprime"), false)
}

// rbacMessage renders a simple message (success or error).
func (s *Server) rbacMessage(w http.ResponseWriter, langue, message string, erreur bool) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	classe := "text-emerald-600 dark:text-emerald-400"
	if erreur {
		classe = "text-rose-600 dark:text-rose-400"
	}
	fmt.Fprintf(w, `<p class="text-sm %s">%s</p>`, classe, html.EscapeString(message))
}

// lignesSimples splits a text area into non-empty lines (one DN per
// line), without any further splitting.
func lignesSimples(valeur string) []string {
	var lignes []string
	for _, ligne := range strings.Split(valeur, "\n") {
		if ligne = strings.TrimSpace(ligne); ligne != "" {
			lignes = append(lignes, ligne)
		}
	}
	return lignes
}

// ─── Advanced labels (M24) ───────────────────────────────────────────────

// cheminModelesLabel returns the path of label_templates.json.
func (s *Server) cheminModelesLabel() string {
	return filepath.Join(s.dossierConfig(), label.NomFichier)
}

// cheminMailLabel returns the path of label_mail.json.
func (s *Server) cheminMailLabel() string {
	return filepath.Join(s.dossierConfig(), mailer.NomFichier)
}

// cheminCleLabel returns the path of the local key (secret.key).
func (s *Server) cheminCleLabel() string {
	return filepath.Join(s.dossierConfig(), mailer.NomFichierCle)
}

// trouverModeleLabel returns a label template by identifier.
func trouverModeleLabel(modeles []label.ModeleLabel, id string) (label.ModeleLabel, bool) {
	for _, m := range modeles {
		if m.ID == id {
			return m, true
		}
	}
	return label.ModeleLabel{}, false
}

// lignesDemonstration builds fictitious accounts to preview a template.
func lignesDemonstration(nombre int) []map[string]any {
	lignes := make([]map[string]any, 0, nombre)
	for i := 1; i <= nombre; i++ {
		lignes = append(lignes, label.BuildLigneExport(map[string]any{
			"dn":        fmt.Sprintf("CN=Eleve %d,OU=3emeA,DC=exemple,DC=local", i),
			"sam":       fmt.Sprintf("eleve%d", i),
			"cn":        fmt.Sprintf("Eleve %d", i),
			"givenName": fmt.Sprintf("Prenom%d", i),
			"sn":        fmt.Sprintf("Nom%d", i),
			"mail":      fmt.Sprintf("eleve%d@exemple.local", i),
		}))
	}
	return lignes
}

func (s *Server) pageLabel(w http.ResponseWriter, r *http.Request, sess *session) {
	d := s.donnees(r, Tr(s.langue(r), "label.titre"))
	d.Connecte = true
	d.Utilisateur = sess.Utilisateur
	d.Domaine = sess.Domaine
	d.Controleur = sess.Controleur

	d.ModelesLabel = label.ChargerModeles(s.cheminModelesLabel())
	d.MailLabel = *mailer.ChargerConfig(s.cheminMailLabel(), s.cheminCleLabel())
	s.rendre(w, http.StatusOK, "label.html", d)
}

// labelApercu generates a demonstration label sheet (download).
func (s *Server) labelApercu(w http.ResponseWriter, r *http.Request, _ *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	modele, ok := trouverModeleLabel(label.ChargerModeles(s.cheminModelesLabel()), strings.TrimSpace(r.FormValue("modele")))
	if !ok {
		s.erreur(w, Tr(s.langue(r), "label.modele_introuvable"))
		return
	}
	nombre := bornesInt(r.FormValue("nb"), 6, 1, 50)
	donnees, _, err := label.RendreEtiquettesPDF(lignesDemonstration(nombre), modele, nil)
	if err != nil {
		s.erreur(w, err.Error())
		return
	}
	s.telechargerPDF(w, "apercu_"+modele.ID+".pdf", donnees)
}

// labelTrombinoscope generates a demonstration photo directory.
func (s *Server) labelTrombinoscope(w http.ResponseWriter, r *http.Request, _ *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)
	page := strings.TrimSpace(r.FormValue("page"))
	if page == "" {
		page = "A4"
	}
	titre := strings.TrimSpace(r.FormValue("titre"))
	if titre == "" {
		titre = Tr(langue, "label.trombi_titre_defaut")
	}
	nombre := bornesInt(r.FormValue("nb"), 12, 1, 100)
	donnees, _, err := label.GenererTrombinoscopePDF(lignesDemonstration(nombre), label.OptionsTrombinoscope{
		Page: page, Colonnes: bornesInt(r.FormValue("colonnes"), label.ColonnesParDefaut, 1, 8), Titre: titre,
	})
	if err != nil {
		s.erreur(w, err.Error())
		return
	}
	s.telechargerPDF(w, "trombinoscope.pdf", donnees)
}

// labelMail saves the SMTP configuration of the labels.
func (s *Server) labelMail(w http.ResponseWriter, r *http.Request, _ *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	cfg := mailer.ChargerConfig(s.cheminMailLabel(), s.cheminCleLabel())
	if v := strings.TrimSpace(r.FormValue("host")); v != "" {
		cfg.Host = v
	}
	if v := strings.TrimSpace(r.FormValue("port")); v != "" {
		cfg.Port = bornesInt(v, cfg.Port, 1, 65535)
	}
	cfg.Username = strings.TrimSpace(r.FormValue("username"))
	if v := strings.TrimSpace(r.FormValue("password")); v != "" {
		cfg.Password = v
	}
	if v := strings.TrimSpace(r.FormValue("from")); v != "" {
		cfg.FromAddr = v
	}
	if v := strings.TrimSpace(r.FormValue("from_name")); v != "" {
		cfg.FromName = v
	}
	cfg.UseSSL = valeurCaseACocher(r.FormValue("ssl"))
	cfg.UseTLS = !valeurCaseACocher(r.FormValue("no_tls")) && !cfg.UseSSL
	if _, err := mailer.SauvegarderConfig(cfg, s.cheminMailLabel(), s.cheminCleLabel()); err != nil {
		s.erreur(w, err.Error())
		return
	}
	http.Redirect(w, r, "/app/label", http.StatusSeeOther)
}

// labelSupprimer removes a custom template.
func (s *Server) labelSupprimer(w http.ResponseWriter, r *http.Request, _ *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	id := strings.TrimSpace(r.FormValue("id"))
	modeles := label.ChargerModeles(s.cheminModelesLabel())
	restants := make([]label.ModeleLabel, 0, len(modeles))
	supprime := false
	for _, m := range modeles {
		if m.ID == id {
			supprime = true
			continue
		}
		restants = append(restants, m)
	}
	if !supprime {
		s.erreur(w, Tr(s.langue(r), "label.modele_introuvable"))
		return
	}
	if _, err := label.SauvegarderModeles(restants, s.cheminModelesLabel()); err != nil {
		s.erreur(w, err.Error())
		return
	}
	http.Redirect(w, r, "/app/label", http.StatusSeeOther)
}

// telechargerPDF prepares a PDF download response.
func (s *Server) telechargerPDF(w http.ResponseWriter, nom string, donnees []byte) {
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="`+nom+`"`)
	_, _ = w.Write(donnees)
}

// bornesInt converts a form value to a bounded integer.
func bornesInt(valeur string, defaut, min, max int) int {
	n, err := strconv.Atoi(strings.TrimSpace(valeur))
	if err != nil {
		n = defaut
	}
	if n < min {
		n = min
	}
	if n > max {
		n = max
	}
	return n
}

// ─── Multi-site / multi-domain (M25) ─────────────────────────────────────

// dossierMultisite returns the folder of domaines.json: next to config.json
// in tests, otherwise the user configuration folder (shared with Python).
func (s *Server) dossierMultisite() string {
	if s.opts.ConfigPath != "" {
		return filepath.Dir(s.opts.ConfigPath)
	}
	if dir, err := config.ConfigDir(); err == nil && dir != "" {
		return dir
	}
	return "."
}

// cheminSites returns the path of domaines.json.
func (s *Server) cheminSites() string {
	return filepath.Join(s.dossierMultisite(), multisite.NomFichier)
}

// cheminCleSites returns the path of the local key (secret.key).
func (s *Server) cheminCleSites() string {
	return filepath.Join(s.dossierMultisite(), multisite.NomFichierCle)
}

func (s *Server) pageMultisite(w http.ResponseWriter, r *http.Request, sess *session) {
	d := s.donnees(r, Tr(s.langue(r), "multisite.titre"))
	d.Connecte = true
	d.Utilisateur = sess.Utilisateur
	d.Domaine = sess.Domaine
	d.Controleur = sess.Controleur

	if profils, err := multisite.ChargerSites(s.cheminSites(), s.cheminCleSites()); err == nil {
		d.Sites = profils
	}
	if s.journal != nil {
		if domaines, err := s.journal.Domains(); err == nil {
			d.DomainesJournal = domaines
		}
	}
	s.rendre(w, http.StatusOK, "multisite.html", d)
}

// multisiteAjouter saves a new domain profile.
func (s *Server) multisiteAjouter(w http.ResponseWriter, r *http.Request, _ *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)
	profils, err := multisite.ChargerSites(s.cheminSites(), s.cheminCleSites())
	if err != nil {
		s.multisiteMessage(w, langue, err.Error(), true)
		return
	}
	memoriser := r.FormValue("remember_password") != ""
	profil := multisite.NouveauProfil(
		strings.TrimSpace(r.FormValue("label")),
		strings.TrimSpace(r.FormValue("domain")),
		multisite.AvecControleur(r.FormValue("controller")),
		multisite.AvecIdentifiant(r.FormValue("username")),
		multisite.AvecMotDePasse(r.FormValue("password"), memoriser),
		multisite.AvecVerificationCertificat(valeurCaseACocher(r.FormValue("verify_certificate"))),
		multisite.AvecCACert(r.FormValue("ca_cert_path")),
		multisite.AvecExistants(profils),
	)
	if errs := profil.Validate(); len(errs) > 0 {
		s.multisiteMessage(w, langue, strings.Join(errs, " "), true)
		return
	}
	profils = append(profils, profil)
	if err := multisite.SauvegarderSites(profils, s.cheminSites(), s.cheminCleSites()); err != nil {
		s.multisiteMessage(w, langue, err.Error(), true)
		return
	}
	if s.journal != nil {
		entree := nouvelleEntree("multisite_ajout", profil.Domain, "succes", profil.DisplayName())
		_ = s.journal.Record(entree)
	}
	s.multisiteMessage(w, langue, fmt.Sprintf(Tr(langue, "multisite.ajoute"), profil.DisplayName()), false)
}

// multisiteSupprimer removes a domain profile.
func (s *Server) multisiteSupprimer(w http.ResponseWriter, r *http.Request, _ *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)
	id := strings.TrimSpace(r.FormValue("id"))
	if id == "" {
		s.multisiteMessage(w, langue, Tr(langue, "multisite.id_obligatoire"), true)
		return
	}
	profils, err := multisite.ChargerSites(s.cheminSites(), s.cheminCleSites())
	if err != nil {
		s.multisiteMessage(w, langue, err.Error(), true)
		return
	}
	restants := make([]multisite.ProfilDomaine, 0, len(profils))
	supprime := false
	for _, profil := range profils {
		if profil.ID == id {
			supprime = true
			continue
		}
		restants = append(restants, profil)
	}
	if !supprime {
		s.multisiteMessage(w, langue, Tr(langue, "multisite.introuvable"), true)
		return
	}
	if err := multisite.SauvegarderSites(restants, s.cheminSites(), s.cheminCleSites()); err != nil {
		s.multisiteMessage(w, langue, err.Error(), true)
		return
	}
	s.multisiteMessage(w, langue, Tr(langue, "multisite.supprime"), false)
}

// multisiteMessage renders a simple message (success or error).
func (s *Server) multisiteMessage(w http.ResponseWriter, langue, message string, erreur bool) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	classe := "text-emerald-600 dark:text-emerald-400"
	if erreur {
		classe = "text-rose-600 dark:text-rose-400"
	}
	fmt.Fprintf(w, `<p class="text-sm %s">%s</p>`, classe, html.EscapeString(message))
}

// valeurCaseACocher tells whether a form checkbox is ticked.
func valeurCaseACocher(valeur string) bool {
	switch strings.ToLower(strings.TrimSpace(valeur)) {
	case "1", "on", "true", "oui", "yes":
		return true
	default:
		return false
	}
}

// ─── Local password vault ─────────────────────────────────────────────────

// dossierCoffre returns the vault folder: next to config.json in tests,
// otherwise the user data folder (shared with Python).
func (s *Server) dossierCoffre() string { return dossierCoffreOpts(s.opts) }

func dossierCoffreOpts(opts Options) string {
	if opts.ConfigPath != "" {
		return filepath.Dir(opts.ConfigPath)
	}
	if dir, err := config.DataDir(); err == nil && dir != "" {
		return dir
	}
	return "."
}

// ouvrirCoffreUI opens the shared vault (or the one of the test folder).
func (s *Server) ouvrirCoffreUI() (*vault.Vault, error) {
	chemin := filepath.Join(s.dossierCoffre(), vault.NomFichier)
	if s.opts.ConfigPath == "" {
		if defaut, err := vault.CheminParDefaut(); err == nil {
			chemin = defaut
		}
	}
	cle := ""
	if s.opts.ConfigPath != "" {
		cle = filepath.Join(s.dossierCoffre(), vault.NomFichierCle)
	}
	return vault.New(chemin, cle)
}

func (s *Server) pageVault(w http.ResponseWriter, r *http.Request, sess *session) {
	d := s.donnees(r, Tr(s.langue(r), "vault.titre"))
	d.Connecte = true
	d.Utilisateur = sess.Utilisateur
	d.Domaine = sess.Domaine
	d.Controleur = sess.Controleur

	v, err := s.ouvrirCoffreUI()
	if err != nil {
		s.erreur(w, err.Error())
		return
	}
	defer func() { _ = v.Close() }()
	if sams, err := v.Liste(); err == nil {
		d.CoffreSAMs = sams
	}
	if nombre, err := v.Count(); err == nil {
		d.NombreCoffre = nombre
	}
	s.rendre(w, http.StatusOK, "vault.html", d)
}

// vaultRechercher displays the saved password of an account again.
func (s *Server) vaultRechercher(w http.ResponseWriter, r *http.Request, _ *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)
	sam := strings.TrimSpace(r.FormValue("sam"))
	if sam == "" {
		s.vaultMessage(w, langue, Tr(langue, "vault.sam_obligatoire"), true)
		return
	}
	v, err := s.ouvrirCoffreUI()
	if err != nil {
		s.erreur(w, err.Error())
		return
	}
	defer func() { _ = v.Close() }()
	motDePasse, ok := v.Get(sam)
	if !ok {
		s.vaultMessage(w, langue, fmt.Sprintf(Tr(langue, "vault.absent"), sam), true)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, `<div class="rounded-lg border border-slate-200 bg-white p-4 text-sm dark:border-slate-800 dark:bg-slate-900">`+
		`<p class="font-semibold">%s</p>`+
		`<p class="mt-2 font-mono text-base text-emerald-600 dark:text-emerald-400">%s</p></div>`,
		html.EscapeString(sam), html.EscapeString(motDePasse))
}

// vaultSupprimer deletes the entry of an account.
func (s *Server) vaultSupprimer(w http.ResponseWriter, r *http.Request, _ *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)
	sam := strings.TrimSpace(r.FormValue("sam"))
	if sam == "" {
		s.vaultMessage(w, langue, Tr(langue, "vault.sam_obligatoire"), true)
		return
	}
	v, err := s.ouvrirCoffreUI()
	if err != nil {
		s.erreur(w, err.Error())
		return
	}
	defer func() { _ = v.Close() }()
	if err := v.Delete(sam); err != nil {
		s.vaultMessage(w, langue, err.Error(), true)
		return
	}
	s.vaultMessage(w, langue, fmt.Sprintf(Tr(langue, "vault.supprime"), sam), false)
}

// vaultPurger empties the vault completely.
func (s *Server) vaultPurger(w http.ResponseWriter, r *http.Request, _ *session) {
	langue := s.langue(r)
	v, err := s.ouvrirCoffreUI()
	if err != nil {
		s.erreur(w, err.Error())
		return
	}
	defer func() { _ = v.Close() }()
	supprimes, err := v.ClearAll()
	if err != nil {
		s.vaultMessage(w, langue, err.Error(), true)
		return
	}
	s.vaultMessage(w, langue, fmt.Sprintf(Tr(langue, "vault.purge"), supprimes), false)
}

// vaultMessage renders a simple message (success or error).
func (s *Server) vaultMessage(w http.ResponseWriter, langue, message string, erreur bool) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	classe := "text-emerald-600 dark:text-emerald-400"
	if erreur {
		classe = "text-rose-600 dark:text-rose-400"
	}
	fmt.Fprintf(w, `<p class="text-sm %s">%s</p>`, classe, html.EscapeString(message))
}

// ─── Microsoft 365 / Entra ID (M19) ──────────────────────────────────────

// ConfigM365UI exposes the Microsoft 365 configuration readable by the template:
// the secret (even encrypted) never appears in it.
type ConfigM365UI struct {
	TenantID        string
	ClientID        string
	AuthMode        string
	CertificatePath string
	UsageLocation   string
	SecretDefini    bool
}

// dossierM365 returns the Microsoft 365 configuration folder.
func (s *Server) dossierM365() string {
	if s.opts.ConfigPath != "" {
		return filepath.Dir(s.opts.ConfigPath)
	}
	if dir, err := graph.DossierConfig(); err == nil && dir != "" {
		return dir
	}
	return "."
}

// cheminM365 returns the path of the m365.json file shared with Python.
func (s *Server) cheminM365() string {
	return filepath.Join(s.dossierM365(), graph.FichierConfig)
}

func (s *Server) pageM365(w http.ResponseWriter, r *http.Request, sess *session) {
	d := s.donnees(r, Tr(s.langue(r), "m365.titre"))
	d.Connecte = true
	d.Utilisateur = sess.Utilisateur
	d.Domaine = sess.Domaine
	d.Controleur = sess.Controleur
	cfg := graph.ChargerConfig(s.cheminM365())
	d.ConfigM365 = ConfigM365UI{
		TenantID:        cfg.TenantID,
		ClientID:        cfg.ClientID,
		AuthMode:        cfg.AuthMode,
		CertificatePath: cfg.CertificatePath,
		UsageLocation:   cfg.UsageLocation,
		SecretDefini:    cfg.ClientSecret != "",
	}
	s.rendre(w, http.StatusOK, "m365.html", d)
}

// m365ConfigDepuisForm applies the form to a base configuration (the
// secret is only replaced if the field is filled in: it is never
// displayed again in the template).
func m365ConfigDepuisForm(r *http.Request, base graph.Config) graph.Config {
	def := graph.ConfigParDefaut()
	base.TenantID = strings.TrimSpace(r.FormValue("tenant_id"))
	base.ClientID = strings.TrimSpace(r.FormValue("client_id"))
	base.AuthMode = valeurFormulaireOu(r.FormValue("auth_mode"), def.AuthMode)
	base.CertificatePath = strings.TrimSpace(r.FormValue("certificate_path"))
	base.UsageLocation = valeurFormulaireOu(r.FormValue("usage_location"), def.UsageLocation)
	if secret := strings.TrimSpace(r.FormValue("client_secret")); secret != "" {
		base.ClientSecret = secret
	}
	return base
}

// m365ConfigForm saves the Microsoft 365 configuration.
func (s *Server) m365ConfigForm(w http.ResponseWriter, r *http.Request, sess *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)
	cfg := m365ConfigDepuisForm(r, graph.ChargerConfig(s.cheminM365()))
	if err := graph.SauvegarderConfig(s.cheminM365(), cfg); err != nil {
		s.erreur(w, err.Error())
		return
	}
	if s.journal != nil {
		entree := nouvelleEntree("m365_config", cfg.TenantID, "succes",
			fmt.Sprintf("Auth mode: %s", cfg.AuthMode))
		entree.Utilisateur = sess.Utilisateur
		entree.Domaine = sess.Domaine
		_ = s.journal.Record(entree)
	}
	s.m365Message(w, langue, Tr(langue, "m365.config_enregistree"), false)
}

// lignesFormulaire splits a text area into lines, and each line into fields
// separated by ";" (spaces trimmed, empty lines ignored).
func lignesFormulaire(valeur string) [][]string {
	var resultat [][]string
	for _, ligne := range strings.Split(valeur, "\n") {
		ligne = strings.TrimSpace(ligne)
		if ligne == "" {
			continue
		}
		champs := strings.Split(ligne, ";")
		for i := range champs {
			champs[i] = strings.TrimSpace(champs[i])
		}
		resultat = append(resultat, champs)
	}
	return resultat
}

// m365UserPlans prepares the cloud accounts from the AD accounts typed.
func (s *Server) m365UserPlans(w http.ResponseWriter, r *http.Request, _ *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)
	var comptes []m365.CompteAD
	for _, champs := range lignesFormulaire(r.FormValue("comptes")) {
		compte := m365.CompteAD{SAM: champs[0]}
		if len(champs) > 1 {
			compte.CN = champs[1]
		}
		comptes = append(comptes, compte)
	}
	if len(comptes) == 0 {
		s.m365Message(w, langue, Tr(langue, "m365.comptes_obligatoires"), true)
		return
	}
	var existants []string
	for _, champs := range lignesFormulaire(r.FormValue("existing_upns")) {
		existants = append(existants, champs[0])
	}
	plans := m365.ConstruirePlansUtilisateurs(comptes, strings.TrimSpace(r.FormValue("domain")), existants)
	libelles := make([]string, 0, len(plans))
	for _, plan := range plans {
		libelles = append(libelles, plan.Label())
	}
	s.m365PlansFragment(w, langue, libelles)
}

// m365GroupPlans prepares the Entra groups from the AD groups typed.
func (s *Server) m365GroupPlans(w http.ResponseWriter, r *http.Request, _ *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)
	kind := strings.TrimSpace(r.FormValue("kind"))
	if _, ok := m365.TypesGroupe[kind]; !ok {
		s.m365Message(w, langue, Tr(langue, "m365.type_inconnu"), true)
		return
	}
	var specs []m365.SpecGroupe
	for _, champs := range lignesFormulaire(r.FormValue("groupes")) {
		spec := m365.SpecGroupe{Nom: champs[0]}
		if len(champs) > 1 {
			spec.Membres = append(spec.Membres, champs[1:]...)
		}
		specs = append(specs, spec)
	}
	if len(specs) == 0 {
		s.m365Message(w, langue, Tr(langue, "m365.groupes_obligatoires"), true)
		return
	}
	plans := m365.ConstruirePlansGroupes(specs, kind, nil)
	libelles := make([]string, 0, len(plans))
	for _, plan := range plans {
		libelles = append(libelles, plan.Label())
	}
	s.m365PlansFragment(w, langue, libelles)
}

// m365Message renders a simple message (success or error).
func (s *Server) m365Message(w http.ResponseWriter, langue, message string, erreur bool) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	classe := "text-emerald-600 dark:text-emerald-400"
	if erreur {
		classe = "text-rose-600 dark:text-rose-400"
	}
	fmt.Fprintf(w, `<p class="text-sm %s">%s</p>`, classe, html.EscapeString(message))
}

// m365PlansFragment renders a list of plans (accounts or groups).
func (s *Server) m365PlansFragment(w http.ResponseWriter, langue string, libelles []string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var b strings.Builder
	b.WriteString(`<div class="rounded-lg border border-slate-200 bg-white p-4 text-sm dark:border-slate-800 dark:bg-slate-900">`)
	title := Tr(langue, "m365.plans")
	fmt.Fprintf(&b, `<p class="font-semibold">%d %s</p>`, len(libelles), html.EscapeString(title))
	if len(libelles) == 0 {
		b.WriteString(`<p class="mt-2 text-slate-500">` + html.EscapeString(Tr(langue, "m365.aucun")) + `</p>`)
	} else {
		b.WriteString(`<ul class="mt-2 space-y-1 font-mono text-xs">`)
		for _, libelle := range libelles {
			b.WriteString(`<li>` + html.EscapeString(libelle) + `</li>`)
		}
		b.WriteString(`</ul>`)
	}
	b.WriteString(`</div>`)
	w.Write([]byte(b.String()))
}

// ─── RDS / Remote Desktop (M21) ───────────────────────────────────────────

// dossierRDS returns the RDS configuration folder: next to config.json
// (consistent in tests and with Python), otherwise the user folder.
func (s *Server) dossierRDS() string {
	if s.opts.ConfigPath != "" {
		return filepath.Dir(s.opts.ConfigPath)
	}
	if dir, err := rds.DossierConfig(); err == nil && dir != "" {
		return dir
	}
	return "."
}

func (s *Server) pageRDS(w http.ResponseWriter, r *http.Request, sess *session) {
	d := s.donnees(r, Tr(s.langue(r), "rds.titre"))
	d.Connecte = true
	d.Utilisateur = sess.Utilisateur
	d.Domaine = sess.Domaine
	d.Controleur = sess.Controleur
	d.ConfigRDS = rds.ChargerConfig(filepath.Join(s.dossierRDS(), rds.FichierConfig))
	s.rendre(w, http.StatusOK, "rds.html", d)
}

// rdsConfigDepuisForm builds an RDS configuration from the form.
func rdsConfigDepuisForm(r *http.Request) rds.Config {
	cfg := rds.ChargerConfig("")
	cfg.Broker = strings.TrimSpace(r.FormValue("broker"))
	cfg.Domain = strings.TrimSpace(r.FormValue("domain"))
	if mode := strings.TrimSpace(r.FormValue("profile_mode")); mode != "" {
		cfg.ProfileMode = mode
	}
	cfg.UPDPath = strings.TrimSpace(r.FormValue("upd_path"))
	if taille, err := strconv.Atoi(strings.TrimSpace(r.FormValue("upd_size_gb"))); err == nil {
		cfg.UPDSizeGB = taille
	}
	cfg.UPDIncludePaths = rds.SplitMulti(r.FormValue("upd_include_paths"))
	cfg.UPDExcludePaths = rds.SplitMulti(r.FormValue("upd_exclude_paths"))
	cfg.FSLogixLocations = rds.SplitMulti(r.FormValue("fslogix_locations"))
	if taille, err := strconv.Atoi(strings.TrimSpace(r.FormValue("fslogix_size_mb"))); err == nil {
		cfg.FSLogixSizeMB = taille
	}
	cfg.FSLogixFlipFlop = r.FormValue("fslogix_flipflop") != ""
	return cfg
}

// rdsConfigForm saves the RDS configuration.
func (s *Server) rdsConfigForm(w http.ResponseWriter, r *http.Request, sess *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)
	cfg := rdsConfigDepuisForm(r)
	if err := rds.SauvegarderConfig(filepath.Join(s.dossierRDS(), rds.FichierConfig), cfg); err != nil {
		s.erreur(w, err.Error())
		return
	}
	if s.journal != nil {
		entree := nouvelleEntree("rds_config", cfg.Broker, "succes",
			fmt.Sprintf("Profile mode: %s", cfg.ProfileMode))
		entree.Utilisateur = sess.Utilisateur
		entree.Domaine = sess.Domaine
		_ = s.journal.Record(entree)
	}
	s.rdsMessage(w, langue, Tr(langue, "rds.config_enregistree"), false)
}

// rdsCollectionScript generates the PowerShell script of the session collections.
func (s *Server) rdsCollectionScript(w http.ResponseWriter, r *http.Request, _ *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)
	name := strings.TrimSpace(r.FormValue("name"))
	if name == "" {
		s.rdsMessage(w, langue, Tr(langue, "rds.nom_obligatoire"), true)
		return
	}
	cfg := rds.ChargerConfig(filepath.Join(s.dossierRDS(), rds.FichierConfig))
	plan := rds.ConstruirePlanCollection(
		name, r.FormValue("description"),
		rds.SplitMulti(r.FormValue("hosts")), rds.SplitMulti(r.FormValue("groups")), cfg)
	script, err := rds.ScriptCollections([]rds.PlanCollection{plan}, cfg)
	if err != nil {
		s.rdsMessage(w, langue, err.Error(), true)
		return
	}
	s.rdsScriptFragment(w, langue, script)
}

// rdsRemoteAppScript generates the PowerShell script that publishes the RemoteApps.
func (s *Server) rdsRemoteAppScript(w http.ResponseWriter, r *http.Request, _ *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)
	displayName := strings.TrimSpace(r.FormValue("display_name"))
	filePath := strings.TrimSpace(r.FormValue("file_path"))
	collection := strings.TrimSpace(r.FormValue("collection"))
	if displayName == "" || filePath == "" || collection == "" {
		s.rdsMessage(w, langue, Tr(langue, "rds.champs_obligatoires"), true)
		return
	}
	cfg := rds.ChargerConfig(filepath.Join(s.dossierRDS(), rds.FichierConfig))
	alias := strings.TrimSpace(r.FormValue("alias"))
	if alias == "" {
		alias = rds.CreerAlias(displayName)
	}
	plan := rds.PlanRemoteApp{
		Alias:           alias,
		DisplayName:     displayName,
		FilePath:        filePath,
		Collection:      collection,
		UserGroups:      normaliserGroupesUI(rds.SplitMulti(r.FormValue("groups")), cfg.Domain),
		ShowInWeb:       r.FormValue("show_in_web") != "",
		FolderName:      strings.TrimSpace(r.FormValue("folder_name")),
		RequiredCommand: strings.TrimSpace(r.FormValue("required_command")),
	}
	if icone, err := strconv.Atoi(strings.TrimSpace(r.FormValue("icon_index"))); err == nil {
		plan.IconIndex = &icone
	}
	script, err := rds.ScriptRemoteApp([]rds.PlanRemoteApp{plan}, cfg)
	if err != nil {
		s.rdsMessage(w, langue, err.Error(), true)
		return
	}
	s.rdsScriptFragment(w, langue, script)
}

// rdsFSLogixScript generates the PowerShell script that configures FSLogix.
func (s *Server) rdsFSLogixScript(w http.ResponseWriter, r *http.Request, _ *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)
	cfg := rds.ChargerConfig(filepath.Join(s.dossierRDS(), rds.FichierConfig))
	script, err := rds.ScriptFSLogix(cfg)
	if err != nil {
		s.rdsMessage(w, langue, err.Error(), true)
		return
	}
	s.rdsScriptFragment(w, langue, script)
}

// normaliserGroupesUI applies the DOMAINE prefix to the groups without a domain.
func normaliserGroupesUI(groupes []string, domaine string) []string {
	resultat := []string{}
	for _, groupe := range groupes {
		normalise := rds.NormaliserRefGroupe(groupe, domaine)
		if normalise != "" && !contientValeur(resultat, normalise) {
			resultat = append(resultat, normalise)
		}
	}
	return resultat
}

// contientValeur tells whether a slice of strings holds a value.
func contientValeur(valeurs []string, cible string) bool {
	for _, v := range valeurs {
		if v == cible {
			return true
		}
	}
	return false
}

// rdsMessage renders a simple message (success or error).
func (s *Server) rdsMessage(w http.ResponseWriter, langue, message string, erreur bool) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	classe := "text-emerald-600 dark:text-emerald-400"
	if erreur {
		classe = "text-rose-600 dark:text-rose-400"
	}
	fmt.Fprintf(w, `<p class="text-sm %s">%s</p>`, classe, html.EscapeString(message))
}

// rdsScriptFragment renders a generated PowerShell script.
func (s *Server) rdsScriptFragment(w http.ResponseWriter, langue, script string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var b strings.Builder
	b.WriteString(`<div class="rounded-xl border border-slate-200 bg-white p-6 shadow-sm dark:border-slate-800 dark:bg-slate-900">`)
	b.WriteString(`<h2 class="text-lg font-semibold">` + Tr(langue, "rds.script") + `</h2>`)
	b.WriteString(`<pre class="mt-3 overflow-x-auto rounded-lg bg-slate-950 p-4 text-xs text-slate-100">`)
	b.WriteString(html.EscapeString(script))
	b.WriteString(`</pre></div>`)
	w.Write([]byte(b.String()))
}

// ─── SQLite AD cache (T2) ─────────────────────────────────────────────────

// cheminCacheAD returns the path of the AD cache (next to config.json in tests,
// otherwise the path shared with the Python version).
func (s *Server) cheminCacheAD() string {
	if s.opts.ConfigPath != "" {
		return filepath.Join(filepath.Dir(s.opts.ConfigPath), ad.NomFichierCache)
	}
	if chemin, err := ad.CheminCacheParDefaut(); err == nil && chemin != "" {
		return chemin
	}
	return filepath.Join(".", ad.NomFichierCache)
}

// ouvrirCacheAD opens the AD cache for the UI.
func (s *Server) ouvrirCacheAD() (*ad.ADCache, error) {
	return ad.NewADCache(s.cheminCacheAD(), ad.CacheTTLDefaut)
}

func (s *Server) pageADCache(w http.ResponseWriter, r *http.Request, sess *session) {
	d := s.donnees(r, Tr(s.langue(r), "adcache.titre"))
	d.Connecte = true
	d.Utilisateur = sess.Utilisateur
	d.Domaine = sess.Domaine
	d.Controleur = sess.Controleur
	d.CheminCacheAD = s.cheminCacheAD()
	if cache, err := s.ouvrirCacheAD(); err == nil {
		d.StatsCache = cache.Stats()
		d.CacheADPerime = cache.IsStale()
		_ = cache.Close()
	}
	s.rendre(w, http.StatusOK, "ad_cache.html", d)
}

// adCacheSync synchronizes the cache from the directory.
func (s *Server) adCacheSync(w http.ResponseWriter, r *http.Request, sess *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)
	complet := r.FormValue("complet") != ""

	pool, err := s.getPool(sess)
	if err != nil {
		s.adCacheMessage(w, langue, Tr(langue, "adcache.attente_ad"), true)
		return
	}

	cache, err := s.ouvrirCacheAD()
	if err != nil {
		s.erreur(w, err.Error())
		return
	}
	defer func() { _ = cache.Close() }()

	stats, err := cache.Sync(r.Context(), pool, complet)
	if err != nil {
		s.erreur(w, err.Error())
		return
	}
	if s.journal != nil {
		mode := "incremental"
		if complet {
			mode = "full"
		}
		entree := nouvelleEntree("ad_cache_sync", s.cheminCacheAD(), "succes",
			fmt.Sprintf("Sync %s: %d OUs, %d groups, %d users", mode, stats.OUsCount, stats.GroupsCount, stats.UsersCount))
		entree.Utilisateur = sess.Utilisateur
		entree.Domaine = sess.Domaine
		_ = s.journal.Record(entree)
	}
	s.adCacheStatsFragment(w, langue, stats, s.cheminCacheAD())
}

// adCacheSearch searches for users in the cache.
func (s *Server) adCacheSearch(w http.ResponseWriter, r *http.Request, _ *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)
	query := strings.TrimSpace(r.FormValue("query"))
	if query == "" {
		s.adCacheMessage(w, langue, Tr(langue, "adcache.query_obligatoire"), true)
		return
	}

	cache, err := s.ouvrirCacheAD()
	if err != nil {
		s.erreur(w, err.Error())
		return
	}
	defer func() { _ = cache.Close() }()

	users, err := cache.SearchUsers(query, 100)
	if err != nil {
		s.erreur(w, err.Error())
		return
	}
	s.adCacheUsersFragment(w, langue, users)
}

// adCacheOUs lists the OUs of the cache.
func (s *Server) adCacheOUs(w http.ResponseWriter, r *http.Request, _ *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)

	cache, err := s.ouvrirCacheAD()
	if err != nil {
		s.erreur(w, err.Error())
		return
	}
	defer func() { _ = cache.Close() }()

	ous, err := cache.GetOUs(strings.TrimSpace(r.FormValue("parent")))
	if err != nil {
		s.erreur(w, err.Error())
		return
	}
	s.adCacheOUsFragment(w, langue, ous)
}

// adCacheMessage renders a simple message (success or error).
func (s *Server) adCacheMessage(w http.ResponseWriter, langue, message string, erreur bool) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	classe := "text-emerald-600 dark:text-emerald-400"
	if erreur {
		classe = "text-rose-600 dark:text-rose-400"
	}
	fmt.Fprintf(w, `<p class="text-sm %s">%s</p>`, classe, html.EscapeString(message))
}

// adCacheStatsFragment renders the statistics of the cache.
func (s *Server) adCacheStatsFragment(w http.ResponseWriter, langue string, stats ad.CacheStats, chemin string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var b strings.Builder
	b.WriteString(`<div class="rounded-xl border border-slate-200 bg-white p-6 shadow-sm dark:border-slate-800 dark:bg-slate-900">`)
	b.WriteString(`<h2 class="text-lg font-semibold">` + Tr(langue, "adcache.stats_titre") + `</h2>`)
	b.WriteString(fmt.Sprintf(`<p class="text-sm"><strong>%s:</strong> %s</p>`, Tr(langue, "adcache.chemin"), html.EscapeString(chemin)))
	b.WriteString(fmt.Sprintf(`<p class="text-sm"><strong>%s:</strong> %d</p>`, Tr(langue, "adcache.ous"), stats.OUsCount))
	b.WriteString(fmt.Sprintf(`<p class="text-sm"><strong>%s:</strong> %d</p>`, Tr(langue, "adcache.groupes"), stats.GroupsCount))
	b.WriteString(fmt.Sprintf(`<p class="text-sm"><strong>%s:</strong> %d</p>`, Tr(langue, "adcache.utilisateurs"), stats.UsersCount))
	b.WriteString(fmt.Sprintf(`<p class="text-sm"><strong>%s:</strong> %d</p>`, Tr(langue, "adcache.usn"), stats.LastUSNChanged))
	b.WriteString(`</div>`)
	w.Write([]byte(b.String()))
}

// adCacheUsersFragment renders the list of users found.
func (s *Server) adCacheUsersFragment(w http.ResponseWriter, langue string, users []ad.CacheUser) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var b strings.Builder
	b.WriteString(`<div class="rounded-xl border border-slate-200 bg-white p-6 shadow-sm dark:border-slate-800 dark:bg-slate-900">`)
	b.WriteString(`<h2 class="text-lg font-semibold">` + Tr(langue, "adcache.resultat") + `</h2>`)
	if len(users) == 0 {
		b.WriteString(`<p class="text-sm text-slate-500">` + Tr(langue, "adcache.aucun") + `</p>`)
	} else {
		b.WriteString(`<table class="mt-2 w-full text-sm"><thead><tr class="text-left text-xs uppercase text-slate-500">`)
		b.WriteString(`<th class="py-1">` + Tr(langue, "adcache.col_sam") + `</th>`)
		b.WriteString(`<th class="py-1">` + Tr(langue, "adcache.col_cn") + `</th>`)
		b.WriteString(`<th class="py-1">` + Tr(langue, "adcache.col_ou") + `</th>`)
		b.WriteString(`<th class="py-1">` + Tr(langue, "adcache.col_etat") + `</th></tr></thead><tbody>`)
		for _, u := range users {
			etat := Tr(langue, "adcache.actif")
			if u.Desactive {
				etat = Tr(langue, "adcache.desactive")
			}
			b.WriteString(fmt.Sprintf(`<tr class="border-t border-slate-100 dark:border-slate-800"><td class="py-1 font-mono">%s</td><td class="py-1">%s</td><td class="py-1 text-slate-500">%s</td><td class="py-1">%s</td></tr>`,
				html.EscapeString(u.SAM), html.EscapeString(u.CN), html.EscapeString(u.OUDN), html.EscapeString(etat)))
		}
		b.WriteString(`</tbody></table>`)
	}
	b.WriteString(`</div>`)
	w.Write([]byte(b.String()))
}

// adCacheOUsFragment renders the list of OUs.
func (s *Server) adCacheOUsFragment(w http.ResponseWriter, langue string, ous []ad.CacheOU) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var b strings.Builder
	b.WriteString(`<div class="rounded-xl border border-slate-200 bg-white p-6 shadow-sm dark:border-slate-800 dark:bg-slate-900">`)
	b.WriteString(`<h2 class="text-lg font-semibold">` + Tr(langue, "adcache.resultat") + `</h2>`)
	if len(ous) == 0 {
		b.WriteString(`<p class="text-sm text-slate-500">` + Tr(langue, "adcache.aucun") + `</p>`)
	} else {
		b.WriteString(`<ul class="mt-2 space-y-1 text-sm">`)
		for _, o := range ous {
			b.WriteString(fmt.Sprintf(`<li class="font-mono">%s</li>`, html.EscapeString(o.DN)))
		}
		b.WriteString(`</ul>`)
	}
	b.WriteString(`</div>`)
	w.Write([]byte(b.String()))
}

// ─── Advanced import/export (M22) ─────────────────────────────────────────

func (s *Server) pageAdvancedIO(w http.ResponseWriter, r *http.Request, sess *session) {
	d := s.donnees(r, Tr(s.langue(r), "advio.titre"))
	d.Connecte = true
	d.Utilisateur = sess.Utilisateur
	d.Domaine = sess.Domaine
	d.Controleur = sess.Controleur
	if dir, err := ad.DossierConfigAdvIO(); err == nil {
		d.ConfigAdvIO = ad.ChargerConfigAdvIO(dir)
	}
	s.rendre(w, http.StatusOK, "advanced_io.html", d)
}

// advioSourceDepuisForm builds an LDAP source from the form.
func advioSourceDepuisForm(r *http.Request) ad.SourceLDAP {
	mode := r.FormValue("mode")
	if mode == "" {
		mode = ad.SourceLDAPOU
	}
	filtre := strings.TrimSpace(r.FormValue("filtre"))
	if filtre == "" {
		filtre = ad.FiltreUtilisateurs
	}
	return ad.SourceLDAP{
		Mode:      mode,
		OUDN:      strings.TrimSpace(r.FormValue("ou_dn")),
		GroupDN:   strings.TrimSpace(r.FormValue("group_dn")),
		Filtre:    filtre,
		BaseDN:    strings.TrimSpace(r.FormValue("base_dn")),
		Attributs: append([]string(nil), ad.AttributsExportDefaut...),
		Limite:    5000,
	}
}

func (s *Server) advioValidateFilter(w http.ResponseWriter, r *http.Request, _ *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)
	filtre := strings.TrimSpace(r.FormValue("filtre"))
	s.advioFiltreFragment(w, langue, filtre, ad.ValiderFiltreLDAP(filtre))
}

func (s *Server) advioSource(w http.ResponseWriter, r *http.Request, _ *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)
	source := advioSourceDepuisForm(r)
	base, filtre := source.RequeteLDAP()
	s.advioSourceFragment(w, langue, base, filtre, source.Validate())
}

func (s *Server) advioImport(w http.ResponseWriter, r *http.Request, sess *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)
	source := advioSourceDepuisForm(r)
	if erreurs := source.Validate(); len(erreurs) > 0 {
		s.advioMessage(w, langue, strings.Join(erreurs, " "), true)
		return
	}

	pool, err := s.getPool(sess)
	if err != nil {
		s.advioMessage(w, langue, Tr(langue, "advio.attente_ad"), true)
		return
	}
	entrees, err := pool.ImporterDepuisAD(r.Context(), source)
	if err != nil {
		s.erreur(w, err.Error())
		return
	}
	if s.journal != nil {
		entree := nouvelleEntree("adv_io_import", source.Mode, "succes",
			fmt.Sprintf("Import %s: %d entry(ies)", source.Mode, len(entrees)))
		entree.Utilisateur = sess.Utilisateur
		entree.Domaine = sess.Domaine
		_ = s.journal.Record(entree)
	}
	s.advioImportFragment(w, langue, entrees)
}

func (s *Server) advioGEPMapping(w http.ResponseWriter, r *http.Request, _ *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)
	var headers []string
	for _, h := range strings.Split(r.FormValue("headers"), ",") {
		if h = strings.TrimSpace(h); h != "" {
			headers = append(headers, h)
		}
	}
	s.advioMappingFragment(w, langue, ad.SuggererMappingGEP(headers))
}

func (s *Server) advioConfig(w http.ResponseWriter, r *http.Request, _ *session) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	langue := s.langue(r)
	dir, err := ad.DossierConfigAdvIO()
	if err != nil {
		s.erreur(w, err.Error())
		return
	}
	cfg := ad.ConfigAdvIO{CheminOutilGEP: strings.TrimSpace(r.FormValue("gep_tool_path"))}
	if err := ad.EnregistrerConfigAdvIO(dir, cfg); err != nil {
		s.erreur(w, err.Error())
		return
	}
	s.advioMessage(w, langue, Tr(langue, "advio.config_enregistree"), false)
}

// advioMessage renders a simple message.
func (s *Server) advioMessage(w http.ResponseWriter, langue, message string, erreur bool) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	classe := "text-emerald-600 dark:text-emerald-400"
	if erreur {
		classe = "text-rose-600 dark:text-rose-400"
	}
	fmt.Fprintf(w, `<p class="text-sm %s">%s</p>`, classe, html.EscapeString(message))
}

// advioFiltreFragment renders the result of a filter validation.
func (s *Server) advioFiltreFragment(w http.ResponseWriter, langue, filtre string, erreurs []string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var b strings.Builder
	b.WriteString(`<div class="rounded-lg border border-slate-200 bg-white p-4 text-sm dark:border-slate-800 dark:bg-slate-900">`)
	b.WriteString(`<p class="font-mono break-all text-xs text-slate-500">` + html.EscapeString(filtre) + `</p>`)
	if len(erreurs) == 0 {
		b.WriteString(`<p class="mt-2 text-emerald-600 dark:text-emerald-400">` + Tr(langue, "advio.filtre_valide") + `</p>`)
	} else {
		b.WriteString(`<ul class="mt-2 list-disc pl-5 text-rose-600 dark:text-rose-400">`)
		for _, e := range erreurs {
			b.WriteString(`<li>` + html.EscapeString(e) + `</li>`)
		}
		b.WriteString(`</ul>`)
	}
	b.WriteString(`</div>`)
	w.Write([]byte(b.String()))
}

// advioSourceFragment renders the LDAP query built and its validation.
func (s *Server) advioSourceFragment(w http.ResponseWriter, langue, base, filtre string, erreurs []string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var b strings.Builder
	b.WriteString(`<div class="rounded-lg border border-slate-200 bg-white p-4 text-sm dark:border-slate-800 dark:bg-slate-900">`)
	b.WriteString(fmt.Sprintf(`<p><strong>%s :</strong> <span class="font-mono break-all">%s</span></p>`, Tr(langue, "advio.base"), html.EscapeString(base)))
	b.WriteString(fmt.Sprintf(`<p><strong>%s :</strong> <span class="font-mono break-all">%s</span></p>`, Tr(langue, "advio.filtre"), html.EscapeString(filtre)))
	if len(erreurs) == 0 {
		b.WriteString(`<p class="mt-2 text-emerald-600 dark:text-emerald-400">` + Tr(langue, "advio.source_valide") + `</p>`)
	} else {
		b.WriteString(`<ul class="mt-2 list-disc pl-5 text-rose-600 dark:text-rose-400">`)
		for _, e := range erreurs {
			b.WriteString(`<li>` + html.EscapeString(e) + `</li>`)
		}
		b.WriteString(`</ul>`)
	}
	b.WriteString(`</div>`)
	w.Write([]byte(b.String()))
}

// advioImportFragment renders a (limited) preview of the imported entries.
func (s *Server) advioImportFragment(w http.ResponseWriter, langue string, entrees []ad.EntreeLDAP) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	const maxAffiche = 50
	var b strings.Builder
	b.WriteString(`<div class="rounded-lg border border-slate-200 bg-white p-4 text-sm dark:border-slate-800 dark:bg-slate-900">`)
	b.WriteString(fmt.Sprintf(`<p class="font-semibold">%d %s</p>`, len(entrees), Tr(langue, "advio.entrees")))
	if len(entrees) == 0 {
		b.WriteString(`<p class="text-slate-500">` + Tr(langue, "advio.aucun") + `</p></div>`)
		w.Write([]byte(b.String()))
		return
	}
	b.WriteString(`<ul class="mt-2 space-y-1 font-mono text-xs">`)
	for i, e := range entrees {
		if i >= maxAffiche {
			b.WriteString(fmt.Sprintf(`<li class="text-slate-500">… (+%d)</li>`, len(entrees)-maxAffiche))
			break
		}
		b.WriteString(`<li>` + html.EscapeString(fmt.Sprintf("%v", e["dn"])) + `</li>`)
	}
	b.WriteString(`</ul></div>`)
	w.Write([]byte(b.String()))
}

// advioMappingFragment renders the automatic mapping of the GEP columns.
func (s *Server) advioMappingFragment(w http.ResponseWriter, langue string, mapping map[string]string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var b strings.Builder
	b.WriteString(`<div class="rounded-lg border border-slate-200 bg-white p-4 text-sm dark:border-slate-800 dark:bg-slate-900">`)
	b.WriteString(`<table class="w-full text-sm"><tbody>`)
	for _, col := range ad.ColonnesImportEduSync {
		b.WriteString(fmt.Sprintf(`<tr><td class="py-1 pr-4 text-slate-500">%s</td><td class="py-1 font-mono">%s</td></tr>`,
			html.EscapeString(col), html.EscapeString(mapping[col])))
	}
	b.WriteString(`</tbody></table></div>`)
	w.Write([]byte(b.String()))
}

// nouvelOperation registers a mass operation and returns its ID
// and a cancellable context. The server follows the progress through this ID.
func (s *Server) nouvelOperation(typeOp string) (string, context.Context) {
	return s.progress.NouvelID(typeOp)
}

// majProgression updates the progress of an operation. Returns false
// if the operation no longer exists or was cancelled.
func (s *Server) majProgression(id string, actuel int, message string) bool {
	return s.progress.MiseAJour(id, actuel, message)
}

// terminerOperation marks an operation as finished.
func (s *Server) terminerOperation(id string, succes bool, message, erreur string) {
	s.progress.Terminer(id, succes, message, erreur)
}

// ─── Rendering of the user simulation ─────────────────────────────────

func (s *Server) rendreSimulationUsers(w http.ResponseWriter, r *http.Request, sess *session, users []models.GeneratedUser) {
	lines := make([]SimulatedUserLine, len(users))
	valides, erreurs := 0, 0
	for i, u := range users {
		lines[i] = SimulatedUserLine{
			Prenom:        u.Source.Prenom,
			Nom:           u.Source.Nom,
			Identifiant:   u.Identifiant,
			Mail:          u.AdresseMail,
			MotDePasse:    u.MotDePasse,
			OUCible:       u.OUCible,
			Groupe:        u.Groupe,
			DoublonResolu: u.DoublonResolu,
			DoublonAD:     u.DoublonAD,
			Erreur:        u.Erreur,
		}
		if u.Erreur != "" {
			erreurs++
		} else {
			valides++
		}
	}

	d := s.donnees(r, Tr(s.langue(r), "users.simulate_titre"))
	d.Simulation = &SimulationResult{
		Lignes:  lines,
		Valides: valides,
		Erreurs: erreurs,
		Total:   len(lines),

		MissingOUs: missingClassOUs(users),
	}
	d.LDAPFallback = sess.LDAPFallback
	if err := r.ParseForm(); err == nil {
		d.ForcerMdp = r.FormValue("forcer_mdp")
	}
	s.rendre(w, http.StatusOK, "users_simulate.html", d)
}

// assurerGroupe creates the security group groupDN (CN=x,OU=...) when it does
// not exist yet. vus caches the groups already checked during one execution.
func assurerGroupe(ctx context.Context, pool *ad.Pool, groupDN string, vus map[string]bool) error {
	if vus[strings.ToLower(groupDN)] {
		return nil
	}
	if _, err := pool.GroupGet(ctx, groupDN); err == nil {
		vus[strings.ToLower(groupDN)] = true
		return nil
	} else if !ldap.IsErrorWithCode(err, ldap.LDAPResultNoSuchObject) && !strings.Contains(err.Error(), "not found") {
		return err
	}
	_, ou := config.CutDN(groupDN)
	cn := config.DNName(groupDN)
	if ou == "" || cn == "" {
		return fmt.Errorf("invalid group: %s", groupDN)
	}
	if _, err := pool.GroupCreate(ctx, ad.GroupCreateParams{
		CN: cn, SAMAccountName: cn, OU: ou, GroupType: "security",
	}); err != nil {
		return fmt.Errorf("creating the group %s: %w", groupDN, err)
	}
	vus[strings.ToLower(groupDN)] = true
	return nil
}
