package grouptemplates

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Names of the scoped configuration files (shared with Python: the keys
// and the values stay strictly identical).
const (
	// FichierConfigsProfils matches `PROFILE_CONFIG_FILE` (M13).
	FichierConfigsProfils = "profile_configs.json"
	// FichierConfigDossierPerso matches `HOME_CONFIG_FILE` (M17).
	FichierConfigDossierPerso = "home_dir_config.json"
)

// ConfigsProfils groups the profile configurations (OUs, groups, default).
type ConfigsProfils struct {
	OU     map[string]ConfigProfil
	Groupe map[string]ConfigProfil
	Defaut ConfigProfil
}

// ChargerConfigsProfils loads `profile_configs.json` (missing or
// corrupted file → empty configuration + "local" default).
func ChargerConfigsProfils(dossier string) ConfigsProfils {
	configs := ConfigsProfils{
		OU:     map[string]ConfigProfil{},
		Groupe: map[string]ConfigProfil{},
		Defaut: ConfigProfil{TypeProfil: "local"},
	}
	racine, ok := lireObjetJSON(filepath.Join(dossier, FichierConfigsProfils))
	if !ok {
		return configs
	}
	for cle, valeur := range objetDepuisAny(racine["ou_configs"]) {
		configs.OU[cle] = ProfilDepuisDict(valeur)
	}
	for cle, valeur := range objetDepuisAny(racine["group_configs"]) {
		configs.Groupe[cle] = ProfilDepuisDict(valeur)
	}
	if defaut, ok := carteAny(racine["default_config"]); ok {
		configs.Defaut = ProfilDepuisDict(defaut)
	}
	return configs
}

// SauvegarderConfigsProfils writes `profile_configs.json` and returns the path.
func SauvegarderConfigsProfils(dossier string, configs ConfigsProfils) (string, error) {
	donnees := map[string]any{
		"ou_configs":     profilsVersDicts(configs.OU),
		"group_configs":  profilsVersDicts(configs.Groupe),
		"default_config": configs.Defaut.ToDict(),
	}
	return ecrireJSON(dossier, FichierConfigsProfils, donnees)
}

// ConfigsDossierPerso holds the home folder settings: one per OU, and a general
// one, nil until it is saved.
type ConfigsDossierPerso struct {
	OU      map[string]ConfigDossierPerso
	General *ConfigDossierPerso
}

// ChargerConfigsDossierPerso reads `home_dir_config.json`. The general settings
// are at the root of the file, as in the Python version.
func ChargerConfigsDossierPerso(dossier string) ConfigsDossierPerso {
	configs := ConfigsDossierPerso{OU: map[string]ConfigDossierPerso{}}
	racine, ok := lireObjetJSON(filepath.Join(dossier, FichierConfigDossierPerso))
	if !ok {
		return configs
	}
	for cle, valeur := range objetDepuisAny(racine["ou_configs"]) {
		configs.OU[cle] = DossierPersoDepuisDict(valeur)
	}
	if _, ok := racine["share_root"]; ok {
		general := DossierPersoDepuisDict(racine)
		configs.General = &general
	}
	return configs
}

// SauvegarderConfigsDossierPerso writes `home_dir_config.json`.
func SauvegarderConfigsDossierPerso(dossier string, configs ConfigsDossierPerso) (string, error) {
	donnees := map[string]any{}
	if configs.General != nil {
		donnees = configs.General.ToDict()
	}
	ous := make(map[string]any, len(configs.OU))
	for cle, valeur := range configs.OU {
		ous[cle] = valeur.ToDict()
	}
	donnees["ou_configs"] = ous
	return ecrireJSON(dossier, FichierConfigDossierPerso, donnees)
}

// -- Utilitaires ------------------------------------------------------------

func profilsVersDicts(source map[string]ConfigProfil) map[string]any {
	donnees := make(map[string]any, len(source))
	for cle, valeur := range source {
		donnees[cle] = valeur.ToDict()
	}
	return donnees
}

// objetDepuisAny normalizes a JSON value to an object whose values are
// typed dictionaries (`map[string]any`).
func objetDepuisAny(valeur any) map[string]map[string]any {
	resultat := map[string]map[string]any{}
	brut, ok := carteAny(valeur)
	if !ok {
		return resultat
	}
	for cle, item := range brut {
		if carte, ok := carteAny(item); ok {
			resultat[cle] = carte
		}
	}
	return resultat
}

// lireObjetJSON reads a JSON object; missing, unreadable or non-object file →
// (nil, false) like Python's `except (OSError, ValueError, TypeError)`.
func lireObjetJSON(chemin string) (map[string]any, bool) {
	contenu, err := os.ReadFile(chemin)
	if err != nil {
		return nil, false
	}
	var racine any
	if err := json.Unmarshal(contenu, &racine); err != nil {
		return nil, false
	}
	carte, ok := carteAny(racine)
	return carte, ok
}

// ecrireJSON writes an indented JSON object (2 spaces, literal non-ASCII like
// `json.dump(..., ensure_ascii=False)`).
func ecrireJSON(dossier, nom string, donnees any) (string, error) {
	chemin := filepath.Join(dossier, nom)
	if err := os.MkdirAll(dossier, 0o750); err != nil {
		return "", fmt.Errorf("grouptemplates: création du dossier: %w", err)
	}
	contenu, err := json.MarshalIndent(donnees, "", "  ")
	if err != nil {
		return "", fmt.Errorf("grouptemplates: sérialisation %s: %w", nom, err)
	}
	if err := os.WriteFile(chemin, contenu, 0o600); err != nil {
		return "", fmt.Errorf("grouptemplates: écriture %s: %w", nom, err)
	}
	return chemin, nil
}
