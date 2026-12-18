package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func skillFile(name, desc, body string) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte("---\nname: " + name + "\ndescription: " + desc + "\n---\n" + body)}
}

// builtinFS holds the four job skills plus a contributor skill.
func builtinFS() fstest.MapFS {
	return fstest.MapFS{
		"ranking-resilience-findings/SKILL.md": skillFile("ranking-resilience-findings", "Ranks. Use when ranking.", "rank body\n"),
		"writing-timmy-voice/SKILL.md":         skillFile("writing-timmy-voice", "Voice. Use when voicing.", "voice body\n"),
		"drafting-chaos-experiments/SKILL.md":  skillFile("drafting-chaos-experiments", "Drafts. Use when drafting.", "draft body\n"),
		"writing-remediations/SKILL.md":        skillFile("writing-remediations", "Fixes. Use when fixing.", "fix body\n"),
		"authoring-timmy-checks/SKILL.md":      skillFile("authoring-timmy-checks", "Authors. Use when authoring.", "author body\n"),
	}
}

func TestJobSkillMapping(t *testing.T) {
	want := map[contracts.JobType]string{
		contracts.JobRankFindings:    "ranking-resilience-findings",
		contracts.JobChainStories:    "ranking-resilience-findings",
		contracts.JobPersonaVoice:    "writing-timmy-voice",
		contracts.JobDraftExperiment: "drafting-chaos-experiments",
		contracts.JobRemediation:     "writing-remediations",
	}
	for _, job := range contracts.AllJobTypes() {
		got, ok := SkillForJob(job)
		if !ok || got != want[job] {
			t.Errorf("SkillForJob(%s) = %q, %v; want %q", job, got, ok, want[job])
		}
	}
	if _, ok := SkillForJob("nonsense"); ok {
		t.Error("unknown job must have no skill")
	}
	if diff := cmp.Diff([]contracts.JobType{contracts.JobRankFindings, contracts.JobChainStories}, JobsOf("ranking-resilience-findings")); diff != "" {
		t.Errorf("JobsOf (-want +got):\n%s", diff)
	}
	if got := JobsOf("authoring-timmy-checks"); len(got) != 0 {
		t.Errorf("contributor skill must have no jobs, got %v", got)
	}
}

func TestListIsFrontmatterOnlySortedAndSkipsBrokenSkills(t *testing.T) {
	fsys := builtinFS()
	fsys["broken/SKILL.md"] = &fstest.MapFile{Data: []byte("no frontmatter")}
	fsys["not-a-skill/README.md"] = &fstest.MapFile{Data: []byte("x")}
	fsys["README.md"] = &fstest.MapFile{Data: []byte("x")}
	l := NewLoader(Source{Label: "embedded", FS: fsys})

	var names []string
	jobs := map[string]contracts.JobType{}
	for _, m := range l.List() {
		names = append(names, m.Name)
		jobs[m.Name] = m.Job
		if m.Dir != m.Name {
			t.Errorf("Dir = %q, want %q", m.Dir, m.Name)
		}
	}
	want := []string{"authoring-timmy-checks", "drafting-chaos-experiments", "ranking-resilience-findings", "writing-remediations", "writing-timmy-voice"}
	if diff := cmp.Diff(want, names); diff != "" {
		t.Errorf("names (-want +got):\n%s", diff)
	}
	if jobs["ranking-resilience-findings"] != contracts.JobRankFindings || jobs["authoring-timmy-checks"] != "" {
		t.Errorf("jobs = %v", jobs)
	}
	for _, m := range l.List() {
		if m.Name == "writing-timmy-voice" && m.Description != "Voice. Use when voicing." {
			t.Errorf("description = %q", m.Description)
		}
	}
}

func TestLaterSourcesOverrideEarlier(t *testing.T) {
	extra := fstest.MapFS{"writing-timmy-voice/SKILL.md": skillFile("writing-timmy-voice", "Override. Use when overriding.", "override body\n")}
	l := NewLoader(Source{Label: "embedded", FS: builtinFS()}, Source{Label: "extra", FS: extra})
	got, err := l.ForJob(contracts.JobPersonaVoice)
	if err != nil {
		t.Fatal(err)
	}
	if got.Body != "override body\n" || got.Meta.Description != "Override. Use when overriding." {
		t.Fatalf("loaded %+v", got)
	}
	if n := len(l.List()); n != 5 {
		t.Errorf("List has %d skills, want 5 (no duplicates)", n)
	}
}

