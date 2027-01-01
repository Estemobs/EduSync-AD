// Package ad: local AD cache in SQLite (T2).
//
// The cache uses the **same** schema as the Python version
// (src/edusync_ad/core/ad/cache.py): an `ad_cache.sqlite` file created by
// Python opens in Go, and the other way round, without migration. It gives an
// instant explorer on large domains (>5k objects).
//
// Full synchronisation (OUs → groups → users) or incremental, through
// `uSNChanged` since the last recorded USN. The TTL (5 min by default) is
// the fallback when `uSNChanged` cannot be used. Deletions are not
// detected by the incremental synchronisation: it relies on the full
// synchronisation (documented limit, as in Python).
package ad

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-ldap/ldap/v3"
	_ "modernc.org/sqlite" // pure Go driver, without CGO

	"github.com/estemobs/EduSync-AD/internal/config"
)

const (
	// NomFichierCache is the name of the SQLite file of the AD cache.
	NomFichierCache = "ad_cache.sqlite"
	// CacheTTLDefaut is the default lifetime of the cache (5 min).
	CacheTTLDefaut = 5 * time.Minute
	// CacheIntervallePollDefaut is the interval between uSNChanged checks.
	CacheIntervallePollDefaut = 30 * time.Second
)

// CacheStats sums up the state of the cache. The JSON names match the fields of
// the Python dataclass CacheStats (same output).
type CacheStats struct {
	OUsCount       int     `json:"ous_count"`
	GroupsCount    int     `json:"groups_count"`
	UsersCount     int     `json:"users_count"`
	LastSync       float64 `json:"last_sync"`
	LastUSNChanged int64   `json:"last_usn_changed"`
	SyncDurationMs int     `json:"sync_duration_ms"`
}

// CacheOU is a cached organisational unit.
type CacheOU struct {
	DN         string `json:"dn"`
	Name       string `json:"name"`
	ParentDN   string `json:"parent_dn,omitempty"`
	Depth      int    `json:"depth"`
	USNChanged int64  `json:"usn_changed,omitempty"`
}

// CacheGroup is a cached group.
type CacheGroup struct {
	DN          string `json:"dn"`
	CN          string `json:"cn"`
	OUDN        string `json:"ou_dn,omitempty"`
	GroupType   int    `json:"group_type,omitempty"`
	MemberCount int    `json:"member_count"`
	USNChanged  int64  `json:"usn_changed,omitempty"`
}

// CacheUser is a cached user.
type CacheUser struct {
	DN          string `json:"dn"`
	SAM         string `json:"sam"`
	CN          string `json:"cn"`
	GivenName   string `json:"given_name,omitempty"`
	SN          string `json:"sn,omitempty"`
	DisplayName string `json:"display_name,omitempty"`
	Mail        string `json:"mail,omitempty"`
	OUDN        string `json:"ou_dn,omitempty"`
	UAC         int    `json:"user_account_control"`
	USNChanged  int64  `json:"usn_changed,omitempty"`
	Desactive   bool   `json:"disabled"`
}

// EnfantOU describes a direct child of an OU (sub-OU, group or user).
type EnfantOU struct {
	DN        string `json:"dn"`
	CN        string `json:"cn"`
	Kind      string `json:"kind"` // "ou" | "group" | "user"
	SAM       string `json:"sam,omitempty"`
	Desactive bool   `json:"disabled,omitempty"`
}

// ADCache is a local SQLite cache of the AD objects (OUs, groups, users).
type ADCache struct {
	mu     sync.Mutex
	db     *sql.DB
	chemin string
	ttl    time.Duration
	stats  CacheStats
}

// CheminCacheParDefaut returns the default path of the cache, shared with
// Python (~/.config/EduSyncAD/ad_cache.sqlite on Linux).
func CheminCacheParDefaut() (string, error) {
	dir, err := config.ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, NomFichierCache), nil
}

