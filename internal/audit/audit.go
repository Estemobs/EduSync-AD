// Package audit logs the EduSync-AD actions in SQLite.
//
// The schema is **identical** to that of the Python version
// (src/edusync_ad/core/audit.py): a journal.db file created by Python
// reopens in Go, and the other way round, without a migration.
//
// Append-only log: this package deliberately exposes no method to delete
// or update an entry. Any erasure goes through an export then a
// documented manual purge (traceability requirement,
// docs/ARCHITECTURE.md).
package audit

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure Go driver, without CGO

	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/estemobs/EduSync-AD/internal/models"
)

// Entry is a line of the log, SQLite identifier included.
// The fields of ActionLogEntry are directly reachable thanks to
// anonymous embedding: the JSON thus stays flat.
type Entry struct {
	ID int64 `json:"id"`
	models.ActionLogEntry
}

// Filter describes the criteria for reading the log.
// The From / To bounds are ISO 8601 strings compared
// lexicographically (valid for normalized timestamps).
type Filter struct {
	From       string
	To         string
	ActionType string
	Resultat   string
	Domaine    string
	Operateur  string
	SessionID  string
	Simulation *bool
	Recherche  string
	Limit      int
	Offset     int
}

// Log is an open connection to the action log.
type Log struct {
	db            *sql.DB
	sessionID     string
	currentUser   string
	currentDomain string
}

// NewSessionID generates a short session identifier (12 hexadecimal
// characters), equivalent to uuid4().hex[:12] on the Python side.
func NewSessionID() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "000000000000"
	}
	return hex.EncodeToString(b[:])
}

// DefaultPath returns the default path of the action log
// (~/.local/share/EduSyncAD/journal.db on Linux, equivalent on macOS/Windows).
func DefaultPath() (string, error) {
	dir, err := config.DataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "journal.db"), nil
}

// Open opens (and creates if needed) the log located at path.
// If path is empty, the default path is used.
func Open(path string) (*Log, error) {
	if path == "" {
		var err error
		if path, err = DefaultPath(); err != nil {
			return nil, err
		}
	}

	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		return nil, fmt.Errorf("audit: opening %s: %w", path, err)
	}
	// SQLite does not allow a pool of concurrent writes: a single
	// connection, as on the Python side (sqlite3.connect).
	db.SetMaxOpenConns(1)

	l := &Log{db: db, sessionID: NewSessionID()}
	if err := l.ensureSchema(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return l, nil
}

// SessionID returns the identifier of the current session.
func (l *Log) SessionID() string { return l.sessionID }

// SetContext sets the current operator and domain: they are
// filled in automatically in each entry whose fields are empty
// (same links as current_user / current_domain on the Python side).
func (l *Log) SetContext(utilisateur, domaine string) {
	l.currentUser = utilisateur
	l.currentDomain = domaine
}

