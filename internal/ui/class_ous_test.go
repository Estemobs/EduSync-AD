package ui

import (
	"context"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/estemobs/EduSync-AD/internal/ad"
	"github.com/estemobs/EduSync-AD/internal/models"
	"github.com/estemobs/EduSync-AD/internal/vault"
)

func TestMissingClassOUs(t *testing.T) {
	got := missingClassOUs([]models.GeneratedUser{
		{OUCible: "OU=6A,DC=x", ClassOUMissing: true},
		{OUCible: "OU=6a,DC=x", ClassOUMissing: true},
		{OUCible: "OU=6B,DC=x"},
		{OUCible: "OU=6C,DC=x", ClassOUMissing: true, Erreur: "already exists"},
	})
	if want := []string{"OU=6A,DC=x"}; !reflect.DeepEqual(got, want) {
		t.Errorf("missingClassOUs = %v, want %v", got, want)
	}
}

func TestClassOUCreator(t *testing.T) {
	var calls []ad.OUCreateParams
	c := &classOUCreator{
		missing: []string{`OU=6\,A,OU=Eleves,DC=x`, "OU=Refused,DC=x", "OU=Created since,DC=x"},
		exists:  func(dn string) bool { return dn == "OU=Created since,DC=x" },
		create: func(_ context.Context, p ad.OUCreateParams) (*ad.OU, error) {
			calls = append(calls, p)
			if p.Name == "Refused" {
				return nil, errors.New("access denied")
			}
			return &ad.OU{}, nil
		},
	}
	ctx := context.Background()
	if created, err := c.ensure(ctx, `OU=6\,A,OU=Eleves,DC=x`); !created || err != nil {
		t.Errorf("first use: %v, %v", created, err)
	}
	if created, err := c.ensure(ctx, `ou=6\,a,OU=Eleves,DC=x`); created || err != nil {
		t.Errorf("second use: %v, %v", created, err)
	}
	if created, err := c.ensure(ctx, "OU=Typed by hand,DC=x"); created || err != nil {
		t.Errorf("OU that is not in the list: %v, %v", created, err)
	}
	if created, err := c.ensure(ctx, "OU=Created since,DC=x"); created || err != nil {
		t.Errorf("OU created after the simulation: %v, %v", created, err)
	}
	for range 2 {
		if _, err := c.ensure(ctx, "OU=Refused,DC=x"); err == nil {
			t.Error("a refused creation must fail for every account of the class")
		}
	}
	want := []ad.OUCreateParams{{Name: "6,A", ParentDN: "OU=Eleves,DC=x"}, {Name: "Refused", ParentDN: "DC=x"}}
	if !reflect.DeepEqual(calls, want) {
		t.Errorf("creations = %+v, want %+v", calls, want)
	}
}

func TestPasswordKeeper(t *testing.T) {
	dir := t.TempDir()
	open := func() (*vault.Vault, error) {
		return vault.New(filepath.Join(dir, vault.NomFichier), filepath.Join(dir, vault.NomFichierCle))
	}
	k := &passwordKeeper{open: open}
	if note := k.keep("lea.martin", "First1"); note != "" {
		t.Fatal(note)
	}
	if note := k.keep("lea.martin", "Second2"); note != "" {
		t.Fatal(note)
	}
	k.close()
	v, err := open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = v.Close() }()
	if got, _ := v.Get("lea.martin"); got != "Second2" {
		t.Errorf("stored password = %q", got)
	}

	broken := &passwordKeeper{open: func() (*vault.Vault, error) { return nil, errors.New("disk full") }}
	defer broken.close()
	if note := broken.keep("lea.martin", "Secret3"); !strings.Contains(note, "disk full") || strings.Contains(note, "Secret3") {
		t.Errorf("note = %q", note)
	}
}

func TestSimulationOffersToCreateMissingOUs(t *testing.T) {
	s := newTestServer(t)
	page := func(missing []string) string {
		d := donneesTestCompletes()
		d.Fragment = true
		d.Simulation = &SimulationResult{Lignes: []SimulatedUserLine{{Prenom: "Lea", Nom: "Martin"}}, Valides: 1, Total: 1, MissingOUs: missing}
		rec := httptest.NewRecorder()
		s.rendre(rec, 200, "users_simulate.html", d)
		return rec.Body.String()
	}
	if out := page([]string{"OU=6A,DC=x"}); !strings.Contains(out, `name="create_ous"`) || !strings.Contains(out, "<li>OU=6A,DC=x</li>") {
		t.Errorf("missing OU not offered: %.400s", out)
	}
	if out := page(nil); strings.Contains(out, "create_ous") {
		t.Error("the option must be hidden when no OU is missing")
	}
}
