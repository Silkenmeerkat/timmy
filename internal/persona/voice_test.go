package persona

import (
	"errors"
	"strings"
	"testing"

	"github.com/Silkenmeerkat/timmy/internal/skills"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

const fakeAttitudes = `# Attitudes

Intro text that belongs to no level.

## Level 1: smirk

Smirk body.
More smirk.

## Level 2: brat

Brat body.

## Level 3: tantrum

Tantrum body.
`

type fakeLoader struct {
	files map[string]string
	err   error
	calls []string
}

func (f *fakeLoader) List() []skills.SkillMeta { return nil }
func (f *fakeLoader) ForJob(contracts.JobType) (skills.LoadedSkill, error) {
	return skills.LoadedSkill{}, errors.New("unused")
}
func (f *fakeLoader) ReadFile(skill, rel string) (string, error) {
	f.calls = append(f.calls, skill+"/"+rel)
	if f.err != nil {
		return "", f.err
	}
	s, ok := f.files[rel]
	if !ok {
		return "", errors.New("no such file " + rel)
	}
	return s, nil
}
func (f *fakeLoader) Validate(string, any) []string { return nil }

func newFake() *fakeLoader {
	return &fakeLoader{files: map[string]string{
		"ATTITUDES.md": fakeAttitudes,
		"SERIOUS.md":   "Serious guide.",
	}}
}

func TestGuideAttitudeZeroLoadsNothing(t *testing.T) {
	l := newFake()
	g, err := Voice{Loader: l}.Guide(0, false)
	if err != nil {
		t.Fatal(err)
	}
	if g.Active || g.Text != "" {
		t.Errorf("attitude 0 guide = %+v, want inactive and empty", g)
	}
	if len(l.calls) != 0 {
		t.Errorf("loader called at attitude 0: %v", l.calls)
	}
	g, err = Voice{Loader: l}.Guide(0, true)
	if err != nil || g.Active || len(l.calls) != 0 {
		t.Errorf("serious at attitude 0 should also be silent: %+v %v %v", g, err, l.calls)
	}
}

func TestGuideSections(t *testing.T) {
	want := map[int]string{
		1: "Smirk body.\nMore smirk.",
		2: "Brat body.",
		3: "Tantrum body.",
	}
	for att, body := range want {
		l := newFake()
		g, err := Voice{Loader: l}.Guide(att, false)
		if err != nil {
			t.Fatalf("attitude %d: %v", att, err)
		}
		if !g.Active || g.Attitude != att || g.Serious {
			t.Errorf("attitude %d guide = %+v", att, g)
		}
		if !strings.Contains(g.Text, body) {
			t.Errorf("attitude %d text = %q, want it to contain %q", att, g.Text, body)
		}
		for other, ob := range want {
			if other != att && strings.Contains(g.Text, ob) {
				t.Errorf("attitude %d text leaks section %d", att, other)
			}
		}
		if len(l.calls) != 1 || l.calls[0] != SkillName+"/"+AttitudesFile {
			t.Errorf("calls = %v", l.calls)
		}
	}
}

func TestGuideSeriousUsesSeriousFile(t *testing.T) {
	l := newFake()
	g, err := Voice{Loader: l}.Guide(3, true)
	if err != nil {
		t.Fatal(err)
	}
	if g.Text != "Serious guide." || !g.Serious || !g.Active || g.Attitude != 3 {
		t.Errorf("guide = %+v", g)
	}
	if len(l.calls) != 1 || l.calls[0] != SkillName+"/"+SeriousFile {
		t.Errorf("calls = %v", l.calls)
	}
}

func TestGuideErrors(t *testing.T) {
	t.Run("out of range", func(t *testing.T) {
		for _, a := range []int{-1, 4} {
			if _, err := (Voice{Loader: newFake()}).Guide(a, false); err == nil || !strings.Contains(err.Error(), "attitude") {
				t.Errorf("attitude %d: err = %v", a, err)
			}
		}
	})
	t.Run("loader error", func(t *testing.T) {
		boom := errors.New("boom")
		l := &fakeLoader{err: boom}
		if _, err := (Voice{Loader: l}).Guide(1, false); !errors.Is(err, boom) {
			t.Errorf("err = %v, want wrapping boom", err)
		}
		if _, err := (Voice{Loader: l}).Guide(1, true); !errors.Is(err, boom) {
			t.Errorf("serious err = %v, want wrapping boom", err)
		}
	})
	t.Run("missing section", func(t *testing.T) {
		l := newFake()
		l.files["ATTITUDES.md"] = "## Level 1: smirk\n\nonly one\n"
		_, err := Voice{Loader: l}.Guide(2, false)
		if err == nil || !strings.Contains(err.Error(), "Level 2") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("empty section", func(t *testing.T) {
		l := newFake()
		l.files["ATTITUDES.md"] = "## Level 1: smirk\n\n## Level 2: brat\nx\n"
		if _, err := (Voice{Loader: l}).Guide(1, false); err == nil {
			t.Error("empty section should be an error")
		}
	})
}

func TestEffectiveAttitude(t *testing.T) {
	// Serious findings never get more than plain language, but the persona
	// skill stays on (level >= 1) so the plain-language rules are applied.
	if got := AttitudeName(1); got != "smirk" {
		t.Errorf("AttitudeName(1) = %q", got)
	}
	for att, want := range map[int]string{0: "report-card", 1: "smirk", 2: "brat", 3: "tantrum", 9: ""} {
		if got := AttitudeName(att); got != want {
			t.Errorf("AttitudeName(%d) = %q, want %q", att, got, want)
		}
	}
}