// NewADCache opens (and creates) the cache at "chemin". An empty path means
// the default path. A TTL that is not positive means CacheTTLDefaut.
func NewADCache(chemin string, ttl time.Duration) (*ADCache, error) {
	if chemin == "" {
		var err error
		if chemin, err = CheminCacheParDefaut(); err != nil {
			return nil, err
		}
	}
	if ttl <= 0 {
		ttl = CacheTTLDefaut
	}

	db, err := sql.Open("sqlite", dsnCache(chemin))
	if err != nil {
		return nil, fmt.Errorf("ad: ouverture du cache %s: %w", chemin, err)
	}
	// SQLite does not allow a pool of concurrent writers: one connection.
	db.SetMaxOpenConns(1)

	c := &ADCache{db: db, chemin: chemin, ttl: ttl}
	if err := c.initialiser(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return c, nil
}

// initialiser applies the pragmas, creates the schema and reloads the state.
func (c *ADCache) initialiser() error {
	for _, pragma := range []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA synchronous=NORMAL",
		"PRAGMA cache_size=-32768", // ~32 Mo
	} {
		if _, err := c.db.Exec(pragma); err != nil {
			return fmt.Errorf("ad: pragma %q: %w", pragma, err)
		}
	}
	if err := c.creerSchema(); err != nil {
		return err
	}
	return c.chargerEtat()
}

// creerSchema creates the tables and indexes (same schema as Python).
func (c *ADCache) creerSchema() error {
	instructions := []string{
		`CREATE TABLE IF NOT EXISTS ous (
			dn TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			parent_dn TEXT,
			depth INTEGER DEFAULT 0,
			usn_changed INTEGER DEFAULT 0,
			updated_at REAL DEFAULT (strftime('%s', 'now'))
		)`,
		`CREATE TABLE IF NOT EXISTS groups (
			dn TEXT PRIMARY KEY,
			cn TEXT NOT NULL,
			ou_dn TEXT,
			group_type INTEGER,
			member_count INTEGER DEFAULT 0,
			usn_changed INTEGER DEFAULT 0,
			updated_at REAL DEFAULT (strftime('%s', 'now')),
			FOREIGN KEY (ou_dn) REFERENCES ous(dn)
		)`,
		`CREATE TABLE IF NOT EXISTS users (
			dn TEXT PRIMARY KEY,
			sam TEXT NOT NULL,
			cn TEXT NOT NULL,
			given_name TEXT,
			sn TEXT,
			display_name TEXT,
			mail TEXT,
			ou_dn TEXT,
			user_account_control INTEGER DEFAULT 512,
			enabled INTEGER GENERATED ALWAYS AS ((user_account_control & 2) = 0) STORED,
			usn_changed INTEGER DEFAULT 0,
			updated_at REAL DEFAULT (strftime('%s', 'now')),
			FOREIGN KEY (ou_dn) REFERENCES ous(dn)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_ous_parent ON ous(parent_dn)`,
		`CREATE INDEX IF NOT EXISTS idx_groups_ou ON groups(ou_dn)`,
		`CREATE INDEX IF NOT EXISTS idx_users_ou ON users(ou_dn)`,
		`CREATE INDEX IF NOT EXISTS idx_users_sam ON users(sam)`,
		`CREATE INDEX IF NOT EXISTS idx_users_cn ON users(cn)`,
		`CREATE TABLE IF NOT EXISTS meta (
			key TEXT PRIMARY KEY,
			value TEXT
		)`,
	}
	for _, instruction := range instructions {
		if _, err := c.db.Exec(instruction); err != nil {
			return fmt.Errorf("ad: création du schéma cache: %w", err)
		}
	}
	return nil
}

// chargerEtat reads the counters and the metadata again from the database.
func (c *ADCache) chargerEtat() error {
	c.stats.OUsCount = c.compter("ous")
	c.stats.GroupsCount = c.compter("groups")
	c.stats.UsersCount = c.compter("users")

	// The database is the reference: reset before reading.
	c.stats.LastSync = 0
	c.stats.LastUSNChanged = 0

	if v, ok := c.lireMeta("last_sync"); ok {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			c.stats.LastSync = f
		}
	}
	if v, ok := c.lireMeta("last_usn_changed"); ok {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			c.stats.LastUSNChanged = n
		}
	}
	return nil
}

// compter returns the number of rows of a known table.
func (c *ADCache) compter(table string) int {
	var n int
	// Table controlled by the caller (internal constants only).
	if err := c.db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil {
		return 0
	}
	return n
}

// lireMeta reads a metadata value.
func (c *ADCache) lireMeta(cle string) (string, bool) {
	var valeur string
	err := c.db.QueryRow("SELECT value FROM meta WHERE key = ?", cle).Scan(&valeur)
	if err != nil {
		return "", false
	}
	return valeur, true
}

