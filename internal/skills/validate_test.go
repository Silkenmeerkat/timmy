package skills

import (
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func TestValidatorTimeoutConstant(t *testing.T) {
	if ValidatorTimeout != 5*time.Second {
		t.Fatalf("ValidatorTimeout = %v, want 5s", ValidatorTimeout)
	}
}

func TestValidateRunsRegisteredValidator(t *testing.T) {
	RegisterValidator("test-skill-registered", func(output any) []string {
		if output == "ok" {
			return nil
		}
		return []string{"output must be \"ok\", got something else"}
	})
	l := NewLoader()
	if got := l.Validate("test-skill-registered", "ok"); len(got) != 0 {
		t.Errorf("valid output produced %v", got)
	}
	want := []string{"output must be \"ok\", got something else"}
	if diff := cmp.Diff(want, l.Validate("test-skill-registered", "bad")); diff != "" {
		t.Errorf("messages (-want +got):\n%s", diff)
	}
}

func TestRegisterValidatorPanicsOnDuplicate(t *testing.T) {
	RegisterValidator("test-skill-dup", func(any) []string { return nil })
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("duplicate registration must panic")
		}
	}()
	RegisterValidator("test-skill-dup", func(any) []string { return nil })
}

func TestValidateFailsClosedWithoutValidator(t *testing.T) {
	got := NewLoader().Validate("test-skill-unregistered", "x")
	if len(got) != 1 || !strings.Contains(got[0], `skill "test-skill-unregistered"`) || !strings.Contains(got[0], "no validator") {
		t.Fatalf("messages = %v", got)
	}
}

func TestValidateTimesOut(t *testing.T) {
	l := NewLoader()
	release := make(chan struct{})
	defer close(release)
	l.lookup = func(string) (Validator, bool) {
		return func(any) []string { <-release; return nil }, true
	}
	l.timeout = 20 * time.Millisecond
	got := l.Validate("slow", "x")
	if len(got) != 1 || !strings.Contains(got[0], `validator for skill "slow"`) || !strings.Contains(got[0], "20ms") || !strings.Contains(got[0], "pure schema check") {
		t.Fatalf("messages = %v", got)
	}
}

func TestValidateContainsPanics(t *testing.T) {
	l := NewLoader()
	l.lookup = func(string) (Validator, bool) {
		return func(any) []string { panic("boom") }, true
	}
	got := l.Validate("panicky", "x")
	if len(got) != 1 || !strings.Contains(got[0], `validator for skill "panicky" panicked`) || !strings.Contains(got[0], "boom") {
		t.Fatalf("messages = %v", got)
	}
}
