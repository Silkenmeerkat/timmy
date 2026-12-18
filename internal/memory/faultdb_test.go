package memory

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// errInjected is what the fault driver returns at the armed step.
var errInjected = errors.New("injected database failure")

// faultHooks records every statement and can fail the Nth database step
// (prepare, begin, commit or first row fetch).
type faultHooks struct {
	mu      sync.Mutex
	queries []string
	steps   int
	failAt  int // 0 = never
	fired   bool
}

func (h *faultHooks) step(query string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if query != "" {
		h.queries = append(h.queries, query)
	}
	h.steps++
	if h.failAt != 0 && h.steps == h.failAt {
		h.fired = true
		return errInjected
	}
	return nil
}

func (h *faultHooks) arm(n int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.steps, h.failAt, h.fired = 0, n, false
}

func (h *faultHooks) didFire() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.fired
}

func (h *faultHooks) log() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.queries...)
}

type faultConnector struct {
	drv driver.Driver
	dsn string
	h   *faultHooks
}

func (c faultConnector) Connect(context.Context) (driver.Conn, error) {
	inner, err := c.drv.Open(c.dsn)
	if err != nil {
		return nil, err
	}
	return &faultConn{Conn: inner, h: c.h}, nil
}

func (c faultConnector) Driver() driver.Driver { return c.drv }

type faultConn struct {
	driver.Conn
	h *faultHooks
}

func (c *faultConn) Prepare(q string) (driver.Stmt, error) {
	return c.PrepareContext(context.Background(), q)
}

func (c *faultConn) PrepareContext(ctx context.Context, q string) (driver.Stmt, error) {
	if err := c.h.step(q); err != nil {
		return nil, err
	}
	st, err := c.Conn.(driver.ConnPrepareContext).PrepareContext(ctx, q)
	if err != nil {
		return nil, err
	}
	return &faultStmt{Stmt: st, h: c.h}, nil
}

func (c *faultConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c *faultConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if err := c.h.step(""); err != nil {
		return nil, err
	}
	tx, err := c.Conn.(driver.ConnBeginTx).BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &faultTx{Tx: tx, h: c.h}, nil
}

type faultTx struct {
	driver.Tx
	h *faultHooks
}

func (t *faultTx) Commit() error {
	if err := t.h.step(""); err != nil {
		_ = t.Tx.Rollback()
		return err
	}
	return t.Tx.Commit()
}

type faultStmt struct {
	driver.Stmt
	h *faultHooks
}

func (s *faultStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	return s.Stmt.(driver.StmtExecContext).ExecContext(ctx, args)
}

func (s *faultStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := s.Stmt.(driver.StmtQueryContext).QueryContext(ctx, args)
	if err != nil {
		return nil, err
	}
	return &faultRows{Rows: rows, h: s.h}, nil
}

type faultRows struct {
	driver.Rows
	h       *faultHooks
	started bool
}

func (r *faultRows) Next(dest []driver.Value) error {
	if !r.started {
		r.started = true
		if err := r.h.step(""); err != nil {
			return err
		}
	}
	return r.Rows.Next(dest)
}

// newFaultStore opens a Store on a fresh SQLite file through the fault driver.
// The hooks are recording from the first migration statement and unarmed.
func newFaultDB(t *testing.T) (*sql.DB, *faultHooks) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fault.db")
	if err := ensureSQLiteFile(path); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", sqliteDSN(path))
	if err != nil {
		t.Fatal(err)
	}
	h := &faultHooks{}
	db := sql.OpenDB(faultConnector{drv: raw.Driver(), dsn: sqliteDSN(path), h: h})
	_ = raw.Close()
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db, h
}

func newFaultStore(t *testing.T) (*Store, *faultHooks, *testClock) {
	t.Helper()
	db, h := newFaultDB(t)
	clk := &testClock{now: t0}
	s, err := newStore(context.Background(), db, sqliteDialect, clk)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, h, clk
}

// sweepFailures runs op once per database step, failing that step each time,
// and asserts the injected error always surfaces (wrapped, never swallowed).
// setup prepares fresh state before each run. It returns how many steps op
// takes in total, so callers can assert the sweep really exercised something.
func sweepFailures(t *testing.T, setup func(*Store), op func(*Store) error) int {
	t.Helper()
	for n := 1; ; n++ {
		s, h, _ := newFaultStore(t)
		if setup != nil {
			setup(s)
		}
		h.arm(n)
		err := op(s)
		if !h.didFire() {
			if err != nil {
				t.Fatalf("op failed with nothing injected: %v", err)
			}
			return n - 1
		}
		if err == nil {
			t.Fatalf("failure injected at step %d was swallowed", n)
		}
		if !errors.Is(err, errInjected) {
			t.Fatalf("step %d: error %q does not wrap the injected failure", n, err)
		}
		if n > 200 {
			t.Fatal("op never finishes")
		}
	}
}

func queriesTouching(h *faultHooks, table string) []string {
	var out []string
	for _, q := range h.log() {
		if strings.Contains(q, table) {
			out = append(out, q)
		}
	}
	return out
}
