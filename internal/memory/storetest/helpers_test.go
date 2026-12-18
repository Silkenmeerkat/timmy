package storetest

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

type fakeTB struct{ failures []string }

func (f *fakeTB) Helper() {}
func (f *fakeTB) Fatalf(format string, args ...any) {
	f.failures = append(f.failures, fmt.Sprintf(format, args...))
}

func TestMustFailsOnError(t *testing.T) {
	f := &fakeTB{}
	must(f, nil)
	if len(f.failures) != 0 {
		t.Fatalf("nil error failed: %q", f.failures)
	}
	must(f, errors.New("boom"))
	if len(f.failures) != 1 || !strings.Contains(f.failures[0], "boom") {
		t.Fatalf("failures = %q", f.failures)
	}
}

func TestExpectFailsWhenFalse(t *testing.T) {
	f := &fakeTB{}
	expect(f, true, "no")
	expect(f, false, "bad %d", 7)
	if len(f.failures) != 1 || f.failures[0] != "bad 7" {
		t.Fatalf("failures = %q", f.failures)
	}
}

func TestSameFailsOnDifference(t *testing.T) {
	f := &fakeTB{}
	same(f, "thing", []int{1}, []int{1})
	same(f, "thing", []int{1}, []int{2})
	if len(f.failures) != 1 || !strings.HasPrefix(f.failures[0], "thing (-want +got)") {
		t.Fatalf("failures = %q", f.failures)
	}
}

func TestClockAdvances(t *testing.T) {
	c := NewClock()
	c.Advance(time.Hour)
	if !c.Now().Equal(Start.Add(time.Hour)) {
		t.Fatalf("now = %v", c.Now())
	}
}

func TestFloatComparerToleratesRounding(t *testing.T) {
	f := &fakeTB{}
	same(f, "close", 0.3, 0.1+0.2, cmpFloat)
	same(f, "far", 0.3, 0.31, cmpFloat)
	same(f, "far below", 0.3, 0.29, cmpFloat)
	if len(f.failures) != 2 {
		t.Fatalf("failures = %q", f.failures)
	}
}