func TestForJobLoadsDeterministicallyAndErrorsClearly(t *testing.T) {
	l := NewLoader(Source{Label: "embedded", FS: builtinFS()})
	for job, wantBody := range map[contracts.JobType]string{
		contracts.JobRankFindings:    "rank body\n",
		contracts.JobChainStories:    "rank body\n",
		contracts.JobPersonaVoice:    "voice body\n",
		contracts.JobDraftExperiment: "draft body\n",
		contracts.JobRemediation:     "fix body\n",
	} {
		got, err := l.ForJob(job)
		if err != nil {
			t.Fatalf("ForJob(%s): %v", job, err)
		}
		if got.Body != wantBody {
			t.Errorf("ForJob(%s).Body = %q, want %q", job, got.Body, wantBody)
		}
	}

	if _, err := l.ForJob("nonsense"); err == nil || !strings.Contains(err.Error(), `unknown job type "nonsense"`) {
		t.Errorf("unknown job error = %v", err)
	}

	empty := NewLoader(Source{Label: "embedded", FS: fstest.MapFS{}})
	_, err := empty.ForJob(contracts.JobRemediation)
	if err == nil || !strings.Contains(err.Error(), `skill "writing-remediations"`) || !strings.Contains(err.Error(), "remediation") {
		t.Errorf("missing skill error = %v", err)
	}
}

func TestAlwaysInlineMarker(t *testing.T) {
	body := "# Skill\n\n- [SEVERITY.md](SEVERITY.md) <!-- timmy:always-inline -->\n- [CHAINING.md](CHAINING.md)\n- [docs](https://example.com/x.md) <!-- timmy:always-inline -->\n- [dup](SEVERITY.md) <!-- timmy:always-inline -->\n"
	fsys := builtinFS()
	fsys["ranking-resilience-findings/SKILL.md"] = skillFile("ranking-resilience-findings", "d. Use when x.", body)
	l := NewLoader(Source{Label: "embedded", FS: fsys})
	got, err := l.ForJob(contracts.JobRankFindings)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{"SEVERITY.md"}, got.AlwaysInline); diff != "" {
		t.Errorf("AlwaysInline (-want +got):\n%s", diff)
	}
	if strings.Contains(got.Body, "timmy:always-inline") {
		t.Errorf("marker must be stripped from body:\n%s", got.Body)
	}
	if !strings.Contains(got.Body, "- [SEVERITY.md](SEVERITY.md)\n") {
		t.Errorf("body should keep the link without trailing space:\n%q", got.Body)
	}
}

func TestLoadByName(t *testing.T) {
	l := NewLoader(Source{Label: "embedded", FS: builtinFS()})
	got, err := l.Load("authoring-timmy-checks")
	if err != nil || got.Body != "author body\n" || got.Meta.Job != "" {
		t.Fatalf("Load = %+v, %v", got, err)
	}
	if _, err := l.Load("nope"); err == nil || !strings.Contains(err.Error(), `skill "nope" not found`) {
		t.Errorf("err = %v", err)
	}
}

func TestLoadReportsBrokenFrontmatter(t *testing.T) {
	fsys := builtinFS()
	fsys["authoring-timmy-checks/SKILL.md"] = &fstest.MapFile{Data: []byte("plain")}
	l := NewLoader(Source{Label: "embedded", FS: fsys})
	// A skill whose SKILL.md cannot be parsed is not listed, so it is not found.
	if _, err := l.Load("authoring-timmy-checks"); err == nil {
		t.Fatal("expected error")
	}
}

func TestReadFileIsScoped(t *testing.T) {
	fsys := builtinFS()
	fsys["ranking-resilience-findings/SEVERITY.md"] = &fstest.MapFile{Data: []byte("severity text")}
	fsys["ranking-resilience-findings/evals/a.jsonl"] = &fstest.MapFile{Data: []byte("{}")}
	fsys["secret.txt"] = &fstest.MapFile{Data: []byte("top secret")}
	l := NewLoader(Source{Label: "embedded", FS: fsys})

	got, err := l.ReadFile("ranking-resilience-findings", "SEVERITY.md")
	if err != nil || got != "severity text" {
		t.Fatalf("ReadFile = %q, %v", got, err)
	}
	if got, err := l.ReadFile("ranking-resilience-findings", "evals/a.jsonl"); err != nil || got != "{}" {
		t.Fatalf("nested ReadFile = %q, %v", got, err)
	}

	bad := []struct{ skill, rel, want string }{
		{"ranking-resilience-findings", "../secret.txt", "invalid path"},
		{"ranking-resilience-findings", "evals/../../secret.txt", "invalid path"},
		{"ranking-resilience-findings", "/etc/passwd", "invalid path"},
		{"ranking-resilience-findings", "", "invalid path"},
		{"ranking-resilience-findings", "evals", "is a directory"},
		{"ranking-resilience-findings", "MISSING.md", "MISSING.md"},
		{"../ranking-resilience-findings", "SKILL.md", "not found"},
		{"nope", "SKILL.md", `skill "nope" not found`},
	}
	for _, b := range bad {
		_, err := l.ReadFile(b.skill, b.rel)
		if err == nil || !strings.Contains(err.Error(), b.want) {
			t.Errorf("ReadFile(%q, %q) err = %v, want containing %q", b.skill, b.rel, err, b.want)
		}
	}
}

