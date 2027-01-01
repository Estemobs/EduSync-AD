// Package ad provides the Active Directory user operations.
// Every operation follows the pattern: Validate() → Simulate() → Execute() → Audit()
// (docs/ARCHITECTURE.md). The simulation mode is the default path.
package ad

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/go-ldap/ldap/v3"
)

// User is an AD user account.
type User struct {
	DN                string
	SAMAccountName    string
	UserPrincipalName string
	CN                string
	DisplayName       string
	GivenName         string
	SN                string
	Description       string
	Email             string
	Enabled           bool
	MemberOf          []string
	OU                string
	Created           time.Time // zero if unknown
	EmployeeID        string
	Department        string
	Title             string
	Telephone         string
	Mobile            string
	Critical          bool // built-in account (Administrator, krbtgt…)
}

// UserCreateParams describes the parameters of a user creation.
type UserCreateParams struct {
	SAMAccountName    string
	UserPrincipalName string
	DisplayName       string
	GivenName         string
	SN                string
	InitialPassword   string
	OU                string // DN of the parent OU
	Description       string
	Email             string
	Enabled           bool     // true by default
	Groups            []string // DNs of the groups to add
}

// Validate checks that the creation parameters are consistent.
func (p *UserCreateParams) Validate() error {
	if p.SAMAccountName == "" {
		return errors.New("ad: SAMAccountName required")
	}
	if len(p.SAMAccountName) > 20 {
		return errors.New("ad: SAMAccountName too long (>20)")
	}
	// sAMAccountName: letters, digits, dots, underscores, hyphens (cannot start with .)
	if matched, _ := regexp.MatchString(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`, p.SAMAccountName); !matched {
		return errors.New("ad: SAMAccountName contains characters that are not allowed")
	}
	if p.UserPrincipalName == "" {
		return errors.New("ad: UserPrincipalName required")
	}
	// simple email-ish check for UPN
	if matched, _ := regexp.MatchString(`^[^@\s]+@[^@\s]+\.[^@\s]+$`, p.UserPrincipalName); !matched {
		return errors.New("ad: UserPrincipalName must be a valid email address")
	}
	if p.DisplayName == "" {
		return errors.New("ad: DisplayName required")
	}
	if p.GivenName == "" {
		return errors.New("ad: GivenName required")
	}
	if p.SN == "" {
		return errors.New("ad: SN required")
	}
	if p.InitialPassword == "" {
		return errors.New("ad: initial password required")
	}
	if len(p.InitialPassword) < 8 {
		return errors.New("ad: initial password too short (min 8)")
	}
	if p.OU == "" {
		return errors.New("ad: parent OU required")
	}
	if p.Email != "" {
		if matched, _ := regexp.MatchString(`^[^@\s]+@[^@\s]+\.[^@\s]+$`, p.Email); !matched {
			return errors.New("ad: invalid email")
		}
	}
	return nil
}

// SimulateResult describes the result of a simulation.
type SimulateResult struct {
	Action       string
	TargetDN     string
	Changes      []string
	WouldSucceed bool
	Error        string
}

// UserCreateSimulate simulates the creation of a user (without writing).
func (p *Pool) UserCreateSimulate(ctx context.Context, params UserCreateParams) (*SimulateResult, error) {
	return p.userCreateSimulateConn(ctx, params, nil)
}

// userCreateSimulateConn is UserCreateSimulate on a connection already
// taken (conn != nil) or on a connection of the pool (conn == nil).
func (p *Pool) userCreateSimulateConn(ctx context.Context, params UserCreateParams, conn *ldap.Conn) (*SimulateResult, error) {
	if err := params.Validate(); err != nil {
		return nil, err
	}
	if conn == nil {
		var err error
		conn, err = p.Get(ctx)
		if err != nil {
			return nil, err
		}
		defer p.Put(conn)
	}

	// Check whether the user already exists
	filter := fmt.Sprintf("(&(objectClass=user)(sAMAccountName=%s))", ldap.EscapeFilter(params.SAMAccountName))

	req := ldap.NewSearchRequest(params.OU, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 1, 0, false, filter, []string{"dn"}, nil)

	res, err := conn.Search(req)
	if err != nil {
		return &SimulateResult{
			Action:       "create_user",
			TargetDN:     "",
			WouldSucceed: false,
			Error:        fmt.Sprintf("checking existence: %v", err),
		}, nil
	}

	changes := []string{
		fmt.Sprintf("Create user: CN=%s,%s", params.DisplayName, params.OU),
		fmt.Sprintf("  sAMAccountName: %s", params.SAMAccountName),
		fmt.Sprintf("  userPrincipalName: %s", params.UserPrincipalName),
		fmt.Sprintf("  displayName: %s", params.DisplayName),
		fmt.Sprintf("  givenName: %s", params.GivenName),
		fmt.Sprintf("  sn: %s", params.SN),
		fmt.Sprintf("  mail: %s", params.Email),
		fmt.Sprintf("  userAccountControl: %d (enabled=%v)", userAccountControl(params.Enabled), params.Enabled),
	}
	if params.Description != "" {
		changes = append(changes, fmt.Sprintf("  description: %s", params.Description))
	}
	for _, g := range params.Groups {
		changes = append(changes, fmt.Sprintf("  Add to group: %s", g))
	}
	changes = append(changes, "  Set the initial password")

	if len(res.Entries) > 0 {
		return &SimulateResult{
			Action:       "create_user",
			TargetDN:     res.Entries[0].DN,
			Changes:      changes,
			WouldSucceed: false,
			Error:        "a user with this sAMAccountName already exists in this OU",
		}, nil
	}

	return &SimulateResult{
		Action:       "create_user",
		TargetDN:     fmt.Sprintf("CN=%s,%s", EchapperRDN(params.DisplayName), params.OU),
		Changes:      changes,
		WouldSucceed: true,
	}, nil
}

// UserCreate really creates the user.
func (p *Pool) UserCreate(ctx context.Context, params UserCreateParams) (*User, error) {
	if err := params.Validate(); err != nil {
		return nil, err
	}
	// The RDN is escaped like `ldap3.utils.dn.escape_rdn` in Python: a name
	// with "," or "+" must not cut the DN in two.

	dn := fmt.Sprintf("CN=%s,%s", EchapperRDN(params.DisplayName), params.OU)
	if err := p.verifier("create_user", dn, params.OU); err != nil {
		return nil, err
	}
	// Adding to groups needs manage_groups (as in Python, where each
	// add_user_to_group is checked separately).
	for _, groupDN := range params.Groups {
		if err := p.verifier("manage_groups", groupDN); err != nil {
			return nil, err
		}
	}

	// A single connection of the pool, reused for every step.
	conn, err := p.Get(ctx)
	if err != nil {
		return nil, err
	}
	defer p.Put(conn)

	sim, err := p.userCreateSimulateConn(ctx, params, conn)
	if err != nil {
		return nil, err
	}
	if !sim.WouldSucceed {
		return nil, errors.New(sim.Error)
	}

	// Attributes of the user
	attrs := map[string][]string{
		"objectClass":       {"top", "person", "organizationalPerson", "user"},
		"cn":                {params.DisplayName},
		"sAMAccountName":    {params.SAMAccountName},
		"userPrincipalName": {params.UserPrincipalName},
		"displayName":       {params.DisplayName},
		"givenName":         {params.GivenName},
		"sn":                {params.SN},
		// Created disabled: AD refuses to enable an account that has no
		// password yet. It is enabled once the password is set.
		"userAccountControl": {fmt.Sprint(userAccountControl(false))},
	}
	if params.Email != "" {
		attrs["mail"] = []string{params.Email}
	}
	if params.Description != "" {
		attrs["description"] = []string{params.Description}
	}

	add := func(dn string) error {
		addReq := ldap.NewAddRequest(dn, nil)
		for k, v := range attrs {
			addReq.Attribute(k, v)
		}
		return conn.Add(addReq)
	}
	err = add(dn)
	if ldap.IsErrorWithCode(err, ldap.LDAPResultEntryAlreadyExists) {
		// A namesake already holds this CN in the OU (two "Léa Martin"):
		// tell them apart with the account name, which is unique.
		cn := fmt.Sprintf("%s (%s)", params.DisplayName, params.SAMAccountName)
		attrs["cn"] = []string{cn}
		dn = fmt.Sprintf("CN=%s,%s", EchapperRDN(cn), params.OU)
		err = add(dn)
	}
	if err != nil {
		return nil, fmt.Errorf("ad: creating user %s: %w", dn, err)
	}

	// Initial password (needs an SSL/TLS connection), then enabling.
	// Same order as the Python version: add disabled → set password → enable;
	// on failure the half-created account is removed.
	if err := setUnicodePwd(conn, dn, params.InitialPassword); err != nil {
		_ = conn.Del(ldap.NewDelRequest(dn, nil))
		return nil, fmt.Errorf("ad: setting the password of %s: %w", dn, err)
	}
	if params.Enabled {
		enable := ldap.NewModifyRequest(dn, nil)
		enable.Replace("userAccountControl", []string{fmt.Sprint(userAccountControl(true))})
		if err := conn.Modify(enable); err != nil {
			_ = conn.Del(ldap.NewDelRequest(dn, nil))
			return nil, fmt.Errorf("ad: enabling %s: %w", dn, err)
		}
	}

	// Add to the groups
	for _, groupDN := range params.Groups {
		modReq := ldap.NewModifyRequest(groupDN, nil)
		modReq.Add("member", []string{dn})
		if err := conn.Modify(modReq); err != nil {
			// Remove the half-configured account, as for a password failure,
			// so a retry does not hit entryAlreadyExists (#41).
			_ = conn.Del(ldap.NewDelRequest(dn, nil))
			return nil, fmt.Errorf("ad: adding %s to group %s: %w", dn, groupDN, err)
		}
	}

	// Get the created user (reuses the same connection)
	return p.userGetConn(ctx, dn, conn)
}

// userAccountControl computes the value of userAccountControl.
// 512 = NORMAL_ACCOUNT, 2 = ACCOUNTDISABLE.
func userAccountControl(enabled bool) int {
	if enabled {
		return 512
	}
	return 514
}

// UserGet gets a user by its DN.
func (p *Pool) UserGet(ctx context.Context, dn string) (*User, error) {
	return p.userGetConn(ctx, dn, nil)
}

// userGetConn gets a user by its DN, reusing conn if it is given
// (otherwise a connection is taken from the pool then given back).
func (p *Pool) userGetConn(ctx context.Context, dn string, conn *ldap.Conn) (*User, error) {
	if conn == nil {
		var err error
		conn, err = p.Get(ctx)
		if err != nil {
			return nil, err
		}
		defer p.Put(conn)
	}

	req := ldap.NewSearchRequest(dn, ldap.ScopeBaseObject, ldap.NeverDerefAliases, 1, 0, false,
		"(objectClass=user)",
		[]string{"cn", "sAMAccountName", "userPrincipalName", "displayName", "givenName", "sn",
			"description", "mail", "userAccountControl", "memberOf", "distinguishedName",
			"telephoneNumber", "department", "title", "isCriticalSystemObject"},
		nil)

	res, err := conn.Search(req)
	if err != nil {
		return nil, fmt.Errorf("ad: reading user %s: %w", dn, err)
	}
	if len(res.Entries) == 0 {
		return nil, fmt.Errorf("ad: user not found: %s", dn)
	}
	return entryToUser(res.Entries[0])
}

// entryToUser converts an LDAP entry to a User.
func entryToUser(e *ldap.Entry) (*User, error) {
	uac := 512
	if v := e.GetAttributeValue("userAccountControl"); v != "" {
		fmt.Sscanf(v, "%d", &uac)
	}
	created, _ := time.Parse("20060102150405.0Z", e.GetAttributeValue("whenCreated"))
	return &User{
		DN:                e.DN,
		Created:           created,
		SAMAccountName:    e.GetAttributeValue("sAMAccountName"),
		UserPrincipalName: e.GetAttributeValue("userPrincipalName"),
		CN:                e.GetAttributeValue("cn"),
		DisplayName:       e.GetAttributeValue("displayName"),
		GivenName:         e.GetAttributeValue("givenName"),
		SN:                e.GetAttributeValue("sn"),
		Description:       e.GetAttributeValue("description"),
		Email:             e.GetAttributeValue("mail"),
		Enabled:           (uac & 2) == 0,
		MemberOf:          e.GetAttributeValues("memberOf"),
		OU:                parentDN(e.DN),
		EmployeeID:        e.GetAttributeValue("employeeID"),
		Department:        e.GetAttributeValue("department"),
		Title:             e.GetAttributeValue("title"),
		Telephone:         e.GetAttributeValue("telephoneNumber"),
		Mobile:            e.GetAttributeValue("mobile"),
		Critical:          strings.EqualFold(e.GetAttributeValue("isCriticalSystemObject"), "TRUE"),
	}, nil
}

// parentDN returns the parent DN (OU=...,DC=...).
func parentDN(dn string) string {
	_, parent, _ := strings.Cut(dn[len(rdnFromDN(dn)):], ",")
	return parent
}

// accountDisabled is the ACCOUNTDISABLE bit of userAccountControl.
const accountDisabled = 2

// withEnabled changes only the disabled bit of userAccountControl, to keep the
// other options of the account (password that never expires, smart card…).
func withEnabled(uac int, enabled bool) int {
	if enabled {
		return uac &^ accountDisabled
	}
	return uac | accountDisabled
}

// UserEnable enables or disables a user.
func (p *Pool) UserEnable(ctx context.Context, dn string, enable bool) error {
	if err := p.verifier("disable_account", dn); err != nil {
		return err
	}
	conn, err := p.Get(ctx)
	if err != nil {
		return err
	}
	defer p.Put(conn)

	res, err := conn.Search(ldap.NewSearchRequest(dn, ldap.ScopeBaseObject, ldap.NeverDerefAliases, 1, 0, false,
		"(objectClass=user)", []string{"userAccountControl"}, nil))
	if err != nil {
		return fmt.Errorf("ad: reading user %s: %w", dn, err)
	}
	if len(res.Entries) == 0 {
		return fmt.Errorf("ad: user not found: %s", dn)
	}
	current, err := strconv.Atoi(res.Entries[0].GetAttributeValue("userAccountControl"))
	if err != nil {
		return fmt.Errorf("ad: userAccountControl of %s: %w", dn, err)
	}
	uac := withEnabled(current, enable)
	modReq := ldap.NewModifyRequest(dn, nil)
	modReq.Replace("userAccountControl", []string{fmt.Sprint(uac)})
	if err := conn.Modify(modReq); err != nil {
		return fmt.Errorf("ad: %s of user %s: %w", map[bool]string{true: "enabling", false: "disabling"}[enable], dn, err)
	}
	return nil
}

// AttributeUpdate describes the replacement of the values of an LDAP attribute.
type AttributeUpdate struct {
	// Name of the LDAP attribute (e.g. "mail", "proxyAddresses").
	Nom string `json:"name"`
	// Values to write (full replacement).
	Valeurs []string `json:"values"`
}

// UserSetAttributes replaces the values of the given attributes on an AD object
// (user or group). The attributes missing from the request are left unchanged.
func (p *Pool) UserSetAttributes(ctx context.Context, dn string, majs []AttributeUpdate) error {
	if len(majs) == 0 {
		return nil
	}
	if err := p.verifier("modify_user", dn); err != nil {
		return err
	}
	conn, err := p.Get(ctx)
	if err != nil {
		return err
	}
	defer p.Put(conn)

	modReq := ldap.NewModifyRequest(dn, nil)
	for _, maj := range majs {
		if maj.Nom == "" {
			continue
		}
		modReq.Replace(maj.Nom, maj.Valeurs)
	}
	if err := conn.Modify(modReq); err != nil {
		return fmt.Errorf("ad: updating the attributes of %s: %w", dn, err)
	}
	return nil
}

// UserMove moves a user to another OU.
func (p *Pool) UserMove(ctx context.Context, dn, newOU string) error {
	if err := p.verifier("move_user", dn, newOU); err != nil {
		return err
	}
	conn, err := p.Get(ctx)
	if err != nil {
		return err
	}
	defer p.Put(conn)

	// MODDN to move
	modDNReq := ldap.NewModifyDNRequest(dn, rdnFromDN(dn), true, newOU)
	if err := conn.ModifyDN(modDNReq); err != nil {
		return fmt.Errorf("ad: moving user %s to %s: %w", dn, newOU, err)
	}
	return nil
}

// rdnFromDN extracts the RDN (CN=...) of a full DN.
func rdnFromDN(dn string) string {
	// First comma that is not escaped (CN=Martin\, Léa,OU=...).
	for i := 0; i < len(dn); i++ {
		switch dn[i] {
		case '\\':
			i++
		case ',':
			return dn[:i]
		}
	}
	return dn
}

// UserSetPassword changes the password of a user.
func (p *Pool) UserSetPassword(ctx context.Context, dn, oldPwd, newPwd string) error {
	if err := p.verifier("reset_password", dn); err != nil {
		return err
	}
	conn, err := p.Get(ctx)
	if err != nil {
		return err
	}
	defer p.Put(conn)

	// Without the old password this is an administrator reset.
	if oldPwd == "" {
		if err := setUnicodePwd(conn, dn, newPwd); err != nil {
			return fmt.Errorf("ad: changing the password of %s: %w", dn, err)
		}
		return nil
	}
	// A user changing their own password: delete the old value and add the
	// new one in the same request, as AD requires.
	req := ldap.NewModifyRequest(dn, nil)
	req.Delete("unicodePwd", []string{encodeUnicodePwd(oldPwd)})
	req.Add("unicodePwd", []string{encodeUnicodePwd(newPwd)})
	if err := conn.Modify(req); err != nil {
		return fmt.Errorf("ad: changing the password of %s: %w", dn, err)
	}
	return nil
}

// UserResetPassword resets the password (admin, without the old password).
func (p *Pool) UserResetPassword(ctx context.Context, dn, newPwd string) error {
	if err := p.verifier("reset_password", dn); err != nil {
		return err
	}
	conn, err := p.Get(ctx)
	if err != nil {
		return err
	}
	defer p.Put(conn)

	// An administrator replaces unicodePwd (needs an encrypted connection).
	if err := setUnicodePwd(conn, dn, newPwd); err != nil {
		return fmt.Errorf("ad: resetting the password of %s: %w", dn, err)
	}
	return nil
}

// UserAddToGroup adds a user to a group.
func (p *Pool) UserAddToGroup(ctx context.Context, userDN, groupDN string) error {
	if err := p.verifier("manage_groups", groupDN); err != nil {
		return err
	}
	conn, err := p.Get(ctx)
	if err != nil {
		return err
	}
	defer p.Put(conn)

	modReq := ldap.NewModifyRequest(groupDN, nil)
	modReq.Add("member", []string{userDN})
	if err := conn.Modify(modReq); err != nil {
		return fmt.Errorf("ad: adding user %s to group %s: %w", userDN, groupDN, err)
	}
	return nil
}

// UserRemoveFromGroup removes a user from a group.
func (p *Pool) UserRemoveFromGroup(ctx context.Context, userDN, groupDN string) error {
	if err := p.verifier("manage_groups", groupDN); err != nil {
		return err
	}
	conn, err := p.Get(ctx)
	if err != nil {
		return err
	}
	defer p.Put(conn)

	modReq := ldap.NewModifyRequest(groupDN, nil)
	modReq.Delete("member", []string{userDN})
	if err := conn.Modify(modReq); err != nil {
		return fmt.Errorf("ad: removing user %s from group %s: %w", userDN, groupDN, err)
	}
	return nil
}

// UserDelete deletes a user (purge, not archiving).
func (p *Pool) UserDelete(ctx context.Context, dn string) error {
	if err := p.verifier("delete_user", dn); err != nil {
		return err
	}
	conn, err := p.Get(ctx)
	if err != nil {
		return err
	}
	defer p.Put(conn)

	delReq := ldap.NewDelRequest(dn, nil)
	if err := conn.Del(delReq); err != nil {
		return fmt.Errorf("ad: deleting user %s: %w", dn, err)
	}
	return nil
}

// UserSearch searches users in an OU (paging supported).
func (p *Pool) UserSearch(ctx context.Context, ou, filter string, attrs []string, pageSize int) ([]*User, error) {
	conn, err := p.Get(ctx)
	if err != nil {
		return nil, err
	}
	defer p.Put(conn)

	if filter == "" {
		filter = "(&(objectClass=user)(objectCategory=person))"
	}
	if len(attrs) == 0 {
		attrs = []string{"dn", "cn", "sAMAccountName", "userPrincipalName", "displayName", "givenName", "sn", "mail", "userAccountControl", "whenCreated"}
	}

	var allUsers []*User
	pageSize = max(pageSize, 100)
	var cookie []byte // paging cursor between iterations

	for {
		req := ldap.NewSearchRequest(ou, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 0, 0, false, filter, attrs, nil)
		if pageSize > 0 {
			// The cookie resumes the page where the previous one stopped;
			// without it, the server would return the first page forever.
			ctrl := ldap.NewControlPaging(uint32(pageSize))
			ctrl.Cookie = cookie
			req.Controls = []ldap.Control{ctrl}
		}

		res, err := conn.Search(req)
		if err != nil {
			return nil, fmt.Errorf("ad: searching for users in %s: %w", ou, err)
		}

		for _, entry := range res.Entries {
			u, err := entryToUser(entry)
			if err != nil {
				continue // skip invalid entries
			}
			allUsers = append(allUsers, u)
		}

		// Pagination
		cookie = nil
		for _, ctrl := range res.Controls {
			if paging, ok := ctrl.(*ldap.ControlPaging); ok {
				cookie = paging.Cookie
				break
			}
		}
		if len(cookie) == 0 {
			break
		}
	}

	return allUsers, nil
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// encodeUnicodePwd encodes a password the way AD expects it in unicodePwd:
// surrounded by double quotes, as UTF-16LE. AD does not implement the LDAP
// Password Modify extended operation (RFC 3062).
func encodeUnicodePwd(pwd string) string {
	units := utf16.Encode([]rune(`"` + pwd + `"`))
	b := make([]byte, 2*len(units))
	for i, u := range units {
		binary.LittleEndian.PutUint16(b[2*i:], u)
	}
	return string(b)
}

// setUnicodePwd sets a password as an administrator (replace, no old value).
func setUnicodePwd(conn *ldap.Conn, dn, pwd string) error {
	req := ldap.NewModifyRequest(dn, nil)
	req.Replace("unicodePwd", []string{encodeUnicodePwd(pwd)})
	return conn.Modify(req)
}
