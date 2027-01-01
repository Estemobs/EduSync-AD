// Package ad handles the logon hours (logonHours), M16 of the
// roadmap.
//
// Every operation follows the pattern: Validate() → Simulate() → Execute() → Audit()
// (ROADMAP_GO_MIGRATION.md §3). The simulation mode is the default path.
//
// The LDAP attribute logonHours is a field of 21 bytes (168 bits): one bit
// per hour of the week (7 days × 24 hours). Bit 1 = access allowed,
// bit 0 = access denied. Bit index = day*24 + hour, with Sunday=0.
package ad

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/go-ldap/ldap/v3"
)

// LogonHours is a permission grid of 7 days × 24 hours.
// Jours[0] = Sunday, Jours[6] = Saturday. Each day has 24 hours
// (index 0 = midnight-1am, …, index 23 = 11pm-midnight).
type LogonHours struct {
	Jours [7][24]bool
}

// EstAutorise tells whether access is allowed at the given hour.
func (h *LogonHours) EstAutorise(jour, heure int) bool {
	if jour < 0 || jour > 6 || heure < 0 || heure > 23 {
		return false
	}
	return h.Jours[jour][heure]
}

// Definir sets the permission at the given hour.
func (h *LogonHours) Definir(jour, heure int, autorise bool) {
	if jour < 0 || jour > 6 || heure < 0 || heure > 23 {
		return
	}
	h.Jours[jour][heure] = autorise
}

// logonHoursFromBytes convertit 21 octets LDAP en LogonHours.
func logonHoursFromBytes(b []byte) LogonHours {
	h := LogonHours{}
	if len(b) != 21 {
		return h
	}
	for jour := 0; jour < 7; jour++ {
		for heure := 0; heure < 24; heure++ {
			idx := indexBit(jour, heure)
			octet := idx / 8
			bit := idx % 8
			h.Jours[jour][heure] = (b[octet] & (1 << bit)) != 0
		}
	}
	return h
}

// ToBytes convertit LogonHours en 21 octets LDAP.
func (h LogonHours) ToBytes() []byte {
	out := make([]byte, 21)
	for jour := 0; jour < 7; jour++ {
		for heure := 0; heure < 24; heure++ {
			if h.Jours[jour][heure] {
				idx := indexBit(jour, heure)
				out[idx/8] |= 1 << (idx % 8)
			}
		}
	}
	return out
}

// toUTC shifts a local grid by the given UTC offset in hours, wrapping around
// the week (Sunday 0:00 in Paris is still Saturday in UTC).
func (h LogonHours) toUTC(offset int) LogonHours {
	const week = 7 * 24
	var out LogonHours
	for i := range week {
		utc := (i - offset + week) % week
		out.Jours[utc/24][utc%24] = h.Jours[i/24][i%24]
	}
	return out
}

// indexBit returns the bit index (0-167) for a day and an hour.
func indexBit(jour, heure int) int {
	return jour*24 + heure
}

// HeuresCours returns the "class hours" preset: Monday-Friday 8am-5pm.
func HeuresCours() LogonHours {
	h := LogonHours{}
	for jour := 1; jour <= 5; jour++ { // Monday to Friday
		for heure := 8; heure < 17; heure++ {
			h.Jours[jour][heure] = true
		}
	}
	return h
}

// HeuresAdmin returns the "admin hours" preset: always allowed.
func HeuresAdmin() LogonHours {
	h := LogonHours{}
	for jour := 0; jour < 7; jour++ {
		for heure := 0; heure < 24; heure++ {
			h.Jours[jour][heure] = true
		}
	}
	return h
}

// HeuresPersonnalise returns an empty grid (everything denied).
func HeuresPersonnalise() LogonHours {
	return LogonHours{}
}

// Sentinel errors for the logon hours.
var (
	// ErrHeuresInvalides is returned when the hours are invalid.
	ErrHeuresInvalides = errors.New("ad: heures de connexion invalides")
)

// LogonHoursParams describes the parameters that set the logon hours.
type LogonHoursParams struct {
	UserDN string      // DN of the target user
	Heures *LogonHours // hours to apply (nil = no change)
}

// Validate checks that the parameters are consistent.
func (p *LogonHoursParams) Validate() error {
	if p.UserDN == "" {
		return ErrUserDNManquant
	}
	return nil
}

// LogonHoursResult describes the result of a logon hours operation.
type LogonHoursResult struct {
	UserDN   string      // DN of the user
	Heures   *LogonHours // applied hours
	Statut   string      // "succes" | "echec" | "skip"
	Detaille string      // detail / error message
}