// sauverMeta writes (or replaces) a metadata value.
func (c *ADCache) sauverMeta(cle, valeur string) error {
	_, err := c.db.Exec("INSERT OR REPLACE INTO meta (key, value) VALUES (?, ?)", cle, valeur)
	return err
}

// Chemin returns the path of the cache file.
func (c *ADCache) Chemin() string { return c.chemin }

// TTL returns the configured lifetime.
func (c *ADCache) TTL() time.Duration { return c.ttl }

// Stats returns a copy of the current statistics.
func (c *ADCache) Stats() CacheStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stats
}

// IsStale tells whether the cache is out of date (never synchronised or TTL over).
func (c *ADCache) IsStale() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stats.LastSync <= 0 {
		return true
	}
	return time.Since(time.Unix(0, int64(c.stats.LastSync*float64(time.Second)))) > c.ttl
}

// Close closes the SQLite connection.
func (c *ADCache) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.db == nil {
		return nil
	}
	err := c.db.Close()
	c.db = nil
	return err
}

// Sync synchronises the cache from the directory. "full" forces a full
// synchronisation; otherwise an incremental one through uSNChanged is
// tried (automatic fallback to the full one on the first call).
func (c *ADCache) Sync(ctx context.Context, p *Pool, full bool) (CacheStats, error) {
	debut := time.Now()
	base := p.BaseDN()

	depuis := c.stats.LastUSNChanged
	if full || depuis <= 0 {
		if err := c.syncComplet(ctx, p, base); err != nil {
			return c.stats, err
		}
	} else {
		if err := c.syncIncremental(ctx, p, base, depuis); err != nil {
			return c.stats, err
		}
	}

	c.stats.LastSync = float64(time.Now().UnixNano()) / float64(time.Second)
	c.stats.SyncDurationMs = int(time.Since(debut).Milliseconds())
	if err := c.sauverMeta("last_sync", strconv.FormatFloat(c.stats.LastSync, 'f', -1, 64)); err != nil {
		return c.stats, fmt.Errorf("ad: écriture last_sync: %w", err)
	}
	if err := c.sauverMeta("last_usn_changed", strconv.FormatInt(c.stats.LastUSNChanged, 10)); err != nil {
		return c.stats, fmt.Errorf("ad: écriture last_usn_changed: %w", err)
	}
	return c.stats, nil
}

// syncComplet replaces the whole content of the cache.
func (c *ADCache) syncComplet(ctx context.Context, p *Pool, base string) error {
	ous, err := p.listerOUsAD(ctx, base, 0)
	if err != nil {
		return err
	}
	groupes, err := p.listerGroupesAD(ctx, base, 0)
	if err != nil {
		return err
	}
	utilisateurs, err := p.listerUtilisateursAD(ctx, base, 0)
	if err != nil {
		return err
	}

	if err := c.remplacerOUs(ous); err != nil {
		return err
	}
	if err := c.remplacerGroupes(groupes); err != nil {
		return err
	}
	if err := c.remplacerUtilisateurs(utilisateurs); err != nil {
		return err
	}

	c.stats.OUsCount = len(ous)
	c.stats.GroupsCount = len(groupes)
	c.stats.UsersCount = len(utilisateurs)
	c.stats.LastUSNChanged = maxUSNCache(ous, groupes, utilisateurs)
	return nil
}

// syncIncremental applies the objects changed since the last known USN.
func (c *ADCache) syncIncremental(ctx context.Context, p *Pool, base string, depuis int64) error {
	ous, err := p.listerOUsAD(ctx, base, depuis)
	if err != nil {
		return err
	}
	groupes, err := p.listerGroupesAD(ctx, base, depuis)
	if err != nil {
		return err
	}
	utilisateurs, err := p.listerUtilisateursAD(ctx, base, depuis)
	if err != nil {
		return err
	}

	if err := c.upsertOUs(ous); err != nil {
		return err
	}
	if err := c.upsertGroupes(groupes); err != nil {
		return err
	}
	if err := c.upsertUtilisateurs(utilisateurs); err != nil {
		return err
	}

	// Moves and deletions do not show up in the delta (the children of a moved
	// OU keep their USN): any difference in the list of DNs needs a full sync.
	identique, err := c.memesDN(ctx, p, base)
	if err != nil {
		return err
	}
	if !identique {
		return c.syncComplet(ctx, p, base)
	}

	if max := maxUSNCache(ous, groupes, utilisateurs); max > c.stats.LastUSNChanged {
		c.stats.LastUSNChanged = max
	}
	c.stats.OUsCount = c.compter("ous")
	c.stats.GroupsCount = c.compter("groups")
	c.stats.UsersCount = c.compter("users")
	return nil
}

