package formats

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Silkenmeerkat/timmy/internal/render"
)

// BaseName is the file name, without extension, of every written report.
const BaseName = "report"

// Directory and file modes for written reports.
const (
	dirMode  = 0o750
	fileMode = 0o600
)

// Select returns the registered renderers for formats, in the order given.
func Select(formats []string) ([]render.Renderer, error) {
	var rs []render.Renderer
	for _, f := range formats {
		r, ok := render.Lookup(f)
		if !ok {
			return nil, fmt.Errorf("render: unknown format %q (available: %s)", f, strings.Join(render.Formats(), ", "))
		}
		rs = append(rs, r)
	}
	return rs, nil
}

// WriteAll renders r with every renderer into outDir as report<ext>, creating
// outDir if needed, and returns the paths written. Each file is rendered fully
// in memory first, so a failing renderer leaves no partial file. It backs
// `timmy report` and the report step of `timmy scan` (M2).
func WriteAll(outDir string, r render.Report, rs []render.Renderer) ([]string, error) {
	if err := os.MkdirAll(outDir, dirMode); err != nil {
		return nil, fmt.Errorf("render: create out_dir: %w", err)
	}
	var paths []string
	for _, rr := range rs {
		var buf bytes.Buffer
		if err := rr.Render(&buf, r); err != nil {
			return paths, fmt.Errorf("render: %s: %w", rr.Format(), err)
		}
		path := filepath.Join(outDir, BaseName+rr.Extension())
		if err := os.WriteFile(path, buf.Bytes(), fileMode); err != nil {
			return paths, fmt.Errorf("render: write %s: %w", rr.Format(), err)
		}
		paths = append(paths, path)
	}
	return paths, nil
}
