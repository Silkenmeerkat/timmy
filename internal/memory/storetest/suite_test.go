package storetest_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/Silkenmeerkat/timmy/internal/memory"
	"github.com/Silkenmeerkat/timmy/internal/memory/storetest"
)

func TestSuiteOnSQLite(t *testing.T) {
	storetest.Run(t, func(t *testing.T) (*memory.Store, *storetest.Clock) {
		clk := storetest.NewClock()
		s, err := memory.Open(context.Background(), "sqlite://"+filepath.Join(t.TempDir(), "t.db"), clk)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s, clk
	})
}
