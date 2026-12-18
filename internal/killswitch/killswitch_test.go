package killswitch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

var at = time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)

func TestNotGroundedWhenNoLockFile(t *testing.T) {
	s := Switch{Dir: filepath.Join(t.TempDir(), ".timmy")}
	if st := s.Status(); st.Grounded {
		t.Fatalf("fresh state dir must not be grounded: %+v", st)
	}
}

func TestEngageThenStatusThenRelease(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", ".timmy")
	s := Switch{Dir: dir}
	if err := s.Engage("prod freeze", "user:sam", at); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatalf("lock file not written: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("lock file mode = %v, want 0600", info.Mode().Perm())
	}
	want := State{Grounded: true, Reason: "prod freeze", By: "user:sam", At: at}
	if diff := cmp.Diff(want, s.Status()); diff != "" {
		t.Fatalf("status (-want +got):\n%s", diff)
	}
	if err := s.Release(); err != nil {
		t.Fatal(err)
	}
	if s.Status().Grounded {
		t.Fatal("released switch must not be grounded")
	}
	if err := s.Release(); err != nil {
		t.Fatalf("releasing twice must be a no-op, got %v", err)
	}
}

func TestEngageIsIdempotentAndKeepsLatestReason(t *testing.T) {
	s := Switch{Dir: t.TempDir()}
	_ = s.Engage("first", "ci", at)
	_ = s.Engage("second", "ci", at.Add(time.Minute))
	if st := s.Status(); st.Reason != "second" || !st.At.Equal(at.Add(time.Minute)) {
		t.Fatalf("got %+v", st)
	}
}

func TestStatusFailsClosed(t *testing.T) {
	t.Run("corrupt file", func(t *testing.T) {
		s := Switch{Dir: t.TempDir()}
		_ = os.WriteFile(filepath.Join(s.Dir, FileName), []byte("{not json"), 0o600)
		st := s.Status()
		if !st.Grounded || !strings.Contains(st.Reason, "unreadable") {
			t.Fatalf("corrupt lock file must still ground Timmy: %+v", st)
		}
	})
	t.Run("lock path is a directory", func(t *testing.T) {
		s := Switch{Dir: t.TempDir()}
		_ = os.Mkdir(filepath.Join(s.Dir, FileName), 0o700)
		st := s.Status()
		if !st.Grounded || !strings.Contains(st.Reason, "unreadable") {
			t.Fatalf("unreadable lock must still ground Timmy: %+v", st)
		}
	})
	t.Run("empty file", func(t *testing.T) {
		s := Switch{Dir: t.TempDir()}
		_ = os.WriteFile(filepath.Join(s.Dir, FileName), nil, 0o600)
		if !s.Status().Grounded {
			t.Fatal("an empty lock file (e.g. `touch .timmy/GROUNDED`) must ground Timmy")
		}
	})
}

func TestEngageErrors(t *testing.T) {
	t.Run("state dir is a file", func(t *testing.T) {
		f := filepath.Join(t.TempDir(), "file")
		_ = os.WriteFile(f, nil, 0o600)
		if err := (Switch{Dir: f}).Engage("r", "a", at); err == nil {
			t.Fatal("expected error when the state dir is a regular file")
		}
	})
	t.Run("lock path is a directory", func(t *testing.T) {
		s := Switch{Dir: t.TempDir()}
		_ = os.Mkdir(filepath.Join(s.Dir, FileName), 0o700)
		if err := s.Engage("r", "a", at); err == nil {
			t.Fatal("expected error writing over a directory")
		}
	})
}

func TestReleaseError(t *testing.T) {
	s := Switch{Dir: t.TempDir()}
	lock := filepath.Join(s.Dir, FileName)
	_ = os.Mkdir(lock, 0o700)
	_ = os.WriteFile(filepath.Join(lock, "keep"), nil, 0o600)
	if err := s.Release(); err == nil {
		t.Fatal("expected error removing a non-empty directory")
	}
}

func TestStateMessage(t *testing.T) {
	st := State{Grounded: true, Reason: "prod freeze", By: "user:sam", At: at}
	msg := st.Message()
	for _, want := range []string{"grounded", "prod freeze", "user:sam", "timmy ungrounded"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message %q missing %q", msg, want)
		}
	}
	if (State{Grounded: true}).Message() == "" {
		t.Error("message without reason must still explain how to recover")
	}
}
