// Package ad provides the AD explorer: unified search, tree of OUs/groups,
// cache for a smooth navigation on large domains (10k+ objects).
package ad

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/go-ldap/ldap/v3"
)

// ExplorerNode is a node of the tree (OU or group).
type ExplorerNode struct {
	DN          string
	Name        string
	Type        string // "ou" | "group" | "container"
	Children    []*ExplorerNode
	Expanded    bool
	Selected    bool
	ParentDN    string
	HasChildren bool // for lazy loading
}

// SearchResultEntry is a result of the unified search.
type SearchResultEntry struct {
	DN             string
	ObjectType     string // "user" | "group" | "ou" | "computer" | "contact"
	DisplayName    string
	SAMAccountName string
	OU             string
	Enabled        bool
	Email          string
	Description    string
}

// SearchFilter describes the search criteria.
type SearchFilter struct {
	Query           string   // free text (first name, last name, identifier, email)
	ObjectTypes     []string // ["user", "group", "ou"] - empty = all
	BaseDN          string   // starting OU (empty = BaseDN of the pool)
	PageSize        int
	Cookie          string // for paging
	IncludeDisabled bool
	DirectChildren  bool // only what is directly in BaseDN, without its sub-OUs
}

// SearchResult holds the paged results.
type SearchResult struct {
	Entries []SearchResultEntry
	Cookie  string // for the next page
	Total   int    // estimate if available
}

// ExplorerCache caches the tree and the recent searches.
type ExplorerCache struct {
	mu           sync.RWMutex
	tree         *ExplorerNode
	treeExpiry   time.Time
	searchCache  map[string]*SearchResult
	searchExpiry map[string]time.Time
	ttl          time.Duration
	maxEntries   int
}

// NewExplorerCache creates a cache with a configurable TTL.
func NewExplorerCache(ttl time.Duration, maxEntries int) *ExplorerCache {
	if ttl == 0 {
		ttl = 5 * time.Minute
	}
	if maxEntries == 0 {
		maxEntries = 100
	}
	return &ExplorerCache{
		searchCache:  make(map[string]*SearchResult),
		searchExpiry: make(map[string]time.Time),
		ttl:          ttl,
		maxEntries:   maxEntries,
	}
}

// GetTree returns the cached tree, or nil if it expired.
func (c *ExplorerCache) GetTree() *ExplorerNode {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if time.Now().Before(c.treeExpiry) {
		return c.tree
	}
	return nil
}

// SetTree stores the tree in the cache.
func (c *ExplorerCache) SetTree(tree *ExplorerNode) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tree = tree
	c.treeExpiry = time.Now().Add(c.ttl)
}

// GetSearch returns a cached search result.
func (c *ExplorerCache) GetSearch(key string) *SearchResult {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if exp, ok := c.searchExpiry[key]; ok && time.Now().Before(exp) {
		return c.searchCache[key]
	}
	return nil
}

// SetSearch stores a search result.
func (c *ExplorerCache) SetSearch(key string, result *SearchResult) {
	c.mu.Lock()
	defer c.mu.Unlock()

	// Simple eviction when there are too many entries
	if len(c.searchCache) >= c.maxEntries {
		// Delete the oldest ones (naive but good enough for a small size)
		oldest := ""
		oldestTime := time.Now()
		for k, t := range c.searchExpiry {
			if t.Before(oldestTime) {
				oldest = k
				oldestTime = t
			}
		}
		if oldest != "" {
			delete(c.searchCache, oldest)
			delete(c.searchExpiry, oldest)
		}
	}

	c.searchCache[key] = result
	c.searchExpiry[key] = time.Now().Add(c.ttl)
}

// Invalidate invalidates the cache (e.g. after an AD write).
func (c *ExplorerCache) Invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tree = nil
	c.searchCache = make(map[string]*SearchResult)
	c.searchExpiry = make(map[string]time.Time)
}

// Pool extended with the explorer.
func (p *Pool) getCache() *ExplorerCache {
	p.cacheOnce.Do(func() { p.cache = NewExplorerCache(5*time.Minute, 100) })
	return p.cache
}

// BuildTree builds the whole tree of OUs and groups (lazy loading possible).
func (p *Pool) BuildTree(ctx context.Context, baseDN string, maxDepth int, includeGroups bool) (*ExplorerNode, error) {
	// Check the cache
	if cached := p.getCache().GetTree(); cached != nil {
		return cached, nil
	}

	conn, err := p.Get(ctx)
	if err != nil {
		return nil, err
	}
	defer p.Put(conn)

	root := &ExplorerNode{
		DN:       baseDN,
		Name:     domainName(baseDN),
		Type:     "container",
		Children: []*ExplorerNode{},
		Expanded: true,
	}

	// Build recursively
	if err := p.buildTreeRecursive(ctx, conn, root, 0, maxDepth, includeGroups); err != nil {
		return nil, err
	}

	p.getCache().SetTree(root)
	return root, nil
}

// domainName turns "DC=school,DC=example" into "school.example".
func domainName(baseDN string) string {
	name := strings.NewReplacer("DC=", "", "dc=", "", ",", ".").Replace(baseDN)
	return strings.ToLower(name)
}

