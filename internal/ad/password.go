// Package ad handles the Active Directory passwords.
//
// Separate student / staff policies, ANSSI-compatible generation,
// history, bulk reset by OU/group/CSV.
package ad

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"time"

	"github.com/go-ldap/ldap/v3"
)

// PasswordPolicy describes a password policy (mirror of internal/models).
type PasswordPolicy struct {
	Length           int
	RequireUppercase bool
	RequireDigits    bool
	RequireSpecial   bool
	ForbidUserInfo   bool // forbids first name/last name/identifier in the password
	MaxAgeDays       int  // 0 = no expiry
	HistorySize      int  // number of previous passwords forbidden
	MinAgeDays       int  // minimum delay before a change
	ComplexityRegex  string
}

// DefaultStudentPolicy is the default student policy (8 chars, no uppercase required).
func DefaultStudentPolicy() PasswordPolicy {
	return PasswordPolicy{
		Length:           8,
		RequireUppercase: false,
		RequireDigits:    true,
		RequireSpecial:   false,
		ForbidUserInfo:   true,
		MaxAgeDays:       0,
		HistorySize:      5,
		MinAgeDays:       1,
	}
}

// DefaultStaffPolicy is the default staff policy (12 chars, full complexity).
func DefaultStaffPolicy() PasswordPolicy {
	return PasswordPolicy{
		Length:           12,
		RequireUppercase: true,
		RequireDigits:    true,
		RequireSpecial:   true,
		ForbidUserInfo:   true,
		MaxAgeDays:       90,
		HistorySize:      10,
		MinAgeDays:       1,
	}
}

// Validate checks that a password follows the policy.
func (p *PasswordPolicy) Validate(password, samAccountName, givenName, sn string) error {
	if len(password) < p.Length {
		return fmt.Errorf("password too short (minimum %d characters)", p.Length)
	}
	if p.RequireUppercase && !regexp.MustCompile(`[A-Z]`).MatchString(password) {
		return errors.New("password must contain at least one uppercase letter")
	}
	if p.RequireDigits && !regexp.MustCompile(`\d`).MatchString(password) {
		return errors.New("password must contain at least one digit")
	}
	if p.RequireSpecial && !regexp.MustCompile(`[^A-Za-z0-9]`).MatchString(password) {
		return errors.New("password must contain at least one special character")
	}
	if p.ForbidUserInfo {
		lower := strings.ToLower(password)
		if samAccountName != "" && strings.Contains(lower, strings.ToLower(samAccountName)) {
			return errors.New("password must not contain the identifier")
		}
		if givenName != "" && strings.Contains(lower, strings.ToLower(givenName)) {
			return errors.New("password must not contain the first name")
		}
		if sn != "" && strings.Contains(lower, strings.ToLower(sn)) {
			return errors.New("password must not contain the last name")
		}
	}
	if p.ComplexityRegex != "" {
		if matched, _ := regexp.MatchString(p.ComplexityRegex, password); !matched {
			return errors.New("password does not match the complexity pattern")
		}
	}
	return nil
}

// Generate generates a password that follows the policy.
func (p *PasswordPolicy) Generate() (string, error) {
	const (
		lower   = "abcdefghijkmnopqrstuvwxyz" // without l (looks like 1)
		upper   = "ABCDEFGHJKLMNPQRSTUVWXYZ"  // without I, O
		digits  = "23456789"                  // without 0, 1
		special = "!@#$%^&*_-+=?"
	)

	var charset string
	var required []string

	// Lowercase is always required too: a password of only uppercase and
	// digits has two character classes and fails the AD complexity rule.
	charset += lower
	required = append(required, lower)
	if p.RequireUppercase {
		charset += upper
		required = append(required, upper)
	}
	if p.RequireDigits {
		charset += digits
		required = append(required, digits)
	}
	if p.RequireSpecial {
		charset += special
		required = append(required, special)
	}

	if len(charset) == 0 {
		charset = lower
	}

	// Make sure there is at least one character of each required class
	pwd := make([]byte, p.Length)
	for i, r := range required {
		if i >= p.Length {
			break
		}
		idx, err := randInt(len(r))
		if err != nil {
			return "", err
		}
		pwd[i] = r[idx]
	}

	// Fill the rest
	for i := len(required); i < p.Length; i++ {
		idx, err := randInt(len(charset))
		if err != nil {
			return "", err
		}
		pwd[i] = charset[idx]
	}

	// Shuffle (Fisher-Yates)
	for i := p.Length - 1; i > 0; i-- {
		j, err := randInt(i + 1)
		if err != nil {
			return "", err
		}
		pwd[i], pwd[j] = pwd[j], pwd[i]
	}

	candidate := string(pwd)
	// A spreadsheet reads a cell that starts like this as a formula: the
	// exported password would be wrong.
	if candidate != "" && strings.ContainsRune("=+-@", rune(candidate[0])) {
		return p.Generate()
	}
	if err := p.Validate(candidate, "", "", ""); err != nil {
		// Rare retry if the validation fails (e.g. ForbidUserInfo not tested here)
		return p.Generate()
	}
	return candidate, nil
}

