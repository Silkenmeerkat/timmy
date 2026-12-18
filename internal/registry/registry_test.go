package registry

import (
	"fmt"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func mustPanic(t *testing.T, want string, f func()) {
	t.Helper()
	defer func() {
		if r := recover(); r != want {
			t.Fatalf("panic = %v, want %q", r, want)
		}
	}()
	f()
}

func TestRegisterAndGet(t *testing.T) {
	r := New[int]()
	r.Register("b", 2)
	r.Register("a", 1)
	if v, ok := r.Get("a"); !ok || v != 1 {
		t.Fatalf("Get(a) = %v %v", v, ok)
	}
	if v, ok := r.Get("missing"); ok || v != 0 {
		t.Fatalf("Get(missing) = %v %v, want zero,false", v, ok)
	}
	if diff := cmp.Diff([]string{"a", "b"}, r.Names()); diff != "" {
		t.Fatalf("Names (-want +got):\n%s", diff)
	}
	names := r.Names()
	names[0] = "x"
	if r.Names()[0] != "a" {
		t.Fatal("Names must return a fresh slice")
	}
	if r.Len() != 2 {
		t.Fatalf("Len = %d", r.Len())
	}
}

func TestRegisterPanics(t *testing.T) {
	r := New[string]()
	r.Register("aws", "x")
	mustPanic(t, `registry: duplicate registration of "aws"`, func() { r.Register("aws", "y") })
	mustPanic(t, "registry: empty name", func() { r.Register("", "y") })
	if v, _ := r.Get("aws"); v != "x" {
		t.Fatal("a rejected duplicate must not replace the original")
	}
}

func TestConcurrentRegister(t *testing.T) {
	r := New[int]()
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Go(func() {
			r.Register(fmt.Sprintf("n%02d", i), i)
			_ = r.Names()
		})
	}
	wg.Wait()
	if r.Len() != 50 {
		t.Fatalf("Len = %d", r.Len())
	}
}