func TestDirSourcesRejectSymlinkEscapes(t *testing.T) {
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("top secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	dir := filepath.Join(root, "demo")
	if err := os.MkdirAll(filepath.Join(root, "other"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	write := func(p, s string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(dir, "SKILL.md"), "---\nname: demo\ndescription: d. Use when testing.\n---\nbody\n")
	write(filepath.Join(dir, "REF.md"), "ref")
	write(filepath.Join(root, "other", "OTHER.md"), "other skill file")
	for link, target := range map[string]string{
		"escape.md":  filepath.Join(outside, "secret.txt"),
		"sibling.md": filepath.Join(root, "other", "OTHER.md"),
		"dirlink":    outside,
	} {
		if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("REF.md", filepath.Join(dir, "alias.md")); err != nil {
		t.Fatal(err)
	}

	src, err := OpenDir(root)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	l := NewLoader(src.Source)

	if got, err := l.ReadFile("demo", "REF.md"); err != nil || got != "ref" {
		t.Fatalf("plain read = %q, %v", got, err)
	}
	for _, rel := range []string{"escape.md", "sibling.md", "dirlink/secret.txt", "alias.md"} {
		got, err := l.ReadFile("demo", rel)
		if err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Errorf("ReadFile(%q) = %q, %v; want symlink rejection", rel, got, err)
		}
	}
}

func TestOpenDirErrors(t *testing.T) {
	if _, err := OpenDir(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("missing directory must error")
	}
	src, err := OpenDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if src.Source.Root == nil || src.Source.Label == "" {
		t.Errorf("source = %+v", src.Source)
	}
	if err := src.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestOpenDirsClosesOnFailure(t *testing.T) {
	good := t.TempDir()
	srcs, err := OpenDirs([]string{good, filepath.Join(good, "missing")})
	if err == nil || srcs != nil {
		t.Fatalf("OpenDirs = %v, %v; want error", srcs, err)
	}
	srcs, err = OpenDirs([]string{good, good})
	if err != nil || len(srcs) != 2 {
		t.Fatalf("OpenDirs = %v, %v", srcs, err)
	}
	CloseAll(srcs)
}

func TestSkillsWhoseNameDiffersFromTheirDirectoryAreNotLoaded(t *testing.T) {
	fsys := fstest.MapFS{"dir-name/SKILL.md": skillFile("other-name", "d. Use when x.", "b")}
	l := NewLoader(Source{Label: "embedded", FS: fsys})
	if got := l.List(); len(got) != 0 {
		t.Errorf("List = %v, want none (lint reports the mismatch)", got)
	}
}

// flakyFS fails reads of unreadable.md and listing the root when noList is set.
type flakyFS struct {
	fstest.MapFS
	noList bool
}

func (f flakyFS) ReadFile(name string) ([]byte, error) {
	if strings.HasSuffix(name, "unreadable.md") {
		return nil, os.ErrPermission
	}
	return f.MapFS.ReadFile(name)
}

func (f flakyFS) ReadDir(name string) ([]os.DirEntry, error) {
	if f.noList && name == "." {
		return nil, os.ErrPermission
	}
	return f.MapFS.ReadDir(name)
}

func TestReadErrorsAreReported(t *testing.T) {
	fsys := flakyFS{MapFS: fstest.MapFS{
		"demo/SKILL.md":      skillFile("demo", "d. Use when x.", "b"),
		"demo/unreadable.md": &fstest.MapFile{Data: []byte("x")},
	}}
	l := NewLoader(Source{Label: "embedded", FS: fsys})
	if _, err := l.ReadFile("demo", "unreadable.md"); err == nil || !strings.Contains(err.Error(), "permission") {
		t.Errorf("err = %v, want the read error", err)
	}
}

func TestUnlistableSourceIsSkipped(t *testing.T) {
	good := fstest.MapFS{"demo/SKILL.md": skillFile("demo", "d. Use when x.", "b")}
	l := NewLoader(Source{Label: "good", FS: good}, Source{Label: "broken", FS: flakyFS{MapFS: fstest.MapFS{}, noList: true}})
	if got := l.List(); len(got) != 1 || got[0].Name != "demo" {
		t.Errorf("List = %v", got)
	}
}
