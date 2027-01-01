package progress

import (
	"context"
	"testing"
	"time"
)

func TestTrackerNouvelID(t *testing.T) {
	tr := NewTracker()

	id, ctx := tr.NouvelID("import")
	if id == "" {
		t.Fatal("the ID must not be empty")
	}
	if ctx == nil {
		t.Fatal("the context must not be nil")
	}

	op := tr.Get(id)
	if op == nil {
		t.Fatal("the operation must exist after NouvelID")
	}
	if op.Type != "import" {
		t.Errorf("type = %q, expected import", op.Type)
	}
	if op.Statut != StatutEnCours {
		t.Errorf("status = %q, expected en_cours", op.Statut)
	}
	if op.Total != 0 {
		t.Errorf("total = %d, expected 0", op.Total)
	}
	if op.DemarreLe.IsZero() {
		t.Error("demarre_le must be set")
	}
}

func TestTrackerMiseAJour(t *testing.T) {
	tr := NewTracker()
	id, _ := tr.NouvelID("import")

	if !tr.MiseAJour(id, 5, "traitement de Jean Durand") {
		t.Error("MiseAJour must return true")
	}

	op := tr.Get(id)
	if op.Actuel != 5 {
		t.Errorf("current = %d, expected 5", op.Actuel)
	}
	if op.Message != "traitement de Jean Durand" {
		t.Errorf("message = %q", op.Message)
	}
	if op.Pourcent != 0 {
		t.Errorf("percent = %d, expected 0 (total=0)", op.Pourcent)
	}

	// With a total set, the percentage must be computed.
	op2 := tr.Get(id)
	op2.Total = 10
	tr.MiseAJour(id, 5, "")
	if op2.Pourcent != 50 {
		t.Errorf("percent = %d, expected 50", op2.Pourcent)
	}
}

func TestTrackerMiseAJourIDInconnu(t *testing.T) {
	tr := NewTracker()
	if tr.MiseAJour("inexistant", 1, "x") {
		t.Error("MiseAJour must return false for an unknown ID")
	}
}

func TestTrackerAnnuler(t *testing.T) {
	tr := NewTracker()
	id, ctx := tr.NouvelID("migration")

	if !tr.Annuler(id) {
		t.Error("Annuler must return true")
	}

	op := tr.Get(id)
	if op.Statut != StatutAnnule {
		t.Errorf("status = %q, expected annule", op.Statut)
	}
	if op.TermineLe.IsZero() {
		t.Error("termine_le must be set after the cancellation")
	}

	// The context must be cancelled.
	select {
	case <-ctx.Done():
		// OK
	case <-time.After(100 * time.Millisecond):
		t.Error("the context must be cancelled")
	}

	// Cancelling twice returns false.
	if tr.Annuler(id) {
		t.Error("Annuler on an operation that is already cancelled must return false")
	}
}

func TestTrackerAnnulerIDInconnu(t *testing.T) {
	tr := NewTracker()
	if tr.Annuler("inexistant") {
		t.Error("Annuler must return false for an unknown ID")
	}
}

func TestTrackerTerminer(t *testing.T) {
	tr := NewTracker()
	id, ctx := tr.NouvelID("password")

	tr.Terminer(id, true, "5 users created", "")

	op := tr.Get(id)
	if op.Statut != StatutTermine {
		t.Errorf("status = %q, expected termine", op.Statut)
	}
	if op.Message != "5 users created" {
		t.Errorf("message = %q", op.Message)
	}

	// Context cancelled once finished.
	select {
	case <-ctx.Done():
	case <-time.After(100 * time.Millisecond):
		t.Error("the context must be cancelled after Terminer")
	}
}

func TestTrackerTerminerEchec(t *testing.T) {
	tr := NewTracker()
	id, _ := tr.NouvelID("departs")

	tr.Terminer(id, false, "network failure", "LDAP unreachable")

	op := tr.Get(id)
	if op.Statut != StatutEchec {
		t.Errorf("status = %q, expected echec", op.Statut)
	}
	if op.Erreur != "LDAP unreachable" {
		t.Errorf("error = %q", op.Erreur)
	}
}

func TestTrackerListe(t *testing.T) {
	tr := NewTracker()

	_, _ = tr.NouvelID("import")
	id2, _ := tr.NouvelID("migration")

	liste := tr.Liste()
	if len(liste) != 2 {
		t.Errorf("list = %d operations, expected 2", len(liste))
	}
	if liste[0].ID != id2 {
		t.Errorf("first element = %q, expected %q (most recent first)", liste[0].ID, id2)
	}
}

func TestTrackerAnnulable(t *testing.T) {
	// Context not cancelled.
	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	if Annulable(ctx1) {
		t.Error("Annulable must return false on an active context")
	}

	// Context cancelled.
	ctx2, cancel := context.WithCancel(context.Background())
	cancel()
	if !Annulable(ctx2) {
		t.Error("Annulable must return true on a cancelled context")
	}
}

func TestTrackerGetInexistant(t *testing.T) {
	tr := NewTracker()
	if tr.Get("inexistant") != nil {
		t.Error("Get must return nil for an unknown ID")
	}
}
