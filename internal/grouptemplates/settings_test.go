package grouptemplates

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/estemobs/EduSync-AD/internal/ad"
)

// fakeAccounts records the settings written on accounts.
type fakeAccounts struct {
	profile    *ad.ProfileParams
	home       *ad.HomeDirParams
	profileErr error
}

func (f *fakeAccounts) ProfileExecute(_ context.Context, p ad.ProfileParams) (*ad.ProfileResult, error) {
	f.profile = &p
	return &ad.ProfileResult{Statut: "succes", CheminResolve: p.Chemin}, f.profileErr
}

func (f *fakeAccounts) HomeDirExecute(_ context.Context, p ad.HomeDirParams) (*ad.HomeDirResult, error) {
	f.home = &p
	return &ad.HomeDirResult{Statut: "succes", Chemin: p.Chemin}, nil
}

func TestApplyToAccount(t *testing.T) {
	const class = `OU=Lycée\, A,OU=Eleves,DC=lycee,DC=local`
	profiles := func(ou string) ConfigsProfils {
		return ConfigsProfils{Defaut: ConfigProfil{TypeProfil: "local"}, OU: map[string]ConfigProfil{
			ou: {TypeProfil: "roaming", CheminItinerant: `\\fs\profiles\%USERNAME%`},
		}}
	}
	home := ConfigDossierPerso{RacinePartage: `\\fs\homes`, LettreLecteur: "H:", ModeleDossier: `%DOMAIN%\%OU%\%USERNAME%`, AppliquerCreation: true}
	const homePath = `\\fs\homes\lycee.local\Lycée, A\lea.martin`
	off := home
	off.AppliquerCreation = false

	for name, c := range map[string]struct {
		profiles ConfigsProfils
		homes    ConfigsDossierPerso
		profile  bool
		home     string
	}{
		"nothing saved":     {profiles: ConfigsProfils{Defaut: ConfigProfil{TypeProfil: "local"}}},
		"same OU":           {profiles(class), ConfigsDossierPerso{OU: map[string]ConfigDossierPerso{class: home}}, true, homePath},
		"other writing":     {profiles(strings.ToLower(class)), ConfigsDossierPerso{OU: map[string]ConfigDossierPerso{strings.ToLower(class): home}}, true, homePath},
		"parent OU":         {profiles("OU=Eleves,DC=lycee,DC=local"), ConfigsDossierPerso{General: &home}, true, homePath},
		"other OU":          {profiles("OU=Profs,DC=lycee,DC=local"), ConfigsDossierPerso{OU: map[string]ConfigDossierPerso{"OU=Profs,DC=lycee,DC=local": home}}, false, ""},
		"off at creation":   {profiles("OU=Profs,DC=lycee,DC=local"), ConfigsDossierPerso{General: &off}, false, ""},
		"OU before general": {profiles(class), ConfigsDossierPerso{OU: map[string]ConfigDossierPerso{class: off}, General: &home}, true, ""},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if _, err := SauvegarderConfigsProfils(dir, c.profiles); err != nil {
				t.Fatal(err)
			}
			if _, err := SauvegarderConfigsDossierPerso(dir, c.homes); err != nil {
				t.Fatal(err)
			}
			f := &fakeAccounts{}
			if _, err := ApplyToAccount(context.Background(), f, dir, "CN=Léa Martin,"+class, "lea.martin"); err != nil {
				t.Fatal(err)
			}
			if (f.profile != nil) != c.profile {
				t.Errorf("profile = %+v, want one: %v", f.profile, c.profile)
			}
			got := ""
			if f.home != nil {
				got = f.home.Chemin
				if f.home.LettreLecteur != "H" {
					t.Errorf("drive = %q", f.home.LettreLecteur)
				}
			}
			if got != c.home {
				t.Errorf("home = %q, want %q", got, c.home)
			}
		})
	}
}

// A refused profile is reported and does not prevent the home folder.
func TestApplyToAccountReportsFailure(t *testing.T) {
	dir := t.TempDir()
	home := DossierPersoParDefaut()
	_, _ = SauvegarderConfigsProfils(dir, ConfigsProfils{Defaut: ConfigProfil{TypeProfil: "roaming", CheminItinerant: `\\fs\p`}})
	_, _ = SauvegarderConfigsDossierPerso(dir, ConfigsDossierPerso{General: &home})
	f := &fakeAccounts{profileErr: errors.New("refused")}
	applied, err := ApplyToAccount(context.Background(), f, dir, "CN=a,DC=x", "a")
	if err == nil || !strings.Contains(err.Error(), "refused") || len(applied) != 1 || f.home == nil {
		t.Errorf("applied %v, err %v", applied, err)
	}
}

func TestPreviewListsSettingsWithoutSaving(t *testing.T) {
	dir := t.TempDir()
	opts := optionsTest(dir)
	opts.Apercu, opts.DossierPersoGlobal = true, true
	res, err := Instancier(context.Background(), &fauxAnnuaire{}, modeleIntegre(t, "classe_eleve"), map[string]string{"classe": "3emeA"}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Enregistres) != 3 {
		t.Errorf("settings listed: %q", res.Enregistres)
	}
	for _, name := range []string{FichierConfigsProfils, FichierConfigDossierPerso} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s was written", name)
		}
	}
}
