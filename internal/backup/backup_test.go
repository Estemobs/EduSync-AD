package backup

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestSnapshotSQLiteFileCopiesOpenDatabase(t *testing.T) {
	// '#' and '?' in the folder name must not break the SQLite URI.
	dossier := filepath.Join(t.TempDir(), "données #1 ?")
	if err := os.MkdirAll(dossier, 0o700); err != nil {
		t.Fatal(err)
	}
	chemin := filepath.Join(dossier, "journal.db")
	db, err := sql.Open("sqlite", sqliteURI(chemin, ""))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE actions (id INTEGER PRIMARY KEY, detail TEXT);
		INSERT INTO actions (detail) VALUES ('a'), ('b'), ('c');`); err != nil {
		t.Fatal(err)
	}

	// The database stays open, as the application keeps its journal open.
	octets, err := snapshotSQLiteFile(chemin)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	copie := filepath.Join(t.TempDir(), "copie.db")
	if err := os.WriteFile(copie, octets, 0o600); err != nil {
		t.Fatal(err)
	}
	db2, err := sql.Open("sqlite", "file:"+copie+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	var n int
	if err := db2.QueryRow("SELECT COUNT(*) FROM actions").Scan(&n); err != nil {
		t.Fatalf("lecture de la copie: %v", err)
	}
	if n != 3 {
		t.Fatalf("copie : %d lignes, attendu 3", n)
	}
}

func TestSqliteURIWindowsPath(t *testing.T) {
	if got := sqliteURI(`C:/Users/a b/journal.db`, "mode=ro"); got != "file:///C:/Users/a%20b/journal.db?mode=ro" {
		t.Errorf("URI = %s", got)
	}
}
