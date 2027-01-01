package audit

import (
	"testing"
	"time"
)

// TestPlannedDeletionsFromV1 reads lines with the NULL columns that 1.x could
// leave, and applies the default delay to them.
func TestPlannedDeletionsFromV1(t *testing.T) {
	l, _ := ouvrirJournal(t)
	if _, err := l.db.Exec(`INSERT INTO pending_deletions (user_dn, sam_account_name, moved_at, session_id)
		VALUES ('CN=Old,OU=Archive', 'old', '2026-01-01T00:00:00Z', 's')`); err != nil {
		t.Fatal(err)
	}
	if _, err := l.db.Exec(`UPDATE pending_deletions SET nom_complet = NULL, delai_jours = NULL`); err != nil {
		t.Fatal(err)
	}
	list, err := l.ListPendingDeletions()
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v, err %v", list, err)
	}
	due, err := list[0].DueAt(45)
	if want := time.Date(2026, 2, 15, 0, 0, 0, 0, time.UTC); err != nil || !due.Equal(want) {
		t.Errorf("due = %v, err %v, want %v", due, err, want)
	}
}

func TestPlannedDeletionReplacedThenRemoved(t *testing.T) {
	l, _ := ouvrirJournal(t)
	for _, days := range []int{10, 60} {
		if err := l.RecordPendingDeletion("CN=A,OU=Archive", "a", "A", "s", days); err != nil {
			t.Fatal(err)
		}
	}
	list, err := l.ListPendingDeletions()
	if err != nil || len(list) != 1 || list[0].DelaiJours != 60 {
		t.Fatalf("list = %+v, err %v", list, err)
	}
	if err := l.RemovePendingDeletion(list[0].ID); err != nil {
		t.Fatal(err)
	}
	if list, _ = l.ListPendingDeletions(); len(list) != 0 {
		t.Errorf("still listed: %+v", list)
	}
}

func TestDueAtRejectsUnreadableDate(t *testing.T) {
	if _, err := (PendingDeletion{MovedAt: "soon"}).DueAt(30); err == nil {
		t.Error("an unreadable date must never make an account due")
	}
}
