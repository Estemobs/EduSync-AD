package audit

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/estemobs/EduSync-AD/internal/models"
)

// The published figures are in docs/BENCHMARKS.md, with the command.

func benchEntry(i int) models.ActionLogEntry {
	return models.ActionLogEntry{
		Timestamp:  fmt.Sprintf("2026-%02d-%02dT08:%02d:%02d", i%12+1, i%28+1, i%60, i/60%60),
		ActionType: "user_create",
		Compte:     fmt.Sprintf("pupil%05d", i),
		Resultat:   "success",
		Detail:     "benchmark",
	}
}

func openBench(b *testing.B) *Log {
	b.Helper()
	log, err := Open(filepath.Join(b.TempDir(), "audit.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = log.Close() })
	return log
}

func BenchmarkRecord(b *testing.B) {
	log := openBench(b)
	for i := 0; b.Loop(); i++ {
		if err := log.Record(benchEntry(i)); err != nil {
			b.Fatal(err)
		}
	}
}

// One account searched by name in a log of 50,000 lines.
func BenchmarkSearch50000(b *testing.B) {
	log := openBench(b)
	tx, err := log.db.Begin() // one transaction: only the search is measured
	if err != nil {
		b.Fatal(err)
	}
	for i := range 50_000 {
		e := benchEntry(i)
		if _, err := tx.Exec(`INSERT INTO actions (timestamp, action_type, compte, resultat, session_id, simulation, detail) VALUES (?, ?, ?, ?, 'bench', 0, ?)`,
			e.Timestamp, e.ActionType, e.Compte, e.Resultat, e.Detail); err != nil {
			b.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		found, err := log.List(Filter{Recherche: "pupil49999", Limit: 100})
		if err != nil || len(found) != 1 {
			b.Fatalf("want 1 line, got %d (%v)", len(found), err)
		}
	}
}