func (p *Pool) buildTreeRecursive(ctx context.Context, conn *ldap.Conn, parent *ExplorerNode, depth, maxDepth int, includeGroups bool) error {
	if depth >= maxDepth {
		return nil
	}

	// Search the child OUs
	filter := "(objectClass=organizationalUnit)"
	req := ldap.NewSearchRequest(parent.DN, ldap.ScopeSingleLevel, ldap.NeverDerefAliases, 0, 0, false, filter,
		[]string{"dn", "ou", "description"}, nil)
	res, err := conn.Search(req)
	if err != nil {
		return fmt.Errorf("searching for OUs under %s: %w", parent.DN, err)
	}

	for _, entry := range res.Entries {
		ouName := entry.GetAttributeValue("ou")
		child := &ExplorerNode{
			DN:          entry.DN,
			Name:        ouName,
			Type:        "ou",
			Children:    []*ExplorerNode{},
			Expanded:    false,
			ParentDN:    parent.DN,
			HasChildren: true, // assume there may be children
		}
		parent.Children = append(parent.Children, child)

		// Recursive for the sub-OUs
		if err := p.buildTreeRecursive(ctx, conn, child, depth+1, maxDepth, includeGroups); err != nil {
			return err
		}
	}

	if includeGroups {
		// Groups directly under this OU (not recursive for groups)
		filter := "(objectClass=group)"
		req := ldap.NewSearchRequest(parent.DN, ldap.ScopeSingleLevel, ldap.NeverDerefAliases, 0, 0, false, filter,
			[]string{"dn", "cn", "description", "groupType"}, nil)
		res, err := conn.Search(req)
		if err != nil {
			return fmt.Errorf("searching for groups under %s: %w", parent.DN, err)
		}
		for _, entry := range res.Entries {
			child := &ExplorerNode{
				DN:       entry.DN,
				Name:     entry.GetAttributeValue("cn"),
				Type:     "group",
				Children: nil,
				Expanded: false,
				ParentDN: parent.DN,
			}
			parent.Children = append(parent.Children, child)
		}
	}

	return nil
}

// Search is unified: users, groups and OUs in one request.
func (p *Pool) Search(ctx context.Context, filter SearchFilter) (*SearchResult, error) {
	// Cache key
	cacheKey := fmt.Sprintf("%s|%s|%d|%s|%v|%v",
		filter.Query, strings.Join(filter.ObjectTypes, ","), filter.PageSize, filter.BaseDN, filter.IncludeDisabled, filter.DirectChildren)
	if filter.Cookie == "" {
		if cached := p.getCache().GetSearch(cacheKey); cached != nil {
			return cached, nil
		}
	}

	conn, err := p.Get(ctx)
	if err != nil {
		return nil, err
	}
	defer p.Put(conn)

	baseDN := filter.BaseDN
	if baseDN == "" {
		baseDN = p.cfg.BaseDN
	}
	pageSize := filter.PageSize
	if pageSize <= 0 {
		pageSize = 100
	}

	scope := ldap.ScopeWholeSubtree
	if filter.DirectChildren {
		scope = ldap.ScopeSingleLevel
	}

	// Build the LDAP filter
	ldapFilter := p.buildSearchFilter(filter)

	var allEntries []SearchResultEntry
	var cookie string

	// Manual paging: loop until there are enough results or no cookie
	for {
		req := ldap.NewSearchRequest(baseDN, scope, ldap.NeverDerefAliases, 0, 0, false, ldapFilter,
			[]string{"dn", "objectClass", "cn", "displayName", "sAMAccountName", "ou", "userAccountControl", "mail", "description"}, nil)
		// Paging control: first page without a cookie, next pages
		// with the cookie returned by the previous request.
		if pageSize > 0 {
			ctrl := ldap.NewControlPaging(uint32(pageSize))
			if filter.Cookie != "" {
				ctrl.Cookie = []byte(filter.Cookie)
			}
			req.Controls = []ldap.Control{ctrl}
		}

		res, err := conn.Search(req)
		if err != nil {
			return nil, fmt.Errorf("search: %w", err)
		}

		for _, entry := range res.Entries {
			e := p.entryToSearchResult(entry)
			if e != nil {
				allEntries = append(allEntries, *e)
			}
		}

		// Extract the paging cookie
		for _, ctrl := range res.Controls {
			if paging, ok := ctrl.(*ldap.ControlPaging); ok {
				cookie = string(paging.Cookie)
				break
			}
		}

		if cookie == "" || len(allEntries) >= pageSize {
			break
		}
		filter.Cookie = cookie // for the next iteration
	}

	result := &SearchResult{
		Entries: allEntries,
		Cookie:  cookie,
		Total:   len(allEntries), // estimation locale
	}

	if filter.Cookie == "" { // no cache with explicit paging
		p.getCache().SetSearch(cacheKey, result)
	}

	return result, nil
}

