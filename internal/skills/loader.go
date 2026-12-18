package skills

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// AlwaysInlineMarker, placed at the end of a SKILL.md line that links to a
// reference file, tells the loader to inline that file for models that
// cannot call read_skill_file. The marker is removed from the loaded body.
const AlwaysInlineMarker = "<!-- timmy:always-inline -->"

// Source is one directory of skills: <FS>/<skill-name>/SKILL.md. Root is set
// for on-disk sources (it scopes every access, so neither ".." nor symlinks
// can escape) and nil for the embedded filesystem.
type Source struct {
	Label string
	FS    fs.FS
	Root  *os.Root
}

// DirSource is an on-disk Source that must be closed.
type DirSource struct {
	Source
}

// OpenDir opens dir as a skills directory through os.OpenRoot.
func OpenDir(dir string) (*DirSource, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("opening skills directory: %w", err)
	}
	return &DirSource{Source{Label: dir, FS: root.FS(), Root: root}}, nil
}

// Close releases the directory handle.
func (d *DirSource) Close() error { return d.Root.Close() }

// OpenDirs opens every dir, closing the ones already opened if any fails.
func OpenDirs(dirs []string) ([]*DirSource, error) {
	var opened []*DirSource
	for _, dir := range dirs {
		src, err := OpenDir(dir)
		if err != nil {
			CloseAll(opened)
			return nil, err
		}
		opened = append(opened, src)
	}
	return opened, nil
}

// CloseAll closes every source.
func CloseAll(srcs []*DirSource) {
	for _, s := range srcs {
		_ = s.Close()
	}
}

// Loader implements the Loader interface from skills.go over one or more
// sources. When two sources define the same skill the later one wins, so
// skills.paths can override the built-in skills.
type FSLoader struct {
	sources []Source
	timeout time.Duration
	lookup  func(skill string) (Validator, bool)
}

var _ Loader = (*FSLoader)(nil)

// NewLoader returns a loader over sources, in increasing precedence.
func NewLoader(sources ...Source) *FSLoader {
	return &FSLoader{sources: sources, timeout: ValidatorTimeout, lookup: lookupValidator}
}

// skillDirs returns every candidate skill directory name per source winner:
// name -> the source that provides it.
func (l *FSLoader) skillDirs() map[string]Source {
	out := map[string]Source{}
	for _, src := range l.sources {
		entries, err := fs.ReadDir(src.FS, ".")
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
				out[e.Name()] = src
			}
		}
	}
	return out
}

type listed struct {
	meta SkillMeta
	src  Source
	body string // SKILL.md without frontmatter, markers intact
}

// index reads the frontmatter of every valid skill.
func (l *FSLoader) index() map[string]listed {
	out := map[string]listed{}
	for name, src := range l.skillDirs() {
		raw, err := fs.ReadFile(src.FS, name+"/SKILL.md")
		if err != nil {
			continue
		}
		fm, body, err := ParseSkillMD(raw)
		if err != nil || fm.Name != name {
			continue
		}
		meta := SkillMeta{Name: name, Description: fm.Description, Dir: name}
		if jobs := JobsOf(name); len(jobs) > 0 {
			meta.Job = jobs[0]
		}
		out[name] = listed{meta: meta, src: src, body: body}
	}
	return out
}

// List returns the frontmatter of every valid skill, sorted by name.
func (l *FSLoader) List() []SkillMeta {
	idx := l.index()
	names := make([]string, 0, len(idx))
	for n := range idx {
		names = append(names, n)
	}
	slices.Sort(names)
	metas := make([]SkillMeta, len(names))
	for i, n := range names {
		metas[i] = idx[n].meta
	}
	return metas
}

// Load reads the named skill in full.
func (l *FSLoader) Load(name string) (LoadedSkill, error) {
	item, ok := l.index()[name]
	if !ok {
		return LoadedSkill{}, fmt.Errorf("skill %q not found", name)
	}
	body, inline := extractAlwaysInline(item.body)
	return LoadedSkill{Meta: item.meta, Body: body, AlwaysInline: inline}, nil
}

// ForJob loads the built-in skill for job.
func (l *FSLoader) ForJob(job contracts.JobType) (LoadedSkill, error) {
	name, ok := SkillForJob(job)
	if !ok {
		return LoadedSkill{}, fmt.Errorf("unknown job type %q", job)
	}
	s, err := l.Load(name)
	if err != nil {
		return LoadedSkill{}, fmt.Errorf("job %s needs skill %q: %w", job, name, err)
	}
	return s, nil
}

var (
	markerRE = regexp.MustCompile(`[ \t]*` + regexp.QuoteMeta(AlwaysInlineMarker))
	linkRE   = regexp.MustCompile(`\[[^\]]*\]\(([^)\s]+)\)`)
)

// extractAlwaysInline strips markers from body and returns the relative
// files linked on the marked lines.
func extractAlwaysInline(body string) (string, []string) {
	var files []string
	lines := strings.Split(body, "\n")
	for i, line := range lines {
		if !strings.Contains(line, AlwaysInlineMarker) {
			continue
		}
		for _, m := range linkRE.FindAllStringSubmatch(line, -1) {
			target := localTarget(m[1])
			if target != "" && !slices.Contains(files, target) {
				files = append(files, target)
			}
		}
		lines[i] = markerRE.ReplaceAllString(line, "")
	}
	return strings.Join(lines, "\n"), files
}

// localTarget returns the file part of a relative link, or "" for URLs and
// pure anchors.
func localTarget(link string) string {
	if strings.Contains(link, "://") || strings.HasPrefix(link, "mailto:") || strings.HasPrefix(link, "#") {
		return ""
	}
	file, _, _ := strings.Cut(link, "#")
	return file
}

// ReadFile returns a file inside the skill's directory. It is read-only and
// rejects absolute paths, "..", and any symlink on the path.
func (l *FSLoader) ReadFile(skill, relPath string) (string, error) {
	item, ok := l.index()[skill]
	if !ok {
		return "", fmt.Errorf("skill %q not found", skill)
	}
	if !fs.ValidPath(relPath) || relPath == "." {
		return "", fmt.Errorf("invalid path %q: it must be relative to the skill directory and must not contain '..'", relPath)
	}
	parts := strings.Split(relPath, "/")
	for i := range parts {
		p := path.Join(append([]string{skill}, parts[:i+1]...)...)
		info, err := fs.Lstat(item.src.FS, p)
		if err != nil {
			return "", err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return "", fmt.Errorf("refusing to follow symlink %q", relPath)
		}
		if i == len(parts)-1 && info.IsDir() {
			return "", fmt.Errorf("%q is a directory", relPath)
		}
	}
	data, err := fs.ReadFile(item.src.FS, path.Join(skill, relPath))
	if err != nil {
		return "", err
	}
	return string(data), nil
}

var _ Loader = (*FSLoader)(nil)