func randInt(n int) (int, error) {
	if n <= 0 {
		return 0, errors.New("invalid bound")
	}
	val, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		return 0, err
	}
	return int(val.Int64()), nil
}

// PasswordResetParams describes a reset operation.
type PasswordResetParams struct {
	TargetDN    string // DN or sAMAccountName of the user (empty when by OU/group)
	OU          string // OU for a bulk reset
	GroupDN     string // group for a bulk reset
	NewPassword string // specific password (empty = generated)
	Policy      PasswordPolicy
	ForceChange bool // userMustChangePassword at next logon
	NotifyUser  bool // send by email (to be wired later)
	DryRun      bool // simulation only
}

// PasswordResetResult describes the result of a reset.
type PasswordResetResult struct {
	UserDN         string
	SAMAccountName string
	DisplayName    string
	NewPassword    string
	Generated      bool
	Error          string
}

// PasswordResetBulk resets the passwords of all users of an OU or of all
// members of a group. If TargetDN is given, only processes that user.
func (p *Pool) PasswordResetBulk(ctx context.Context, params PasswordResetParams) ([]PasswordResetResult, error) {
	var results []PasswordResetResult

	users, err := p.resolveResetTargets(ctx, params)
	if err != nil {
		return nil, err
	}

	for _, u := range users {
		pwd := params.NewPassword
		generated := false
		if pwd == "" {
			pwd, err = params.Policy.Generate()
			if err != nil {
				results = append(results, PasswordResetResult{
					UserDN: u.DN, SAMAccountName: u.SAMAccountName,
					DisplayName: u.DisplayName, Error: fmt.Sprintf("generation: %v", err),
				})
				continue
			}
			generated = true
		}

		if params.DryRun {
			results = append(results, PasswordResetResult{
				UserDN: u.DN, SAMAccountName: u.SAMAccountName,
				DisplayName: u.DisplayName, NewPassword: pwd, Generated: generated,
			})
			continue
		}

		// Validate the password against the policy
		if err := params.Policy.Validate(pwd, u.SAMAccountName, u.GivenName, u.SN); err != nil {
			results = append(results, PasswordResetResult{
				UserDN: u.DN, SAMAccountName: u.SAMAccountName,
				DisplayName: u.DisplayName, Error: fmt.Sprintf("policy: %v", err),
			})
			continue
		}

		// Reset
		if err := p.UserResetPassword(ctx, u.DN, pwd); err != nil {
			results = append(results, PasswordResetResult{
				UserDN: u.DN, SAMAccountName: u.SAMAccountName,
				DisplayName: u.DisplayName, Error: fmt.Sprintf("reset: %v", err),
			})
			continue
		}

		// Force a change at next logon
		if params.ForceChange {
			if err := p.setMustChangePassword(ctx, u.DN, true); err != nil {
				// Not blocking
				fmt.Printf("ad: warning: force change %s: %v\n", u.DN, err)
			}
		}

		// History (pwdLastSet + nTFRSPrevPasswords if available) - only logged for now
		fmt.Printf("ad: password reset for %s (%s) [generated=%v]\n", u.SAMAccountName, u.DN, generated)

		results = append(results, PasswordResetResult{
			UserDN: u.DN, SAMAccountName: u.SAMAccountName,
			DisplayName: u.DisplayName, NewPassword: pwd, Generated: generated,
		})
	}

	return results, nil
}