// buildSearchFilter builds the LDAP filter from a SearchFilter.
func (p *Pool) buildSearchFilter(f SearchFilter) string {
	var parts []string

	// Object types
	if len(f.ObjectTypes) > 0 {
		var typeFilters []string
		for _, t := range f.ObjectTypes {
			switch t {
			case "user":
				typeFilters = append(typeFilters, "(&(objectClass=user)(objectCategory=person))")
			case "group":
				typeFilters = append(typeFilters, "(objectClass=group)")
			case "ou":
				typeFilters = append(typeFilters, "(objectClass=organizationalUnit)")
			case "computer":
				typeFilters = append(typeFilters, "(objectClass=computer)")
			case "contact":
				typeFilters = append(typeFilters, "(objectClass=contact)")
			}
		}
		if len(typeFilters) == 1 {
			parts = append(parts, typeFilters[0])
		} else if len(typeFilters) > 1 {
			parts = append(parts, "(|"+strings.Join(typeFilters, "")+")")
		}
	} else {
		// Default: users + groups + OUs
		parts = append(parts, "(|(objectClass=user)(objectClass=group)(objectClass=organizationalUnit))")
	}

	// Disabled accounts
	if !f.IncludeDisabled {
		parts = append(parts, "(!(userAccountControl:1.2.840.113556.1.4.803:=2))")
	}

	// Free text
	if f.Query != "" {
		escaped := ldap.EscapeFilter(f.Query)
		parts = append(parts, fmt.Sprintf("(|(cn=*%[1]s*)(sAMAccountName=*%[1]s*)(displayName=*%[1]s*)(mail=*%[1]s*)(givenName=*%[1]s*)(sn=*%[1]s*)(ou=*%[1]s*))",
			escaped))
	}

	return "(&" + strings.Join(parts, "") + ")"
}

// entryToSearchResult converts an LDAP entry to a SearchResultEntry.
func (p *Pool) entryToSearchResult(e *ldap.Entry) *SearchResultEntry {
	objClasses := e.GetAttributeValues("objectClass")
	objType := "unknown"
	for _, oc := range objClasses {
		switch strings.ToLower(oc) {
		case "user":
			objType = "user"
		case "group":
			objType = "group"
		case "organizationalunit":
			objType = "ou"
		case "computer":
			objType = "computer"
		case "contact":
			objType = "contact"
		}
	}

	uac := 512
	if v := e.GetAttributeValue("userAccountControl"); v != "" {
		fmt.Sscanf(v, "%d", &uac)
	}

	// Groups and OUs usually have no displayName.
	name := e.GetAttributeValue("displayName")
	for _, attr := range []string{"cn", "ou", "sAMAccountName"} {
		if name == "" {
			name = e.GetAttributeValue(attr)
		}
	}

	return &SearchResultEntry{
		DN:             e.DN,
		ObjectType:     objType,
		DisplayName:    name,
		SAMAccountName: e.GetAttributeValue("sAMAccountName"),
		OU:             parentDN(e.DN),
		Enabled:        (uac & 2) == 0,
		Email:          e.GetAttributeValue("mail"),
		Description:    e.GetAttributeValue("description"),
	}
}

// GetSubTree returns the children of a node (lazy loading for the UI).
func (p *Pool) GetSubTree(ctx context.Context, parentDN string, includeGroups bool) ([]*ExplorerNode, error) {
	// SQLite AD cache (T2): serves the tree without an LDAP request if fresh.
	if p.cacheAD != nil && !p.cacheAD.IsStale() {
		if nodes, err := p.cacheAD.EnfantsExplorateur(parentDN, includeGroups); err == nil && len(nodes) > 0 {
			return nodes, nil
		}
	}

	conn, err := p.Get(ctx)
	if err != nil {
		return nil, err
	}
	defer p.Put(conn)

	var nodes []*ExplorerNode

	// Child OUs
	filter := "(objectClass=organizationalUnit)"
	req := ldap.NewSearchRequest(parentDN, ldap.ScopeSingleLevel, ldap.NeverDerefAliases, 0, 0, false, filter,
		[]string{"dn", "ou", "description"}, nil)
	res, err := conn.Search(req)
	if err == nil {
		for _, entry := range res.Entries {
			nodes = append(nodes, &ExplorerNode{
				DN:          entry.DN,
				Name:        entry.GetAttributeValue("ou"),
				Type:        "ou",
				Children:    nil,
				Expanded:    false,
				ParentDN:    parentDN,
				HasChildren: true,
			})
		}
	}

	if includeGroups {
		filter := "(objectClass=group)"
		req := ldap.NewSearchRequest(parentDN, ldap.ScopeSingleLevel, ldap.NeverDerefAliases, 0, 0, false, filter,
			[]string{"dn", "cn", "description"}, nil)
		res, err := conn.Search(req)
		if err == nil {
			for _, entry := range res.Entries {
				nodes = append(nodes, &ExplorerNode{
					DN:       entry.DN,
					Name:     entry.GetAttributeValue("cn"),
					Type:     "group",
					Children: nil,
					Expanded: false,
					ParentDN: parentDN,
				})
			}
		}
	}

	return nodes, nil
}

// InvalidateCache invalidates the explorer cache (call it after any AD write).
func (p *Pool) InvalidateCache() {
	p.getCache().Invalidate()
}
