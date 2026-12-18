// Package memory is Timmy's long-term memory: scans, facts, findings with
// their history (first seen, times seen, fixed), stories, drafts, the LLM
// response cache, model-router outcomes, skill-eval results and the
// append-only audit log. It runs on SQLite (pure Go) or PostgreSQL through
// database/sql with one portable schema.
package memory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" database/sql driver
	_ "modernc.org/sqlite"             // registers the "sqlite" database/sql driver

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// dialect captures the only differences between the supported databases.
type dialect struct{ postgres bool }

var (
	sqliteDialect   = dialect{}
	postgresDialect = dialect{postgres: true}
)

// bind rewrites "?" placeholders to $1, $2, ... for PostgreSQL.
func (d dialect) bind(q string) string {
	if !d.postgres {
		return q
	}
	var b strings.Builder
	n := 0
	for _, r := range q {
		if r == '?' {
			n++
			b.WriteString("$" + strconv.Itoa(n))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// Store is the memory database.
type Store struct {
	db    *sql.DB
	d     dialect
	clock contracts.Clock
	audit *AuditLog

	// idMu serialises inserts that allocate "MAX(id)+1" keys, which keeps the
	// schema free of dialect-specific auto-increment syntax.
	idMu sync.Mutex
}

// Open connects to the database named by rawURL (sqlite://path, postgres://
// or postgresql://), applies pending migrations and returns the Store.
// SQLite files are created 0600 inside directories created 0700.
func Open(ctx context.Context, rawURL string, clock contracts.Clock) (*Store, error) {
	if clock == nil {
		return nil, errors.New("memory: clock must not be nil")
	}
	db, d, err := openDB(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	return newStore(ctx, db, d, clock)
}

func newStore(ctx context.Context, db *sql.DB, d dialect, clock contracts.Clock) (*Store, error) {
	ms, err := loadMigrations(migrationSource, migrationDir)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := migrate(ctx, db, d, ms, clock.Now().UnixNano()); err != nil {
		_ = db.Close()
		return nil, err
	}
	s := &Store{db: db, d: d, clock: clock}
	s.audit = &AuditLog{s: s}
	return s, nil
}

func openDB(ctx context.Context, rawURL string) (*sql.DB, dialect, error) {
	if path, ok := strings.CutPrefix(rawURL, "sqlite://"); ok {
		db, err := openSQLite(ctx, path)
		return db, sqliteDialect, err
	}
	if strings.HasPrefix(rawURL, "postgres://") || strings.HasPrefix(rawURL, "postgresql://") {
		db, err := openPostgres(ctx, rawURL)
		return db, postgresDialect, err
	}
	return nil, dialect{}, errors.New("memory: unsupported storage url scheme (want sqlite://, postgres:// or postgresql://)")
}

func openSQLite(ctx context.Context, path string) (*sql.DB, error) {
	if path == "" {
		return nil, errors.New("memory: sqlite path is empty")
	}
	if err := ensureSQLiteFile(path); err != nil {
		return nil, err
	}
	db, err := connect(ctx, "sqlite", sqliteDSN(path))
	if err != nil {
		return nil, fmt.Errorf("memory: open sqlite database: %w", err)
	}
	// One connection: SQLite serialises writers anyway and this avoids
	// SQLITE_BUSY between our own goroutines.
	db.SetMaxOpenConns(1)
	return db, nil
}

func openPostgres(ctx context.Context, rawURL string) (*sql.DB, error) {
	db, err := connect(ctx, "pgx", rawURL)
	if err != nil {
		return nil, fmt.Errorf("memory: open postgres: %w", redact(err, rawURL))
	}
	return db, nil
}

// connect opens a database and checks it is reachable.
func connect(ctx context.Context, driverName, dsn string) (*sql.DB, error) {
	db, err := sql.Open(driverName, dsn)
	if err != nil {
		return nil, err
	}
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// redact drops the connection string (which may hold a password) from err.
func redact(err error, rawURL string) error {
	return errors.New(strings.ReplaceAll(err.Error(), rawURL, "<url>"))
}

// Close releases the database.
func (s *Store) Close() error { return s.db.Close() }

// inTx runs fn in a transaction, committing when fn returns nil.
func inTx(ctx context.Context, db *sql.DB, fn func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// nextID returns the next integer key for table; callers hold s.idMu.
func nextID(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, table string) (int64, error) {
	var id int64
	err := q.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) + 1 FROM `+table).Scan(&id)
	return id, err
}

// scanner is the part of *sql.Rows row-decoders need.
type scanner interface{ Scan(dest ...any) error }

// queryer is implemented by *sql.DB and *sql.Tx.
type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// queryAll runs q (written with "?" placeholders) and decodes every row.
func queryAll[T any](ctx context.Context, q queryer, d dialect, query string, args []any, decode func(scanner) (T, error)) ([]T, error) {
	rows, err := q.QueryContext(ctx, d.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []T
	for rows.Next() {
		v, err := decode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// jsonMarshal is a seam so tests can force encoding failures.
var jsonMarshal = json.Marshal

func encodeJSON(v any) (string, error) {
	b, err := jsonMarshal(v)
	return string(b), err
}

func decodeJSON[T any](s string) (T, error) {
	var v T
	err := json.Unmarshal([]byte(s), &v)
	return v, err
}

// ensureSQLiteFile creates path (0600) and its parent directories (0700) when
// missing; an existing file keeps its mode.
func ensureSQLiteFile(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("memory: create state directory: %w", err)
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return fmt.Errorf("memory: create database file: %w", err)
	}
	return f.Close()
}

// sqliteDSN builds the modernc DSN for path with our pragmas.
func sqliteDSN(path string) string {
	u := url.URL{Scheme: "file", Opaque: (&url.URL{Path: path}).EscapedPath(), RawQuery: "_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"}
	return u.String()
}
