//go:build integration

package integration

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/Silkenmeerkat/timmy/internal/memory"
	"github.com/Silkenmeerkat/timmy/internal/memory/storetest"
	"github.com/Silkenmeerkat/timmy/test/integration/harness"
)

var dbCounter atomic.Int64

// postgresAdmin starts a Postgres container and returns its connection URL.
func postgresURL(t *testing.T) string {
	t.Helper()
	harness.RequireDocker(t)
	ctx := context.Background()
	c, err := postgres.Run(ctx, "postgres:16-alpine",
		postgres.WithDatabase("postgres"), postgres.WithUsername("timmy"), postgres.WithPassword("timmy"),
		postgres.BasicWaitStrategies(),
		testcontainers.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").WithOccurrence(2).WithStartupTimeout(90*time.Second)))
	if err != nil {
		t.Fatalf("start postgres: %v", err)
	}
	t.Cleanup(func() { _ = testcontainers.TerminateContainer(c) })
	u, err := c.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// freshDatabaseURL creates an empty database on the server behind adminURL.
func freshDatabaseURL(t *testing.T, adminURL string) string {
	t.Helper()
	admin, err := sql.Open("pgx", adminURL)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	name := fmt.Sprintf("t%d", dbCounter.Add(1))
	if _, err := admin.Exec("CREATE DATABASE " + name); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(adminURL)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return u.String()
}

func openMemory(t *testing.T, dbURL string) (*memory.Store, *storetest.Clock) {
	t.Helper()
	clk := storetest.NewClock()
	s, err := memory.Open(context.Background(), dbURL, clk)
	if err != nil {
		t.Fatalf("open %s: %v", dbURL, err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, clk
}

// The same behaviour suite passes on SQLite and on Postgres: the schema is portable.
func TestMemorySuiteSQLiteAndPostgres(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		storetest.Run(t, func(t *testing.T) (*memory.Store, *storetest.Clock) {
			return openMemory(t, "sqlite://"+filepath.Join(t.TempDir(), "timmy.db"))
		})
	})
	t.Run("postgres", func(t *testing.T) {
		admin := postgresURL(t)
		storetest.Run(t, func(t *testing.T) (*memory.Store, *storetest.Clock) {
			return openMemory(t, freshDatabaseURL(t, admin))
		})
	})
	t.Run("postgresql scheme and reopen is idempotent", func(t *testing.T) {
		admin := postgresURL(t)
		dbURL := freshDatabaseURL(t, admin)
		s, _ := openMemory(t, dbURL)
		if _, err := s.StartScan(context.Background()); err != nil {
			t.Fatal(err)
		}
		_ = s.Close()
		s2, _ := openMemory(t, "postgresql"+dbURL[len("postgres"):])
		scan, err := s2.LatestScan(context.Background())
		if err != nil || scan.ID != 1 {
			t.Fatalf("after reopen: %+v, %v", scan, err)
		}
	})
}
