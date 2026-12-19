package formats

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Silkenmeerkat/timmy/internal/render"
)

type brokenRenderer struct{}

func (brokenRenderer) Format() string    { return "broken" }
func (brokenRenderer) Extension() string { return ".bad" }
func (brokenRenderer) Render(w io.Writer, _ render.Report) error {
	_, _ = io.WriteString(w, "partial")
	return errors.New("boom")
}

func TestSelect(t *testing.T) {
	rs, err := Select([]string{"sarif", "md"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 2 || rs[0].Format() != "sarif" || rs[1].Format() != "md" {
		t.Errorf("Select order not preserved: %v", rs)
	}
}

func TestSelectUnknownFormat(t *testing.T) {
	_, err := Select([]string{"md", "pdf"})
	if err == nil || !strings.Contains(err.Error(), `"pdf"`) || !strings.Contains(err.Error(), "html, json, md, sarif") {
		t.Errorf("err = %v", err)
	}
}

func TestWriteAllWritesOneFilePerRenderer(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "out")
	rs, err := Select([]string{"md", "json"})
	if err != nil {
		t.Fatal(err)
	}
	paths, err := WriteAll(dir, sampleReport(t, 0), rs)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(dir, "report.md"), filepath.Join(dir, "report.json")}
	if strings.Join(paths, "|") != strings.Join(want, "|") {
		t.Fatalf("paths = %v, want %v", paths, want)
	}
	got, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(got), "# Timmy report card") {
		t.Errorf("report.md = %q", got[:20])
	}
}

func TestWriteAllRenderFailureLeavesNoFile(t *testing.T) {
	dir := t.TempDir()
	_, err := WriteAll(dir, sampleReport(t, 0), []render.Renderer{brokenRenderer{}})
	if err == nil || !strings.Contains(err.Error(), "broken") {
		t.Fatalf("err = %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "report.bad")); !os.IsNotExist(statErr) {
		t.Error("partial file left behind")
	}
}

func TestWriteAllFilesystemErrors(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "afile")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	rs := []render.Renderer{JSON()}
	if _, err := WriteAll(filepath.Join(file, "sub"), sampleReport(t, 0), rs); err == nil {
		t.Error("want mkdir error when out_dir is under a file")
	}
	if err := os.Mkdir(filepath.Join(dir, "report.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteAll(dir, sampleReport(t, 0), rs); err == nil {
		t.Error("want write error when the target is a directory")
	}
}
