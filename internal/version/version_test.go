package version

import "testing"

func TestString(t *testing.T) {
	old, oldCommit := Version, Commit
	t.Cleanup(func() { Version, Commit = old, oldCommit })

	Version, Commit = "v0.1.0", "abc123"
	if got := String(); got != "timmy v0.1.0 (abc123)" {
		t.Fatalf("got %q", got)
	}
	if Name != "timmy" || Module != "github.com/Silkenmeerkat/timmy" {
		t.Fatalf("name constants changed: %q %q", Name, Module)
	}
}

func TestDefaultsForDevBuilds(t *testing.T) {
	if Version != "dev" || Commit != "none" {
		t.Fatalf("unstamped builds must report dev/none, got %q/%q", Version, Commit)
	}
}