// LogonHoursSimulate simulates the change of the logon hours (checks that
// the user exists, does not change the AD).
func (p *Pool) LogonHoursSimulate(ctx context.Context, params LogonHoursParams) (*LogonHoursResult, error) {
	if err := params.Validate(); err != nil {
		return nil, err
	}

	u, err := p.UserGet(ctx, params.UserDN)
	if err != nil {
		return &LogonHoursResult{
			UserDN:   params.UserDN,
			Statut:   "echec",
			Detaille: fmt.Sprintf("utilisateur introuvable: %v", err),
		}, nil
	}

	return &LogonHoursResult{
		UserDN:   u.DN,
		Heures:   params.Heures,
		Statut:   "succes",
		Detaille: fmt.Sprintf("heures de connexion à appliquer pour %s", u.SAMAccountName),
	}, nil
}

// LogonHoursExecute really applies the logon hours (writes the
// logonHours attribute on the user).
func (p *Pool) LogonHoursExecute(ctx context.Context, params LogonHoursParams) (*LogonHoursResult, error) {
	if err := params.Validate(); err != nil {
		return nil, err
	}

	sim, err := p.LogonHoursSimulate(ctx, params)
	if err != nil {
		return nil, err
	}
	if sim.Statut == "echec" {
		return sim, fmt.Errorf("simulation échouée: %s", sim.Detaille)
	}

	// If Heures is nil, there is no change to apply.
	if params.Heures == nil {
		return &LogonHoursResult{
			UserDN:   sim.UserDN,
			Statut:   "skip",
			Detaille: "aucune heure à appliquer (inchangé)",
		}, nil
	}

	conn, err := p.Get(ctx)
	if err != nil {
		return nil, err
	}
	defer p.Put(conn)

	// The grid is in local time, AD stores logonHours in UTC. Like the Windows
	// console, use today's offset: the hours shift when daylight saving changes.
	_, offset := time.Now().Zone()
	donnees := params.Heures.toUTC(offset / 3600).ToBytes()
	modReq := ldap.NewModifyRequest(params.UserDN, nil)
	modReq.Replace("logonHours", []string{string(donnees)})
	if err := conn.Modify(modReq); err != nil {
		return &LogonHoursResult{
			UserDN:   sim.UserDN,
			Heures:   params.Heures,
			Statut:   "echec",
			Detaille: fmt.Sprintf("écriture logonHours: %v", err),
		}, nil
	}

	sim.Statut = "succes"
	sim.Detaille = fmt.Sprintf("heures de connexion appliquées pour %s", sim.UserDN)
	return sim, nil
}

// LogonHoursBulkParams describes a bulk logon hours operation.
type LogonHoursBulkParams struct {
	UserDNs []string    // DNs of the users (empty = everyone in the OU)
	OU      string      // OU used to select all its users
	Heures  *LogonHours // hours to apply
}

// Validate checks the bulk parameters.
func (p *LogonHoursBulkParams) Validate() error {
	if len(p.UserDNs) == 0 && p.OU == "" {
		return errors.New("ad: au moins un user DN ou une OU est obligatoire")
	}
	return nil
}

// LogonHoursBulkExecute applies the logon hours to several users.
func (p *Pool) LogonHoursBulkExecute(ctx context.Context, params LogonHoursBulkParams) ([]LogonHoursResult, error) {
	if err := params.Validate(); err != nil {
		return nil, err
	}

	var users []*User
	var err error

	if len(params.UserDNs) > 0 {
		for _, dn := range params.UserDNs {
			u, e := p.UserGet(ctx, dn)
			if e == nil {
				users = append(users, u)
			}
		}
	} else {
		users, err = p.UserSearch(ctx, params.OU,
			"(&(objectClass=user)(objectCategory=person))",
			[]string{"dn", "sAMAccountName", "displayName"}, 0)
		if err != nil {
			return nil, fmt.Errorf("recherche utilisateurs dans %s: %w", params.OU, err)
		}
	}

	results := make([]LogonHoursResult, 0, len(users))
	for _, u := range users {
		simParams := LogonHoursParams{
			UserDN: u.DN,
			Heures: params.Heures,
		}
		result, err := p.LogonHoursExecute(ctx, simParams)
		if err != nil {
			result = &LogonHoursResult{
				UserDN:   u.DN,
				Statut:   "echec",
				Detaille: err.Error(),
			}
		}
		results = append(results, *result)
	}

	return results, nil
}

var _ = ldap.EscapeFilter // kept for consistency with the other files of the package
