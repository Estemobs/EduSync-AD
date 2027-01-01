package ui

import (
	"context"
	"fmt"
	"strings"

	"github.com/estemobs/EduSync-AD/internal/ad"
	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/estemobs/EduSync-AD/internal/models"
	"github.com/estemobs/EduSync-AD/internal/vault"
)

// missingClassOUs lists once each class OU that the valid rows need and that
// the directory does not have.
func missingClassOUs(users []models.GeneratedUser) []string {
	var missing []string
	for _, u := range users {
		if u.Erreur == "" && u.ClassOUMissing && !contains(missing, u.OUCible) {
			missing = append(missing, u.OUCible)
		}
	}
	return missing
}

// classOUCreator creates the missing class OUs of an import, each of them when
// its first account needs it. An OU typed by hand in the table is never
// created: a typing mistake must fail, not add an OU to the directory.
type classOUCreator struct {
	missing []string
	exists  func(dn string) bool
	create  func(ctx context.Context, params ad.OUCreateParams) (*ad.OU, error)
	done    map[string]error
}

// ensure creates ou when it is one of the missing class OUs. It reports
// whether this call created it.
func (c *classOUCreator) ensure(ctx context.Context, ou string) (bool, error) {
	if !contains(c.missing, ou) {
		return false, nil
	}
	key := strings.ToLower(ou)
	if err, seen := c.done[key]; seen {
		return false, err
	}
	if c.done == nil {
		c.done = map[string]error{}
	}
	// The simulation may be old: the OU can have been created since then.
	if c.exists(ou) {
		c.done[key] = nil
		return false, nil
	}
	_, parent := config.CutDN(ou)
	_, err := c.create(ctx, ad.OUCreateParams{Name: config.DNName(ou), ParentDN: parent})
	if err != nil {
		err = fmt.Errorf("creating the OU %s: %w", ou, err)
	}
	c.done[key] = err
	return err == nil, err
}

// passwordKeeper stores new passwords in the local vault, which is opened with
// the first one.
type passwordKeeper struct {
	open  func() (*vault.Vault, error)
	vault *vault.Vault
	err   error
}

// keep stores a password. The account already has it in the directory, so a
// failure is returned as a note for the result row, empty when all went well.
func (k *passwordKeeper) keep(sam, password string) string {
	if k.vault == nil && k.err == nil {
		k.vault, k.err = k.open()
	}
	err := k.err
	if err == nil {
		err = k.vault.Store(sam, password)
	}
	if err != nil {
		return "password not stored in the local vault: " + err.Error()
	}
	return ""
}

// forgetPassword removes the password of an account from the local vault.
func (s *Server) forgetPassword(sam string) error {
	v, err := s.ouvrirCoffreUI()
	if err != nil {
		return err
	}
	defer func() { _ = v.Close() }()
	return v.Delete(sam)
}

func (k *passwordKeeper) close() {
	if k.vault != nil {
		_ = k.vault.Close()
	}
}
