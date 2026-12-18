package memory

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestOpenSQLiteCreatesPrivateFileAndDir(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "deeper", "timmy.db")
	s, err := Open(context.Background(), "sqlite://"+path, &testClock{now: t0})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for dir, want := range map[string]os.FileMode{filepath.Dir(path): 0o700, filepath.Dir(filepath.Dir(path)): 0o700} {
		fi, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != want {
			t.Errorf("%s mode = %v, want %v", dir, fi.Mode().Perm(), want)
		}
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("db mode = %v, want 0600", fi.Mode().Perm())
	}
}

func TestOpenKeepsExistingFileMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "timmy.db")
	if err := os.WriteFile(path, nil, 0o640); err != nil {
		t.Fatal(err)
	}
	s, err := Open(context.Background(), "sqlite://"+path, &testClock{now: t0})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	fi, _ := os.Stat(path)
	if fi.Mode().Perm() != 0o640 {
		t.Errorf("existing file mode changed to %v", fi.Mode().Perm())
	}
}

func TestOpenRejectsBadURLs(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	dirAsFile := t.TempDir()
	tests := []struct {
		name, url, want string
	}{
		{"unsupported scheme", "mysql://x", "unsupported"},
		{"empty sqlite path", "sqlite://", "empty"},
		{"parent is a file", "sqlite://" + filepath.Join(blocker, "sub", "x.db"), "create"},
		{"path is a directory", "sqlite://" + dirAsFile, "open"},
		{"postgres unreachable", "postgres://u:p@127.0.0.1:1/db?connect_timeout=1", "open postgres"},
		{"postgresql scheme", "postgresql://u:p@127.0.0.1:1/db?connect_timeout=1", "open postgres"},
		{"postgres bad url", "postgres://u:p@127.0.0.1:notaport/db", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Open(context.Background(), tt.url, &testClock{now: t0})
			if err == nil {
				t.Fatal("expected error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %q does not contain %q", err, tt.want)
			}
			if strings.Contains(err.Error(), "u:p") {
				t.Errorf("error leaks credentials: %v", err)
			}
		})
	}
}

func TestOpenNilClock(t *testing.T) {
	_, err := Open(context.Background(), "sqlite://"+filepath.Join(t.TempDir(), "x.db"), nil)
	if err == nil {
		t.Fatal("expected error for nil clock")
	}
}

func TestMigrationsAreIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "timmy.db")
	for range 3 {
		s, err := Open(context.Background(), "sqlite://"+path, &testClock{now: t0})
		if err != nil {
			t.Fatal(err)
		}
		var n int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != len(mustMigrations(t)) {
			t.Errorf("schema_migrations rows = %d, want %d", n, len(mustMigrations(t)))
		}
		_ = s.Close()
	}
}

func TestMigrationsCreateEveryTable(t *testing.T) {
	s, _ := newTestStore(t)
	for _, table := range []string{"scans", "facts", "findings", "stories", "drafts", "audit_events", "llm_cache", "router_outcomes", "skill_evals"} {
		if _, err := s.db.Exec(`SELECT COUNT(*) FROM ` + table); err != nil {
			t.Errorf("table %s: %v", table, err)
		}
	}
}

func TestCloseTwiceIsAnError(t *testing.T) {
	s, _ := newTestStore(t)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartScan(context.Background()); err == nil {
		t.Fatal("StartScan on closed store should fail")
	}
}

func TestDialectBind(t *testing.T) {
	const q = `SELECT a FROM t WHERE b = ? AND c = ? AND d = ?`
	if got := sqliteDialect.bind(q); got != q {
		t.Errorf("sqlite bind changed the query: %s", got)
	}
	want := `SELECT a FROM t WHERE b = $1 AND c = $2 AND d = $3`
	if got := postgresDialect.bind(q); got != want {
		t.Errorf("postgres bind = %s, want %s", got, want)
	}
}

func TestConnectUnknownDriver(t *testing.T) {
	if _, err := connect(context.Background(), "no-such-driver", "x"); err == nil {
		t.Fatal("expected error")
	}
}

func TestOpenFailsWhenMigrationsCannotLoadOrApply(t *testing.T) {
	orig := migrationSource
	defer func() { migrationSource = orig }()
	url := func() string { return "sqlite://" + filepath.Join(t.TempDir(), "x.db") }

	migrationSource = fstest.MapFS{}
	if _, err := Open(context.Background(), url(), &testClock{now: t0}); err == nil {
		t.Error("missing migrations accepted")
	}
	migrationSource = fstest.MapFS{migrationDir + "/0001_bad.sql": {Data: []byte("NOT SQL;")}}
	if _, err := Open(context.Background(), url(), &testClock{now: t0}); err == nil || !strings.Contains(err.Error(), "0001_bad") {
		t.Errorf("bad migration: err = %v", err)
	}
}

func TestMigrateFailuresSurface(t *testing.T) {
	ms := mustMigrations(t)
	for n := 1; ; n++ {
		db, h := newFaultDB(t)
		h.arm(n)
		err := migrate(context.Background(), db, sqliteDialect, ms, 1)
		if !h.didFire() {
			if err != nil {
				t.Fatalf("migrate failed with nothing injected: %v", err)
			}
			if n < 5 {
				t.Fatalf("migrate took only %d steps", n)
			}
			return
		}
		if !errors.Is(err, errInjected) {
			t.Fatalf("step %d: err = %v, want the injected failure", n, err)
		}
	}
}

func TestOpenRejectsFileThatIsNotADatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "garbage.db")
	if err := os.WriteFile(path, []byte(strings.Repeat("this is not sqlite. ", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Open(context.Background(), "sqlite://"+path, &testClock{now: t0})
	if err == nil || !strings.Contains(err.Error(), "open sqlite database") {
		t.Fatalf("err = %v", err)
	}
}
