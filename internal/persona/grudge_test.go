package persona

import (
	"strings"
	"testing"
)

func TestEscalate(t *testing.T) {
	const line = "Your backups are a rumor. Set retention to 7 days."
	tests := []struct {
		times    int
		contains []string
		same     bool
	}{
		{times: -1, same: true},
		{times: 0, same: true},
		{times: 1, same: true},
		{times: 2, contains: []string{"Again.", "2 times"}},
		{times: 3, contains: []string{"Again.", "3 times"}},
		{times: 4, contains: []string{"AGAIN.", "4 times", "writing this down"}},
		{times: 12, contains: []string{"AGAIN.", "12 times"}},
	}
	for _, tc := range tests {
		got := Escalate(line, tc.times)
		if tc.same {
			if got != line {
				t.Errorf("times=%d: got %q, want unchanged", tc.times, got)
			}
			continue
		}
		if !strings.Contains(got, line) {
			t.Errorf("times=%d: %q lost the original line", tc.times, got)
		}
		for _, w := range tc.contains {
			if !strings.Contains(got, w) {
				t.Errorf("times=%d: %q lacks %q", tc.times, got, w)
			}
		}
		if vs := Lint(got, false); len(vs) != 0 {
			t.Errorf("times=%d: escalated line violates lint: %v", tc.times, vs)
		}
	}
	if strings.Contains(Escalate(line, 3), "AGAIN") || strings.Contains(Escalate(line, 3), "writing this down") {
		t.Error("times=3 must be milder than times=4")
	}
}

func TestEscalateGetsLouder(t *testing.T) {
	const line = "x."
	if len(Escalate(line, 4)) <= len(Escalate(line, 2)) {
		t.Error("more sightings should be longer and louder")
	}
}
