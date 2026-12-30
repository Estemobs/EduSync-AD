package grouptemplates

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/estemobs/EduSync-AD/internal/ad"
	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/go-ldap/ldap/v3"
)

// AccountSettings writes the profile and the home folder of an account.
// *ad.Pool implements it.
type AccountSettings interface {
	ProfileExecute(ctx context.Context, params ad.ProfileParams) (*ad.ProfileResult, error)
	HomeDirExecute(ctx context.Context, params ad.HomeDirParams) (*ad.HomeDirResult, error)
}

// ApplyToAccount gives a new account the profile and the home folder saved for
// its OU, or for the closest parent OU, and otherwise the general ones. It
// returns what was applied, even when one of the two fails.
func ApplyToAccount(ctx context.Context, directory AccountSettings, configDir, dn, sam string) ([]string, error) {
	var applied []string
	var errs []error

	profiles := ChargerConfigsProfils(configDir)
	profile, ok := forOU(profiles.OU, dn)
	if !ok {
		profile = profiles.Defaut
	}
	params := ad.ProfileParams{UserDN: dn}
	switch profile.TypeProfil {
	case "roaming":
		params.Type, params.Chemin = ad.ProfileTypeItinerant, profile.CheminItinerant
	case "mandatory":
		params.Type, params.Chemin = ad.ProfileTypeObligatoire, profile.CheminObligatoire
	}
	if params.Type != "" { // a new account already has a local profile
		res, err := directory.ProfileExecute(ctx, params)
		if err == nil && res.Statut == "echec" {
			err = errors.New(res.Detaille)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("profil non appliqué : %w", err))
		} else {
			applied = append(applied, "profil "+res.CheminResolve)
		}
	}

	homes := ChargerConfigsDossierPerso(configDir)
	home, ok := forOU(homes.OU, dn)
	if !ok && homes.General != nil {
		home, ok = *homes.General, true
	}
	if ok && home.AppliquerCreation {
		path := home.CheminPour(sam, sam, dn, domainOf(dn))
		res, err := directory.HomeDirExecute(ctx, ad.HomeDirParams{
			UserDN: dn, Type: ad.HomeDirTypeStandard, Chemin: path,
			LettreLecteur: strings.TrimSuffix(strings.TrimSpace(home.LettreLecteur), ":"),
		})
		if err == nil && res.Statut == "echec" {
			err = errors.New(res.Detaille)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("dossier personnel non appliqué : %w", err))
		} else {
			applied = append(applied, "dossier personnel "+res.Chemin)
		}
	}
	return applied, errors.Join(errs...)
}

// saveSettings records the profile and the home folder of a template for its
// OU, and the general home folder on request.
func saveSettings(dir string, template ModeleGroupe, opts OptionsInstantiation, result *ResultatInstantiation) error {
	scoped := !opts.SansScope && result.OUDN != ""
	if template.Profil != nil && scoped {
		configs := ChargerConfigsProfils(dir)
		setForOU(configs.OU, result.OUDN, *template.Profil)
		if !opts.Apercu {
			if _, err := SauvegarderConfigsProfils(dir, configs); err != nil {
				return err
			}
		}
		result.Enregistres = append(result.Enregistres, strings.TrimSpace(fmt.Sprintf("profil %s %s",
			template.Profil.TypeProfil, template.Profil.CheminItinerant+template.Profil.CheminObligatoire))+" → "+result.OUDN)
	}
	if template.Dossier == nil || !scoped && !opts.DossierPersoGlobal {
		return nil
	}
	configs := ChargerConfigsDossierPerso(dir)
	path := strings.TrimRight(template.Dossier.RacinePartage, `\`) + `\` + template.Dossier.ModeleDossier
	if scoped {
		setForOU(configs.OU, result.OUDN, *template.Dossier)
		result.Enregistres = append(result.Enregistres, "dossier personnel "+path+" → "+result.OUDN)
	}
	if opts.DossierPersoGlobal {
		configs.General = template.Dossier
		result.Enregistres = append(result.Enregistres,
			"configuration globale des dossiers personnels (remplacée) : "+path)
	}
	if opts.Apercu {
		return nil
	}
	_, err := SauvegarderConfigsDossierPerso(dir, configs)
	return err
}

// forOU returns the settings of the closest OU above an entry.
func forOU[T any](configs map[string]T, dn string) (T, bool) {
	for _, parent := config.CutDN(dn); parent != ""; _, parent = config.CutDN(parent) {
		for key, value := range configs {
			if sameDN(key, parent) {
				return value, true
			}
		}
	}
	var none T
	return none, false
}

// setForOU replaces the settings of an OU, however its DN was written.
func setForOU[T any](configs map[string]T, dn string, value T) {
	for key := range configs {
		if sameDN(key, dn) {
			delete(configs, key)
		}
	}
	configs[dn] = value
}

func sameDN(a, b string) bool {
	x, errA := ldap.ParseDN(a)
	y, errB := ldap.ParseDN(b)
	return errA == nil && errB == nil && x.EqualFold(y)
}

// domainOf returns the DNS domain of an entry: DC=lycee,DC=local gives lycee.local.
func domainOf(dn string) string {
	var parts []string
	for rdn, parent := config.CutDN(dn); rdn != ""; rdn, parent = config.CutDN(parent) {
		if len(rdn) > 3 && strings.EqualFold(rdn[:3], "DC=") {
			parts = append(parts, config.DNName(rdn))
		}
	}
	return strings.Join(parts, ".")
}
