package assistant

import (
	"context"
	"fmt"
	"strings"

	"github.com/estemobs/EduSync-AD/internal/ad"
	"github.com/estemobs/EduSync-AD/internal/config"
)

// Collecteur gathers the directory inventory analyzed by the assistant.
type Collecteur interface {
	// Collecter returns the snapshot of the directory under `baseDN`
	// (empty = domain root).
	Collecter(ctx context.Context, baseDN string) (Inventaire, error)
}

// CollecteurAD collects the inventory from an Active Directory pool.
type CollecteurAD struct {
	pool *ad.Pool
}

// NouveauCollecteurAD returns a collector backed by an AD pool.
func NouveauCollecteurAD(pool *ad.Pool) *CollecteurAD {
	return &CollecteurAD{pool: pool}
}

// Collecter queries the directory: accounts, groups and organizational units.
//
// The OUs are walked recursively: `OUSearch` only queries one level,
// whereas detecting empty OUs and orphan accounts needs the whole
// tree.
func (c *CollecteurAD) Collecter(ctx context.Context, baseDN string) (Inventaire, error) {
	if c.pool == nil {
		return Inventaire{}, fmt.Errorf("assistant: no AD pool")
	}
	if baseDN == "" {
		baseDN = c.pool.BaseDN()
	}
	if baseDN == "" {
		return Inventaire{}, fmt.Errorf("assistant: base DN not found")
	}

	utilisateurs, err := c.pool.UserSearch(ctx, baseDN, "", nil, 0)
	if err != nil {
		return Inventaire{}, fmt.Errorf("assistant: collecting the accounts: %w", err)
	}
	groupes, err := c.pool.GroupSearch(ctx, baseDN, "", nil, 0)
	if err != nil {
		return Inventaire{}, fmt.Errorf("assistant: collecting the groups: %w", err)
	}
	unites, err := c.collecterOUs(ctx, baseDN)
	if err != nil {
		return Inventaire{}, fmt.Errorf("assistant: collecting the OUs: %w", err)
	}

	occupees, err := c.pool.OccupiedParents(ctx, baseDN)
	if err != nil {
		return Inventaire{}, fmt.Errorf("assistant: collecting the objects: %w", err)
	}

	inventaire := Inventaire{BaseDN: baseDN, Occupees: occupees}
	for _, utilisateur := range utilisateurs {
		nomComplet := utilisateur.DisplayName
		if nomComplet == "" {
			nomComplet = utilisateur.CN
		}
		inventaire.Comptes = append(inventaire.Comptes, Compte{
			DN:          utilisateur.DN,
			Identifiant: utilisateur.SAMAccountName,
			NomComplet:  nomComplet,
			Mail:        utilisateur.Email,
			Actif:       utilisateur.Enabled,
			OU:          utilisateur.OU,
			Groupes:     utilisateur.MemberOf,
			CreeLe:      utilisateur.Created,
		})
	}
	for _, groupe := range groupes {
		inventaire.Groupes = append(inventaire.Groupes, Groupe{
			DN:          groupe.DN,
			Nom:         groupe.CN,
			Identifiant: groupe.SAMAccountName,
			Description: groupe.Description,
			Membres:     groupe.Members,
			OU:          groupe.OU,
		})
	}
	for _, unite := range unites {
		nom := unite.Name
		if nom == "" {
			nom = config.DNName(unite.DN)
		}
		inventaire.Unites = append(inventaire.Unites, Unite{
			DN:       unite.DN,
			Nom:      nom,
			ParentDN: unite.ParentDN,
		})
	}
	return inventaire, nil
}

// collecterOUs walks the tree of organizational units recursively.
func (c *CollecteurAD) collecterOUs(ctx context.Context, baseDN string) ([]*ad.OU, error) {
	var collectees []*ad.OU
	pile := []string{baseDN}
	vues := map[string]bool{}

	for len(pile) > 0 {
		parent := pile[len(pile)-1]
		pile = pile[:len(pile)-1]
		if vues[strings.ToLower(parent)] {
			continue
		}
		vues[strings.ToLower(parent)] = true

		unites, err := c.pool.OUSearch(ctx, parent, "")
		if err != nil {
			return nil, err
		}
		for _, unite := range unites {
			collectees = append(collectees, unite)
			pile = append(pile, unite.DN)
		}
	}
	return collectees, nil
}
