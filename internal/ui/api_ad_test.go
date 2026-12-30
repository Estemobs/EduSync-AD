package ui

import (
	"context"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/estemobs/EduSync-AD/internal/ad"
	"github.com/estemobs/EduSync-AD/internal/api"
	"github.com/estemobs/EduSync-AD/internal/portal"
	"github.com/go-ldap/ldap/v3"
)

// TestAPIAndPortalOnRealAD runs the account, group and OU operations of the
// REST API and of the portal against the test domain.
func TestAPIAndPortalOnRealAD(t *testing.T) {
	if os.Getenv("AD_TEST") == "" {
		t.Skip("AD_TEST not set: start the test AD with `task ad:start` (docs/AD_TEST_ENV.md)")
	}
	pool, err := ad.NewPool(ad.Config{
		Domain: "EDUSYNC.LOCAL", Controller: "127.0.0.1", Port: 636, UseLDAPS: true,
		BindDN: testAdminUPN, BindPassword: "TestPass123", BaseDN: testBaseDN,
		TLSSkipVerify: true, Timeout: 10 * time.Second, MaxConns: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	directory := &api.AnnuaireAD{Pool: pool}
	name := fmt.Sprintf("api%d", time.Now().UnixNano()%1_000_000)
	var created []string
	defer func() {
		admin, err := dialAD(t, testAdminUPN, "TestPass123")
		if err != nil {
			return
		}
		for i := len(created) - 1; i >= 0; i-- {
			_ = admin.Del(ldap.NewDelRequest(created[i], nil))
		}
	}()

	ou, err := directory.CreerOU(ctx, name, "Test OU", "")
	if err != nil {
		t.Fatalf("create OU: %v", err)
	}
	created = append(created, ou.DN)
	other, err := directory.CreerOU(ctx, "Lycée, B", "", ou.DN)
	if err != nil {
		t.Fatalf("create the inner OU: %v", err)
	}
	created = append(created, other.DN)
	if got, err := directory.ObtenirOU(ctx, other.DN); err != nil || got == nil || got.Nom != "Lycée, B" {
		t.Errorf("read OU: %+v, %v", got, err)
	}

	user, err := directory.CreerUtilisateur(ctx, api.CreationUtilisateur{
		SAM: name, CN: "Martin, Léa " + name, Mail: name + "@edusync.local", OU: ou.DN,
		Prenom: "Léa", Nom: "Martin", MotDePasse: "Test-Pass-123!", Description: "Test account",
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	if user.SAM != name || !user.Actif {
		t.Errorf("created user: %+v", user)
	}
	if _, err := dialAD(t, name+"@EDUSYNC.LOCAL", "Test-Pass-123!"); err != nil {
		t.Errorf("log in with the first password: %v", err)
	}
	if _, err := directory.CreerUtilisateur(ctx, api.CreationUtilisateur{SAM: name, CN: "Twin", OU: ou.DN, MotDePasse: "Test-Pass-123!"}); err == nil {
		t.Error("a second account with the same login must be refused")
	}
	if list, err := directory.ChercherUtilisateurs(ctx, name, 10); err != nil || len(list) != 1 || list[0].CN != "Martin, Léa "+name {
		t.Errorf("search: %+v, %v", list, err)
	}

	// A move together with other fields, one of them emptied.
	user, err = directory.ModifierUtilisateur(ctx, name, map[string]string{
		"ou": other.DN, "mail": "new-" + name + "@edusync.local", "description": "", "active": "false",
	})
	if err != nil {
		t.Fatalf("update user: %v", err)
	}
	if user.OU != other.DN || user.Mail != "new-"+name+"@edusync.local" || user.Actif {
		t.Errorf("updated user: %+v", user)
	}
	if _, err := directory.ModifierUtilisateur(ctx, name, map[string]string{"active": "true"}); err != nil {
		t.Errorf("enable: %v", err)
	}
	if err := directory.ReinitialiserMotDePasse(ctx, name, "Other-Pass-456!"); err != nil {
		t.Errorf("reset password: %v", err)
	} else if _, err := dialAD(t, name+"@EDUSYNC.LOCAL", "Other-Pass-456!"); err != nil {
		t.Errorf("log in with the new password: %v", err)
	}

	group, err := directory.CreerGroupe(ctx, api.CreationGroupe{CN: name + "g", OU: ou.DN, Type: "security"})
	if err != nil {
		t.Fatalf("create group: %v", err)
	}
	created = append(created, group.DN)
	if err := pool.GroupAddMember(ctx, group.DN, user.DN); err != nil {
		t.Fatal(err)
	}
	if got, err := directory.ObtenirGroupe(ctx, name+"g"); err != nil || got == nil || !slices.Contains(got.Membres, user.DN) {
		t.Errorf("read group: %+v, %v", got, err)
	}

	// The portal finds the account by login and by mail, then creates one that
	// has to change its password.
	front := &portal.PoolAnnuaire{Pool: pool}
	for _, query := range []string{name, "new-" + name + "@edusync.local"} {
		if got, err := front.TrouverUtilisateur(query); err != nil || got == nil || got.SAM != name || got.Desactive {
			t.Errorf("portal search %q: %+v, %v", query, got, err)
		}
	}
	if err := front.CreerCompte(portal.CompteCreation{
		Identifiant: name + "p", UPN: name + "p@EDUSYNC.LOCAL", Nom: "Portal " + name, Prenom: "Zoé", Famille: "Petit",
		Mail: name + "p@edusync.local", OU: ou.DN,
	}, "Test-Pass-123!"); err != nil {
		t.Fatalf("portal account: %v", err)
	}
	if taken, err := front.IdentifiantsExistants(); err != nil || !taken[name+"p"] {
		t.Errorf("logins in use: %d, %v", len(taken), err)
	}

	for _, sam := range []string{name, name + "p"} {
		if err := directory.SupprimerUtilisateur(ctx, sam); err != nil {
			t.Errorf("delete %s: %v", sam, err)
		}
	}
	if got, err := directory.ObtenirUtilisateur(ctx, name); err != nil || got != nil {
		t.Errorf("deleted account still there: %+v, %v", got, err)
	}
}