// Record adds an entry to the log.
func (l *Log) Record(e models.ActionLogEntry) error {
	if e.SessionID == "" {
		e.SessionID = l.sessionID
	}
	if e.Utilisateur == "" {
		e.Utilisateur = l.currentUser
	}
	if e.Domaine == "" {
		e.Domaine = l.currentDomain
	}
	if e.Timestamp == "" {
		return fmt.Errorf("audit: missing timestamp for the action %q", e.ActionType)
	}

	_, err := l.db.Exec(`
		INSERT INTO actions
			(timestamp, action_type, compte, ou_source, ou_destination,
			 resultat, session_id, simulation, detail, utilisateur, domaine)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.Timestamp, e.ActionType, e.Compte, e.OUSource, e.OUDestination,
		e.Resultat, e.SessionID, boolToInt(e.Simulation), e.Detail, e.Utilisateur, e.Domaine,
	)
	if err != nil {
		return fmt.Errorf("audit: writing the action %q: %w", e.ActionType, err)
	}
	return nil
}

// List returns the entries matching the filter, from the newest to
// the oldest.
func (l *Log) List(f Filter) ([]Entry, error) {
	query := `
		SELECT id, timestamp, action_type, compte, ou_source, ou_destination,
		       resultat, session_id, simulation, detail, utilisateur, domaine
		FROM actions`
	var (
		conds []string
		args  []any
	)
	add := func(cond string, val any) {
		conds = append(conds, cond)
		args = append(args, val)
	}

	if f.From != "" {
		add("timestamp >= ?", f.From)
	}
	if f.To != "" {
		add("timestamp <= ?", f.To)
	}
	if f.ActionType != "" {
		add("action_type = ?", f.ActionType)
	}
	if f.Resultat != "" {
		add("resultat = ?", f.Resultat)
	}
	if f.Domaine != "" {
		add("domaine = ?", f.Domaine)
	}
	if f.Operateur != "" {
		add("utilisateur = ?", f.Operateur)
	}
	if f.SessionID != "" {
		add("session_id = ?", f.SessionID)
	}
	if f.Simulation != nil {
		add("simulation = ?", boolToInt(*f.Simulation))
	}
	if f.Recherche != "" {
		like := "%" + f.Recherche + "%"
		conds = append(conds, "(compte LIKE ? OR detail LIKE ?)")
		args = append(args, like, like)
	}

	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	query += " ORDER BY id DESC"

	limit := f.Limit
	if limit <= 0 || limit > 10000 {
		limit = 1000
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	query += fmt.Sprintf(" LIMIT %d OFFSET %d", limit, offset)

	rows, err := l.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("audit: reading the log: %w", err)
	}
	defer rows.Close()

	var out []Entry
	for rows.Next() {
		var (
			e           Entry
			simulation  int
			detail      sql.NullString
			ouSource    sql.NullString
			ouDest      sql.NullString
			utilisateur sql.NullString
			domaine     sql.NullString
		)
		if err := rows.Scan(
			&e.ID, &e.Timestamp, &e.ActionType, &e.Compte, &ouSource, &ouDest,
			&e.Resultat, &e.SessionID, &simulation, &detail, &utilisateur, &domaine,
		); err != nil {
			return nil, fmt.Errorf("audit: reading an entry: %w", err)
		}
		e.OUSource = ouSource.String
		e.OUDestination = ouDest.String
		e.Detail = detail.String
		e.Utilisateur = utilisateur.String
		e.Domaine = domaine.String
		e.Simulation = simulation != 0
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("audit: iterating over the log: %w", err)
	}
	return out, nil
}

// Count returns the total number of entries.
func (l *Log) Count() (int, error) {
	var n int
	if err := l.db.QueryRow(`SELECT COUNT(*) FROM actions`).Scan(&n); err != nil {
		return 0, fmt.Errorf("audit: counting: %w", err)
	}
	return n, nil
}

// Domains returns the sorted list of the domains present in the log
// (M25: multi-site selection). Entries without a domain are ignored.
func (l *Log) Domains() ([]string, error) {
	return l.distinct("domaine")
}

// Operators returns the sorted list of the operators present in the log
// (M26: log per operator).
func (l *Log) Operators() ([]string, error) {
	return l.distinct("utilisateur")
}

// distinct returns the distinct non-empty values of a column, sorted.
func (l *Log) distinct(colonne string) ([]string, error) {
	// The column comes from an internal literal: no injection possible.
	lignes, err := l.db.Query(`SELECT DISTINCT ` + colonne + ` FROM actions
		WHERE ` + colonne + ` IS NOT NULL AND ` + colonne + ` != '' ORDER BY ` + colonne)
	if err != nil {
		return nil, fmt.Errorf("audit: reading %s: %w", colonne, err)
	}
	defer func() { _ = lignes.Close() }()
	var valeurs []string
	for lignes.Next() {
		var valeur string
		if err := lignes.Scan(&valeur); err != nil {
			return nil, fmt.Errorf("audit: reading a value of %s: %w", colonne, err)
		}
		valeurs = append(valeurs, valeur)
	}
	return valeurs, lignes.Err()
}

// Close closes the database.
func (l *Log) Close() error {
	if l.db == nil {
		return nil
	}
	return l.db.Close()
}

// PendingDeletion describes a planned deletion (archiving of a departure).
type PendingDeletion struct {
	ID             int64
	UserDN         string
	SAMAccountName string
	NomComplet     string
	MovedAt        string
	SessionID      string
	DelaiJours     int
}

// PurgeAvant returns the cutoff date (ISO 8601) from which the planned
// deletions can be purged.
func PurgeAvant(delaiJours int) string {
	return time.Now().UTC().AddDate(0, 0, -delaiJours).Format(time.RFC3339)
}

// DueAt returns the date from which the account can be deleted. Lines written
// by the first 1.x versions have no delay: defaultDays applies to them.
func (p PendingDeletion) DueAt(defaultDays int) (time.Time, error) {
	moved, err := time.Parse(time.RFC3339, p.MovedAt)
	if err != nil {
		return time.Time{}, fmt.Errorf("audit: date of the planned deletion of %s: %w", p.SAMAccountName, err)
	}
	days := p.DelaiJours
	if days <= 0 {
		days = defaultDays
	}
	return moved.AddDate(0, 0, days), nil
}

// RecordPendingDeletion records a planned deletion. An account archived again
// starts a new delay.
func (l *Log) RecordPendingDeletion(userDN, samAccountName, nomComplet, sessionID string, delaiJours int) error {
	_, err := l.db.Exec(`
		INSERT OR REPLACE INTO pending_deletions
			(user_dn, sam_account_name, nom_complet, moved_at, session_id, delai_jours)
		VALUES (?, ?, ?, ?, ?, ?)`,
		userDN, samAccountName, nomComplet, time.Now().UTC().Format(time.RFC3339), sessionID, delaiJours,
	)
	if err != nil {
		return fmt.Errorf("audit: recording the planned deletion %s: %w", samAccountName, err)
	}
	return nil
}

// ListPendingDeletions returns all the planned deletions still pending.
func (l *Log) ListPendingDeletions() ([]PendingDeletion, error) {
	rows, err := l.db.Query(`
		SELECT id, user_dn, sam_account_name, COALESCE(nom_complet, ''), moved_at, session_id, COALESCE(delai_jours, 0)
		FROM pending_deletions
		ORDER BY moved_at`)
	if err != nil {
		return nil, fmt.Errorf("audit: reading the planned deletions: %w", err)
	}
	defer rows.Close()

	var out []PendingDeletion
	for rows.Next() {
		var p PendingDeletion
		if err := rows.Scan(&p.ID, &p.UserDN, &p.SAMAccountName, &p.NomComplet, &p.MovedAt, &p.SessionID, &p.DelaiJours); err != nil {
			return nil, fmt.Errorf("audit: reading a planned deletion: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// RemovePendingDeletion takes an account out of the planned deletions. The
// action log itself stays append-only.
func (l *Log) RemovePendingDeletion(id int64) error {
	if _, err := l.db.Exec(`DELETE FROM pending_deletions WHERE id = ?`, id); err != nil {
		return fmt.Errorf("audit: removing the planned deletion %d: %w", id, err)
	}
	return nil
}

// PurgeExpiredDeletions removes the planned deletions whose delay has expired.
// Returns the number of purged lines.
func (l *Log) PurgeExpiredDeletions(delaiJours int) (int64, error) {
	butoir := PurgeAvant(delaiJours)
	res, err := l.db.Exec(`
		DELETE FROM pending_deletions
		WHERE moved_at <= ?`, butoir)
	if err != nil {
		return 0, fmt.Errorf("audit: purging the expired deletions: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// ensureSchema creates the tables if needed and applies the same ALTER TABLE
// upgrades as the Python version (columns utilisateur, domaine,
// delai_jours added afterwards to the original schema).
func (l *Log) ensureSchema() error {
	if _, err := l.db.Exec(`
		CREATE TABLE IF NOT EXISTS actions (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			timestamp TEXT NOT NULL,
			action_type TEXT NOT NULL,
			compte TEXT NOT NULL,
			ou_source TEXT,
			ou_destination TEXT,
			resultat TEXT NOT NULL,
			session_id TEXT NOT NULL,
			simulation INTEGER NOT NULL,
			detail TEXT
		)`); err != nil {
		return fmt.Errorf("audit: creating the actions table: %w", err)
	}

	existing, err := l.columns("actions")
	if err != nil {
		return err
	}
	for _, col := range []string{"utilisateur", "domaine"} {
		if !existing[col] {
			if _, err := l.db.Exec("ALTER TABLE actions ADD COLUMN " + col + " TEXT"); err != nil {
				return fmt.Errorf("audit: adding the column %s: %w", col, err)
			}
		}
	}

	if _, err := l.db.Exec(`
		CREATE TABLE IF NOT EXISTS pending_deletions (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_dn TEXT NOT NULL UNIQUE,
			sam_account_name TEXT NOT NULL,
			nom_complet TEXT,
			moved_at TEXT NOT NULL,
			session_id TEXT NOT NULL
		)`); err != nil {
		return fmt.Errorf("audit: creating the pending_deletions table: %w", err)
	}

	pending, err := l.columns("pending_deletions")
	if err != nil {
		return err
	}
	if !pending["delai_jours"] {
		if _, err := l.db.Exec(`ALTER TABLE pending_deletions ADD COLUMN delai_jours INTEGER`); err != nil {
			return fmt.Errorf("audit: adding the column delai_jours: %w", err)
		}
	}
	return nil
}

func (l *Log) columns(table string) (map[string]bool, error) {
	rows, err := l.db.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		return nil, fmt.Errorf("audit: reading the schema of %s: %w", table, err)
	}
	defer rows.Close()

	out := map[string]bool{}
	for rows.Next() {
		var (
			cid        int
			name       string
			typeName   string
			notNull    int
			defaultVal sql.NullString
			primaryKey int
		)
		// columns: cid, name, type, notnull, dflt_value, pk
		if err := rows.Scan(&cid, &name, &typeName, &notNull, &defaultVal, &primaryKey); err != nil {
			return nil, fmt.Errorf("audit: reading the schema: %w", err)
		}
		out[name] = true
	}
	return out, rows.Err()
}

// dsn builds the connection string of the modernc.org/sqlite driver.
func dsn(path string) string {
	// Separate the characters that would upset the parsing of the URI.
	safe := strings.ReplaceAll(path, "?", "%3F")
	safe = strings.ReplaceAll(safe, "#", "%23")
	// The wait timeout avoids "database is locked" during crossed accesses
	// with the Python application still open.
	return "file:" + safe + "?_pragma=busy_timeout(5000)"
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
