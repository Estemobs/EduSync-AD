package grouptemplates

import (
	"context"

	"github.com/estemobs/EduSync-AD/internal/ad"
)

// PoolAnnuaire connects an AD pool (`*ad.Pool`) to the `Annuaire` interface
// expected by `Instancier`. The `internal/ad` package does not import
// `grouptemplates`, so there is no import cycle.
type PoolAnnuaire struct {
	Pool *ad.Pool
}

// NouvelAnnuaire builds an adapter around an AD pool.
func NouvelAnnuaire(pool *ad.Pool) *PoolAnnuaire {
	return &PoolAnnuaire{Pool: pool}
}

// ListerOUEnfants returns the DNs of the child OUs of parentDN.
func (a *PoolAnnuaire) ListerOUEnfants(ctx context.Context, parentDN string) ([]string, error) {
	ous, err := a.Pool.OUSearch(ctx, parentDN, "")
	if err != nil {
		return nil, err
	}
	dns := make([]string, 0, len(ous))
	for _, ou := range ous {
		dns = append(dns, ou.DN)
	}
	return dns, nil
}

// CreerOU creates the OU named rdn under parentDN.
func (a *PoolAnnuaire) CreerOU(ctx context.Context, parentDN, rdn string) error {
	_, err := a.Pool.OUCreate(ctx, ad.OUCreateParams{Name: rdn, ParentDN: parentDN})
	return err
}

// ListerGroupes returns the groups present in a container.
func (a *PoolAnnuaire) ListerGroupes(ctx context.Context, conteneur string) ([]GroupeExistant, error) {
	groupes, err := a.Pool.GroupSearch(ctx, conteneur, "", []string{"dn", "sAMAccountName"}, 0)
	if err != nil {
		return nil, err
	}
	resultat := make([]GroupeExistant, 0, len(groupes))
	for _, groupe := range groupes {
		resultat = append(resultat, GroupeExistant{DN: groupe.DN, SAM: groupe.SAMAccountName})
	}
	return resultat, nil
}

// CreerGroupe creates a security group with the requested scope.
func (a *PoolAnnuaire) CreerGroupe(ctx context.Context, dn, sam, portee string) error {
	cn := nomRelatifDN(dn)
	_, err := a.Pool.GroupCreate(ctx, ad.GroupCreateParams{
		CN:             cn,
		SAMAccountName: sam,
		OU:             parentDeDN(dn),
		GroupType:      "security",
		Scope:          portee,
	})
	return err
}

// nomRelatifDN extracts the value of the first component of a DN (`cn=x` → `x`).
func nomRelatifDN(dn string) string {
	index := premierSeparateur(dn)
	if index < 0 {
		return valeurPremierComposant(dn)
	}
	return valeurPremierComposant(dn[:index])
}

// parentDeDN returns the DN without its first component.
func parentDeDN(dn string) string {
	index := premierSeparateur(dn)
	if index < 0 {
		return ""
	}
	return dn[index+1:]
}

// premierSeparateur returns the index of the first unescaped comma.
func premierSeparateur(dn string) int {
	echappe := false
	for index, r := range dn {
		if echappe {
			echappe = false
			continue
		}
		if r == '\\' {
			echappe = true
			continue
		}
		if r == ',' {
			return index
		}
	}
	return -1
}

// valeurPremierComposant returns the part after the first "=".
func valeurPremierComposant(composant string) string {
	for index := 0; index < len(composant); index++ {
		if composant[index] == '=' {
			return decomposerEchappement(composant[index+1:])
		}
	}
	return composant
}

// decomposerEchappement removes the RFC 4514 escaping (useful for CNs
// holding "," or "\").
func decomposerEchappement(valeur string) string {
	if len(valeur) == 0 {
		return valeur
	}
	resultat := make([]rune, 0, len(valeur))
	echappe := false
	for _, r := range valeur {
		if echappe {
			resultat = append(resultat, r)
			echappe = false
			continue
		}
		if r == '\\' {
			echappe = true
			continue
		}
		resultat = append(resultat, r)
	}
	return string(resultat)
}