// memesDN reports whether the cache holds exactly the DNs of the directory.
func (c *ADCache) memesDN(ctx context.Context, p *Pool, base string) (bool, error) {
	entrees, err := p.listerEntrees(ctx, base,
		"(|(objectClass=organizationalUnit)(objectClass=group)(&(objectClass=user)(objectCategory=person)))", []string{"1.1"})
	if err != nil {
		return false, err
	}
	annuaire := make(map[string]bool, len(entrees))
	for _, e := range entrees {
		annuaire[e.DN] = true
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	rows, err := c.db.Query("SELECT dn FROM ous UNION ALL SELECT dn FROM groups UNION ALL SELECT dn FROM users")
	if err != nil {
		return false, fmt.Errorf("ad: lecture des DN du cache: %w", err)
	}
	defer rows.Close()
	enCache := 0
	for rows.Next() {
		var dn string
		if err := rows.Scan(&dn); err != nil {
			return false, fmt.Errorf("ad: lecture des DN du cache: %w", err)
		}
		if !annuaire[dn] {
			return false, nil
		}
		enCache++
	}
	return enCache == len(annuaire), rows.Err()
}

// maxUSNCache returns the highest uSNChanged of all the given objects.
func maxUSNCache(ous []CacheOU, groupes []CacheGroup, utilisateurs []CacheUser) int64 {
	var max int64
	for _, o := range ous {
		if o.USNChanged > max {
			max = o.USNChanged
		}
	}
	for _, g := range groupes {
		if g.USNChanged > max {
			max = g.USNChanged
		}
	}
	for _, u := range utilisateurs {
		if u.USNChanged > max {
			max = u.USNChanged
		}
	}
	return max
}

// dsnCache builds the connection string of the modernc.org/sqlite driver.
// The foreign keys are not enabled: as in Python, the schema declares them
// but the insertion stays tolerant (free synchronisation order).
func dsnCache(chemin string) string {
	safe := strings.ReplaceAll(chemin, "?", "%3F")
	safe = strings.ReplaceAll(safe, "#", "%23")
	return "file:" + safe + "?_pragma=busy_timeout(5000)"
}

// ─── Writing ──────────────────────────────────────────────────────────────

// remplacerOUs empties the table then inserts the given OUs.
func (c *ADCache) remplacerOUs(ous []CacheOU) error {
	tx, err := c.db.Begin()
	if err != nil {
		return fmt.Errorf("ad: transaction OUs: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec("DELETE FROM ous"); err != nil {
		return fmt.Errorf("ad: purge OUs: %w", err)
	}
	for _, o := range ous {
		if _, err := tx.Exec(`INSERT INTO ous (dn, name, parent_dn, depth, usn_changed) VALUES (?, ?, ?, ?, ?)`,
			o.DN, o.Name, o.ParentDN, o.Depth, o.USNChanged); err != nil {
			return fmt.Errorf("ad: insertion OU %s: %w", o.DN, err)
		}
	}
	return tx.Commit()
}

// remplacerGroupes empties the table then inserts the given groups.
func (c *ADCache) remplacerGroupes(groupes []CacheGroup) error {
	tx, err := c.db.Begin()
	if err != nil {
		return fmt.Errorf("ad: transaction groupes: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec("DELETE FROM groups"); err != nil {
		return fmt.Errorf("ad: purge groupes: %w", err)
	}
	for _, g := range groupes {
		if _, err := tx.Exec(`INSERT INTO groups (dn, cn, ou_dn, group_type, member_count, usn_changed) VALUES (?, ?, ?, ?, ?, ?)`,
			g.DN, g.CN, g.OUDN, g.GroupType, g.MemberCount, g.USNChanged); err != nil {
			return fmt.Errorf("ad: insertion groupe %s: %w", g.DN, err)
		}
	}
	return tx.Commit()
}

// remplacerUtilisateurs empties the table then inserts the given users.
func (c *ADCache) remplacerUtilisateurs(utilisateurs []CacheUser) error {
	tx, err := c.db.Begin()
	if err != nil {
		return fmt.Errorf("ad: transaction utilisateurs: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec("DELETE FROM users"); err != nil {
		return fmt.Errorf("ad: purge utilisateurs: %w", err)
	}
	for _, u := range utilisateurs {
		if _, err := tx.Exec(`INSERT INTO users (dn, sam, cn, given_name, sn, display_name, mail, ou_dn, user_account_control, usn_changed)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			u.DN, u.SAM, u.CN, u.GivenName, u.SN, u.DisplayName, u.Mail, u.OUDN, u.UAC, u.USNChanged); err != nil {
			return fmt.Errorf("ad: insertion utilisateur %s: %w", u.DN, err)
		}
	}
	return tx.Commit()
}

// upsertOUs inserts or updates the given OUs.
func (c *ADCache) upsertOUs(ous []CacheOU) error {
	tx, err := c.db.Begin()
	if err != nil {
		return fmt.Errorf("ad: transaction OUs: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, o := range ous {
		if _, err := tx.Exec(`INSERT INTO ous (dn, name, parent_dn, depth, usn_changed) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT(dn) DO UPDATE SET name=excluded.name, parent_dn=excluded.parent_dn, depth=excluded.depth, usn_changed=excluded.usn_changed`,
			o.DN, o.Name, o.ParentDN, o.Depth, o.USNChanged); err != nil {
			return fmt.Errorf("ad: mise à jour OU %s: %w", o.DN, err)
		}
	}
	return tx.Commit()
}

// upsertGroupes inserts or updates the given groups.
func (c *ADCache) upsertGroupes(groupes []CacheGroup) error {
	tx, err := c.db.Begin()
	if err != nil {
		return fmt.Errorf("ad: transaction groupes: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, g := range groupes {
		if _, err := tx.Exec(`INSERT INTO groups (dn, cn, ou_dn, group_type, member_count, usn_changed) VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT(dn) DO UPDATE SET cn=excluded.cn, ou_dn=excluded.ou_dn, group_type=excluded.group_type, member_count=excluded.member_count, usn_changed=excluded.usn_changed`,
			g.DN, g.CN, g.OUDN, g.GroupType, g.MemberCount, g.USNChanged); err != nil {
			return fmt.Errorf("ad: mise à jour groupe %s: %w", g.DN, err)
		}
	}
	return tx.Commit()
}

// upsertUtilisateurs inserts or updates the given users.
func (c *ADCache) upsertUtilisateurs(utilisateurs []CacheUser) error {
	tx, err := c.db.Begin()
	if err != nil {
		return fmt.Errorf("ad: transaction utilisateurs: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, u := range utilisateurs {
		if _, err := tx.Exec(`INSERT INTO users (dn, sam, cn, given_name, sn, display_name, mail, ou_dn, user_account_control, usn_changed)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(dn) DO UPDATE SET sam=excluded.sam, cn=excluded.cn, given_name=excluded.given_name, sn=excluded.sn,
				display_name=excluded.display_name, mail=excluded.mail, ou_dn=excluded.ou_dn,
				user_account_control=excluded.user_account_control, usn_changed=excluded.usn_changed`,
			u.DN, u.SAM, u.CN, u.GivenName, u.SN, u.DisplayName, u.Mail, u.OUDN, u.UAC, u.USNChanged); err != nil {
			return fmt.Errorf("ad: mise à jour utilisateur %s: %w", u.DN, err)
		}
	}
	return tx.Commit()
}

// ─── Lecture ──────────────────────────────────────────────────────────────

// colonnesUtilisateur is the ordered list of the columns read for a user
// (nullable columns are turned into an empty string, like the None of the
// Python version).
const colonnesUtilisateur = `dn, sam, cn, COALESCE(given_name,''), COALESCE(sn,''), COALESCE(display_name,''), COALESCE(mail,''), COALESCE(ou_dn,''), user_account_control, usn_changed`

// GetOUs returns the OUs (filtered by parent if given).
func (c *ADCache) GetOUs(parentDN string) ([]CacheOU, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	var rows *sql.Rows
	var err error
	if parentDN != "" {
		rows, err = c.db.Query("SELECT dn, name, COALESCE(parent_dn,''), depth, usn_changed FROM ous WHERE parent_dn = ? COLLATE NOCASE ORDER BY name", parentDN)
	} else {
		rows, err = c.db.Query("SELECT dn, name, COALESCE(parent_dn,''), depth, usn_changed FROM ous ORDER BY depth, name")
	}
	if err != nil {
		return nil, fmt.Errorf("ad: lecture OUs: %w", err)
	}
	defer rows.Close()

	var resultat []CacheOU
	for rows.Next() {
		var o CacheOU
		if err := rows.Scan(&o.DN, &o.Name, &o.ParentDN, &o.Depth, &o.USNChanged); err != nil {
			return nil, fmt.Errorf("ad: lecture OUs: %w", err)
		}
		resultat = append(resultat, o)
	}
	return resultat, rows.Err()
}

// GetGroups returns the groups (filtered by OU if given).
func (c *ADCache) GetGroups(ouDN string) ([]CacheGroup, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	var rows *sql.Rows
	var err error
	if ouDN != "" {
		rows, err = c.db.Query("SELECT dn, cn, COALESCE(ou_dn,''), COALESCE(group_type,0), member_count, usn_changed FROM groups WHERE ou_dn = ? COLLATE NOCASE ORDER BY cn", ouDN)
	} else {
		rows, err = c.db.Query("SELECT dn, cn, COALESCE(ou_dn,''), COALESCE(group_type,0), member_count, usn_changed FROM groups ORDER BY cn")
	}
	if err != nil {
		return nil, fmt.Errorf("ad: lecture groupes: %w", err)
	}
	defer rows.Close()

	var resultat []CacheGroup
	for rows.Next() {
		var g CacheGroup
		if err := rows.Scan(&g.DN, &g.CN, &g.OUDN, &g.GroupType, &g.MemberCount, &g.USNChanged); err != nil {
			return nil, fmt.Errorf("ad: lecture groupes: %w", err)
		}
		resultat = append(resultat, g)
	}
	return resultat, rows.Err()
}

// GetUsersInOU returns the users of an OU.
func (c *ADCache) GetUsersInOU(ouDN string) ([]CacheUser, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	rows, err := c.db.Query(
		"SELECT "+colonnesUtilisateur+" FROM users WHERE ou_dn = ? COLLATE NOCASE ORDER BY cn",
		ouDN)
	if err != nil {
		return nil, fmt.Errorf("ad: lecture utilisateurs: %w", err)
	}
	defer rows.Close()
	return scannerUtilisateurs(rows)
}

// SearchUsers searches users by SAM or CN (LIKE).
func (c *ADCache) SearchUsers(query string, limit int) ([]CacheUser, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if limit <= 0 {
		limit = 100
	}

	motif := "%" + query + "%"
	rows, err := c.db.Query(
		`SELECT `+colonnesUtilisateur+`
		 FROM users WHERE sam LIKE ? OR cn LIKE ? ORDER BY cn LIMIT ?`,
		motif, motif, limit)
	if err != nil {
		return nil, fmt.Errorf("ad: recherche utilisateurs: %w", err)
	}
	defer rows.Close()
	return scannerUtilisateurs(rows)
}

// scannerUtilisateurs reads a set of user rows.
func scannerUtilisateurs(rows *sql.Rows) ([]CacheUser, error) {
	var resultat []CacheUser
	for rows.Next() {
		var u CacheUser
		if err := rows.Scan(&u.DN, &u.SAM, &u.CN, &u.GivenName, &u.SN, &u.DisplayName, &u.Mail, &u.OUDN, &u.UAC, &u.USNChanged); err != nil {
			return nil, fmt.Errorf("ad: lecture utilisateur: %w", err)
		}
		u.Desactive = u.UAC&2 != 0
		resultat = append(resultat, u)
	}
	return resultat, rows.Err()
}

// SearchOUs searches OUs by name.
func (c *ADCache) SearchOUs(query string, limit int) ([]CacheOU, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if limit <= 0 {
		limit = 50
	}

	rows, err := c.db.Query(
		"SELECT dn, name, COALESCE(parent_dn,''), depth, usn_changed FROM ous WHERE name LIKE ? ORDER BY depth, name LIMIT ?",
		"%"+query+"%", limit)
	if err != nil {
		return nil, fmt.Errorf("ad: recherche OUs: %w", err)
	}
	defer rows.Close()

	var resultat []CacheOU
	for rows.Next() {
		var o CacheOU
		if err := rows.Scan(&o.DN, &o.Name, &o.ParentDN, &o.Depth, &o.USNChanged); err != nil {
			return nil, fmt.Errorf("ad: recherche OUs: %w", err)
		}
		resultat = append(resultat, o)
	}
	return resultat, rows.Err()
}

// GetOUChildren returns the direct children of an OU (OUs, groups, users).
func (c *ADCache) GetOUChildren(ouDN string) ([]EnfantOU, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	var resultat []EnfantOU

	ous, err := c.db.Query("SELECT dn, name FROM ous WHERE parent_dn = ? COLLATE NOCASE ORDER BY name", ouDN)
	if err != nil {
		return nil, fmt.Errorf("ad: lecture enfants OUs: %w", err)
	}
	for ous.Next() {
		var dn, nom string
		if err := ous.Scan(&dn, &nom); err != nil {
			ous.Close()
			return nil, err
		}
		resultat = append(resultat, EnfantOU{DN: dn, CN: nom, Kind: "ou"})
	}
	ous.Close()

	groupes, err := c.db.Query("SELECT dn, cn FROM groups WHERE ou_dn = ? COLLATE NOCASE ORDER BY cn", ouDN)
	if err != nil {
		return nil, fmt.Errorf("ad: lecture enfants groupes: %w", err)
	}
	for groupes.Next() {
		var dn, cn string
		if err := groupes.Scan(&dn, &cn); err != nil {
			groupes.Close()
			return nil, err
		}
		resultat = append(resultat, EnfantOU{DN: dn, CN: cn, Kind: "group"})
	}
	groupes.Close()

	utilisateurs, err := c.db.Query("SELECT dn, sam, cn, user_account_control FROM users WHERE ou_dn = ? COLLATE NOCASE ORDER BY cn", ouDN)
	if err != nil {
		return nil, fmt.Errorf("ad: lecture enfants utilisateurs: %w", err)
	}
	for utilisateurs.Next() {
		var dn, sam, cn string
		var uac int
		if err := utilisateurs.Scan(&dn, &sam, &cn, &uac); err != nil {
			utilisateurs.Close()
			return nil, err
		}
		resultat = append(resultat, EnfantOU{DN: dn, CN: cn, Kind: "user", SAM: sam, Desactive: uac&2 != 0})
	}
	utilisateurs.Close()

	return resultat, nil
}

// EnfantsExplorateur returns the children of an OU as explorer nodes
// (integration with the tree of the UI).
func (c *ADCache) EnfantsExplorateur(parentDN string, includeGroups bool) ([]*ExplorerNode, error) {
	enfants, err := c.GetOUChildren(parentDN)
	if err != nil {
		return nil, err
	}
	var noeuds []*ExplorerNode
	for _, e := range enfants {
		switch e.Kind {
		case "ou":
			noeuds = append(noeuds, &ExplorerNode{
				DN: e.DN, Name: e.CN, Type: "ou", ParentDN: parentDN,
				HasChildren: true, Children: []*ExplorerNode{},
			})
		case "group":
			if includeGroups {
				noeuds = append(noeuds, &ExplorerNode{
					DN: e.DN, Name: e.CN, Type: "group", ParentDN: parentDN,
				})
			}
		}
	}
	return noeuds, nil
}

// ─── AD listing ───────────────────────────────────────────────────────────

// listerEntrees runs a full LDAP search with paging.
func (p *Pool) listerEntrees(ctx context.Context, base, filter string, attrs []string) ([]*ldap.Entry, error) {
	conn, err := p.Get(ctx)
	if err != nil {
		return nil, err
	}
	defer p.Put(conn)

	var entrees []*ldap.Entry
	ctrl := ldap.NewControlPaging(500)
	for {
		req := ldap.NewSearchRequest(base, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 0, 0, false, filter, attrs, []ldap.Control{ctrl})
		res, err := conn.Search(req)
		if err != nil {
			return nil, fmt.Errorf("ad: recherche cache sous %s: %w", base, err)
		}
		entrees = append(entrees, res.Entries...)
		for _, c := range res.Controls {
			if pc, ok := c.(*ldap.ControlPaging); ok {
				ctrl.SetCookie(pc.Cookie)
			}
		}
		if len(ctrl.Cookie) == 0 {
			break
		}
	}
	if err := completeMembers(conn, entrees); err != nil {
		return nil, err
	}
	return entrees, nil
}

// listerOUsAD lists the OUs (delta since "depuis" if > 0).
func (p *Pool) listerOUsAD(ctx context.Context, base string, depuis int64) ([]CacheOU, error) {
	filter := "(objectClass=organizationalUnit)"
	if depuis > 0 {
		filter = fmt.Sprintf("(&(objectClass=organizationalUnit)(uSNChanged>=%d))", depuis)
	}
	entrees, err := p.listerEntrees(ctx, base, filter, []string{"dn", "ou", "cn", "uSNChanged"})
	if err != nil {
		return nil, err
	}

	var ous []CacheOU
	for _, e := range entrees {
		nom := e.GetAttributeValue("ou")
		if nom == "" {
			nom = e.GetAttributeValue("cn")
		}
		ous = append(ous, CacheOU{
			DN:         e.DN,
			Name:       nom,
			ParentDN:   parentDN(e.DN),
			Depth:      strings.Count(strings.ToUpper(e.DN), ",OU="),
			USNChanged: attrsEntier(e, "uSNChanged"),
		})
	}
	return ous, nil
}

// listerGroupesAD lists the groups (delta since "depuis" if > 0).
func (p *Pool) listerGroupesAD(ctx context.Context, base string, depuis int64) ([]CacheGroup, error) {
	filter := "(objectClass=group)"
	if depuis > 0 {
		filter = fmt.Sprintf("(&(objectClass=group)(uSNChanged>=%d))", depuis)
	}
	entrees, err := p.listerEntrees(ctx, base, filter, []string{"dn", "cn", "groupType", "member", "uSNChanged"})
	if err != nil {
		return nil, err
	}

	var groupes []CacheGroup
	for _, e := range entrees {
		cn := e.GetAttributeValue("cn")
		groupes = append(groupes, CacheGroup{
			DN:          e.DN,
			CN:          cn,
			OUDN:        parentDN(e.DN),
			GroupType:   int(attrsEntier(e, "groupType")),
			MemberCount: len(e.GetAttributeValues("member")),
			USNChanged:  attrsEntier(e, "uSNChanged"),
		})
	}
	return groupes, nil
}

// listerUtilisateursAD lists the users (delta since "depuis" if > 0).
func (p *Pool) listerUtilisateursAD(ctx context.Context, base string, depuis int64) ([]CacheUser, error) {
	filter := "(&(objectClass=user)(objectCategory=person))"
	if depuis > 0 {
		filter = fmt.Sprintf("(&(objectClass=user)(objectCategory=person)(uSNChanged>=%d))", depuis)
	}
	entrees, err := p.listerEntrees(ctx, base, filter,
		[]string{"dn", "sAMAccountName", "cn", "givenName", "sn", "displayName", "mail", "userAccountControl", "uSNChanged"})
	if err != nil {
		return nil, err
	}

	var utilisateurs []CacheUser
	for _, e := range entrees {
		uac := attrsEntier(e, "userAccountControl")
		if e.GetAttributeValue("userAccountControl") == "" {
			uac = 512
		}
		cn := e.GetAttributeValue("cn")
		if cn == "" {
			cn = e.GetAttributeValue("sAMAccountName")
		}
		utilisateurs = append(utilisateurs, CacheUser{
			DN:          e.DN,
			SAM:         e.GetAttributeValue("sAMAccountName"),
			CN:          cn,
			GivenName:   e.GetAttributeValue("givenName"),
			SN:          e.GetAttributeValue("sn"),
			DisplayName: e.GetAttributeValue("displayName"),
			Mail:        e.GetAttributeValue("mail"),
			OUDN:        parentDN(e.DN),
			UAC:         int(uac),
			USNChanged:  attrsEntier(e, "uSNChanged"),
		})
	}
	return utilisateurs, nil
}

// attrsEntier reads a numeric LDAP attribute (0 if missing or invalid).
func attrsEntier(e *ldap.Entry, attr string) int64 {
	v := e.GetAttributeValue(attr)
	if v == "" {
		return 0
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0
	}
	return n
}

// ─── Pool integration ─────────────────────────────────────────────────────

// SetADCache attaches a SQLite cache to the pool (used by the explorer).
func (p *Pool) SetADCache(c *ADCache) { p.cacheAD = c }

// ADCache returns the attached SQLite cache (or nil).
func (p *Pool) ADCache() *ADCache { return p.cacheAD }
