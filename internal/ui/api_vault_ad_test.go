package ui

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/estemobs/EduSync-AD/internal/api"
)

// The API changes passwords that the vault must not keep showing.
func TestAPIForgetsVaultPasswordOnRealAD(t *testing.T) {
	b := newADBrowser(t)
	deps, warning := b.s.dependancesAPI(b.session(), "en", nil, nil)
	if deps.Annuaire == nil {
		t.Fatal(warning)
	}
	stored := func(sam string) bool {
		t.Helper()
		v, err := b.s.ouvrirCoffreUI()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = v.Close() }()
		return v.Has(sam)
	}
	keep := func(sam string) {
		t.Helper()
		k := &passwordKeeper{open: b.s.ouvrirCoffreUI}
		defer k.close()
		if note := k.keep(sam, "Old-Passw0rd"); note != "" {
			t.Fatal(note)
		}
	}

	ctx := context.Background()
	sam := fmt.Sprintf("api.vault%d", time.Now().UnixNano()%1_000_000)
	t.Cleanup(func() { _ = deps.Annuaire.SupprimerUtilisateur(ctx, sam) })
	keep(sam)
	keep("someone.else")
	if _, err := deps.Annuaire.CreerUtilisateur(ctx, api.CreationUtilisateur{
		SAM: sam, CN: sam, Prenom: "Api", Nom: "Vault", MotDePasse: "First-Passw0rd", OU: testBaseDN,
	}); err != nil {
		t.Fatal(err)
	}
	if stored(sam) {
		t.Error("creation: old password kept")
	}
	keep(sam)
	if err := deps.Annuaire.ReinitialiserMotDePasse(ctx, sam, "Second-Passw0rd"); err != nil {
		t.Fatal(err)
	}
	if stored(sam) {
		t.Error("reset: old password kept")
	}
	keep(sam)
	if err := deps.Annuaire.SupprimerUtilisateur(ctx, sam); err != nil {
		t.Fatal(err)
	}
	if stored(sam) {
		t.Error("deletion: old password kept")
	}
	if !stored("someone.else") {
		t.Error("the password of another account is gone")
	}
}