// resolveResetTargets returns the list of the users to process.
func (p *Pool) resolveResetTargets(ctx context.Context, params PasswordResetParams) ([]*User, error) {
	if params.TargetDN != "" {
		// A CSV holds account names, not DNs; "=" is not allowed in a
		// sAMAccountName, so it tells the two apart.
		lookup := p.UserGet
		if !strings.Contains(params.TargetDN, "=") {
			lookup = p.userByAccountName
		}
		u, err := lookup(ctx, params.TargetDN)
		if err != nil {
			return nil, err
		}
		return []*User{u}, nil
	}

	var filter string
	var baseDN string

	if params.GroupDN != "" {
		// Members of the group (recursive if possible)
		group, err := p.GroupGet(ctx, params.GroupDN)
		if err != nil {
			return nil, err
		}
		var users []*User
		for _, memberDN := range group.Members {
			u, err := p.UserGet(ctx, memberDN)
			if err == nil {
				users = append(users, u)
			}
		}
		return users, nil
	}

	if params.OU != "" {
		baseDN = params.OU
		filter = "(&(objectClass=user)(objectCategory=person))"
	} else {
		baseDN = p.cfg.BaseDN
		filter = "(&(objectClass=user)(objectCategory=person))"
	}

	return p.UserSearch(ctx, baseDN, filter, []string{"dn", "sAMAccountName", "displayName", "givenName", "sn"}, 0)
}

// userByAccountName finds one user account under the base DN by sAMAccountName.
func (p *Pool) userByAccountName(ctx context.Context, name string) (*User, error) {
	filter := fmt.Sprintf("(&(objectClass=user)(objectCategory=person)(sAMAccountName=%s))", ldap.EscapeFilter(name))
	users, err := p.UserSearch(ctx, p.cfg.BaseDN, filter, nil, 0)
	if err != nil {
		return nil, err
	}
	if len(users) == 0 {
		return nil, fmt.Errorf("ad: user not found: %s", name)
	}
	return users[0], nil
}

// setMustChangePassword sets userMustChangePassword (pwdLastSet = 0).
func (p *Pool) setMustChangePassword(ctx context.Context, dn string, mustChange bool) error {
	conn, err := p.Get(ctx)
	if err != nil {
		return err
	}
	defer p.Put(conn)

	var val string
	if mustChange {
		val = "0"
	} else {
		val = "-1" // never expires / no forced change
	}
	modReq := ldap.NewModifyRequest(dn, nil)
	modReq.Replace("pwdLastSet", []string{val})
	return conn.Modify(modReq)
}

// PasswordExpire expires the password right away (forces a change).
func (p *Pool) PasswordExpire(ctx context.Context, dn string) error {
	return p.setMustChangePassword(ctx, dn, true)
}

// PasswordNeverExpire sets the password to never expire.
func (p *Pool) PasswordNeverExpire(ctx context.Context, dn string) error {
	conn, err := p.Get(ctx)
	if err != nil {
		return err
	}
	defer p.Put(conn)

	// userAccountControl: bit 65536 = DONT_EXPIRE_PASSWORD
	uacVals := []string{"66048", "66080"} // NORMAL + DONT_EXPIRE_PASSWORD (enabled/disabled)
	modReq := ldap.NewModifyRequest(dn, nil)
	modReq.Replace("userAccountControl", uacVals)
	return conn.Modify(modReq)
}

// PasswordGetInfo gets the expiry/history information of a user.
func (p *Pool) PasswordGetInfo(ctx context.Context, dn string) (*PasswordInfo, error) {
	conn, err := p.Get(ctx)
	if err != nil {
		return nil, err
	}
	defer p.Put(conn)

	req := ldap.NewSearchRequest(dn, ldap.ScopeBaseObject, ldap.NeverDerefAliases, 1, 0, false,
		"(objectClass=user)",
		[]string{"pwdLastSet", "userAccountControl", "maxPwdAge", "minPwdAge", "pwdHistoryLength"},
		nil)
	res, err := conn.Search(req)
	if err != nil {
		return nil, err
	}
	if len(res.Entries) == 0 {
		return nil, errors.New("user not found")
	}
	e := res.Entries[0]

	pwdLastSet := int64(0)
	if v := e.GetAttributeValue("pwdLastSet"); v != "" {
		fmt.Sscanf(v, "%d", &pwdLastSet)
	}
	uac := 512
	if v := e.GetAttributeValue("userAccountControl"); v != "" {
		fmt.Sscanf(v, "%d", &uac)
	}

	return &PasswordInfo{
		DN:             dn,
		PwdLastSet:     time.Unix((pwdLastSet-116444736000000000)/10000000, 0), // FILETIME → time.Time
		NeverExpires:   (uac & 65536) != 0,
		UserMustChange: pwdLastSet == 0,
		MaxPwdAgeDays:  0, // read from the domain policy if needed
		MinPwdAgeDays:  0,
		HistoryLength:  0,
	}, nil
}

// PasswordInfo holds information about the state of the password.
type PasswordInfo struct {
	DN             string
	PwdLastSet     time.Time
	NeverExpires   bool
	UserMustChange bool
	MaxPwdAgeDays  int
	MinPwdAgeDays  int
	HistoryLength  int
}
