package memory

import (
	"context"
	"database/sql"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

func mustMigrations(t *testing.T) []migration {
	t.Helper()
	ms, err := loadMigrations(migrationFS, migrationDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) == 0 {
		t.Fatal("no migrations embedded")
	}
	return ms
}

func memDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file::memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestLoadMigrationsSortsAndSplits(t *testing.T) {
	fsys := fstest.MapFS{
		"m/0002_b.sql": {Data: []byte("CREATE TABLE b (x INT);\nCREATE TABLE c (x INT);\n")},
		"m/0001_a.sql": {Data: []byte("CREATE TABLE a (x INT);")},
		"m/notes.txt":  {Data: []byte("ignored")},
	}
	ms, err := loadMigrations(fsys, "m")
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 2 || ms[0].version != "0001_a" || ms[1].version != "0002_b" {
		t.Fatalf("unexpected migrations: %+v", ms)
	}
	if len(ms[1].statements) != 2 || ms[1].statements[1] != "CREATE TABLE c (x INT)" {
		t.Errorf("statements = %q", ms[1].statements)
	}
}

func TestLoadMigrationsMissingDir(t *testing.T) {
	if _, err := loadMigrations(fstest.MapFS{}, "nope"); err == nil {
		t.Fatal("expected error")
	}
}

func TestMigrateAppliesOnceAndRecords(t *testing.T) {
	db := memDB(t)
	ms := []migration{{version: "0001_a", statements: []string{"CREATE TABLE a (x INT)", "INSERT INTO a VALUES (1)"}}}
	for range 2 {
		if err := migrate(context.Background(), db, sqliteDialect, ms, 42); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM a`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("a rows = %d, err %v (migration ran twice?)", n, err)
	}
	var at int64
	if err := db.QueryRow(`SELECT applied_at FROM schema_migrations WHERE version='0001_a'`).Scan(&at); err != nil || at != 42 {
		t.Fatalf("applied_at = %d, err %v", at, err)
	}
}

func TestMigrateIsTransactional(t *testing.T) {
	db := memDB(t)
	ms := []migration{{version: "0001_bad", statements: []string{"CREATE TABLE a (x INT)", "THIS IS NOT SQL"}}}
	err := migrate(context.Background(), db, sqliteDialect, ms, 1)
	if err == nil || !strings.Contains(err.Error(), "0001_bad") {
		t.Fatalf("err = %v, want mention of migration", err)
	}
	if _, err := db.Exec(`SELECT * FROM a`); err == nil {
		t.Error("table a survived a failed migration")
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n)
	if n != 0 {
		t.Errorf("failed migration was recorded")
	}
}

func TestMigrateAppliesOnlyNewMigrations(t *testing.T) {
	db := memDB(t)
	first := []migration{{version: "0001_a", statements: []string{"CREATE TABLE a (x INT)"}}}
	second := append(slices.Clone(first), migration{version: "0002_b", statements: []string{"CREATE TABLE b (x INT)"}})
	if err := migrate(context.Background(), db, sqliteDialect, first, 1); err != nil {
		t.Fatal(err)
	}
	if err := migrate(context.Background(), db, sqliteDialect, second, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT * FROM b`); err != nil {
		t.Fatal(err)
	}
}

func TestLoadMigrationsUnreadableEntry(t *testing.T) {
	fsys := fstest.MapFS{"m/0001_dir.sql": {Mode: fs.ModeDir | 0o755}}
	if _, err := loadMigrations(fsys, "m"); err == nil {
		t.Fatal("expected a read error")
	}
}
