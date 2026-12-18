package skills

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Severity of a lint issue.
type Severity string

// Severities. Errors fail `timmy skills lint`; warnings do not.
const (
	SeverityError   Severity = "error"
	SeverityWarning Severity = "warning"
)

// Limits from the Agent Skills best practices (docs/PLAN.md §4.2).
const (
	maxNameLen        = 64   // Anthropic name limit
	maxDescriptionLen = 1024 // Anthropic description limit
	maxBodyLines      = 500  // SKILL.md bodies must stay below this
	warnBodyLines     = 200  // and should aim for this
	maxReferenceLines = 100  // longer reference files need a table of contents
	tocWindowLines    = 25   // the table of contents must start within this many lines
	minEvalScenarios  = 3    // every skill needs at least this many eval scenarios
	minTOCAnchors     = 2    // anchor links that count as a table of contents
)

// Issue is one lint finding.
type Issue struct {
	Skill    string // skill directory name
	File     string // path inside the skill directory, "" for the skill as a whole
	Line     int    // 1-based, 0 when not tied to a line
	Rule     string
	Severity Severity
	Message  string
}

// String formats the issue as "skill/file:line: severity [rule]: message".
func (i Issue) String() string {
	loc := i.Skill
	if i.File != "" {
		loc += "/" + i.File
	}
	if i.Line > 0 {
		loc += ":" + strconv.Itoa(i.Line)
	}
	return fmt.Sprintf("%s: %s [%s]: %s", loc, i.Severity, i.Rule, i.Message)
}

// HasErrors reports whether any issue is an error.
func HasErrors(issues []Issue) bool {
	return slices.ContainsFunc(issues, func(i Issue) bool { return i.Severity == SeverityError })
}

// LintOptions tunes what can be checked. Embedded skills ship no Go files, so
// their scripts cannot be checked.
type LintOptions struct {
	CheckScripts bool
}

// LintFS lints every skill directory in fsys.
func LintFS(fsys fs.FS, opts LintOptions) []Issue {
	var issues []Issue
	for _, name := range dirNames(fsys) {
		issues = append(issues, lintSkill(fsys, name, opts)...)
	}
	return issues
}

// Lint lints the effective skills: where a later source replaces an earlier
// one, only the winner is linted.
func (l *FSLoader) Lint() []Issue {
	dirs := l.skillDirs()
	names := make([]string, 0, len(dirs))
	for n := range dirs {
		names = append(names, n)
	}
	slices.Sort(names)
	var issues []Issue
	for _, n := range names {
		src := dirs[n]
		issues = append(issues, lintSkill(src.FS, n, LintOptions{CheckScripts: src.Root != nil})...)
	}
	return issues
}

type linter struct {
	fsys   fs.FS
	skill  string
	opts   LintOptions
	issues []Issue
}

func (l *linter) add(sev Severity, rule, file string, line int, format string, args ...any) {
	l.issues = append(l.issues, Issue{Skill: l.skill, File: file, Line: line, Rule: rule, Severity: sev, Message: fmt.Sprintf(format, args...)})
}

func (l *linter) errorf(rule, file string, line int, format string, args ...any) {
	l.add(SeverityError, rule, file, line, format, args...)
}

var (
	nameRE      = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)
	xmlTagRE    = regexp.MustCompile(`<[A-Za-z/][^>]*>`)
	personRE    = regexp.MustCompile(`\bI\b|(?i:\b(?:me|my|we|our|you|your)\b)`)
	useWhenRE   = regexp.MustCompile(`(?i)\buse when\b`)
	backslashRE = regexp.MustCompile(`[A-Za-z0-9_.-]+\\[A-Za-z0-9_.-]+`)
	headingRE   = regexp.MustCompile(`^(#{1,6})\s+(.*)$`)
	oldRE       = regexp.MustCompile(`(?i)^old patterns`)
	tocRE       = regexp.MustCompile(`(?i)^#{1,6}\s*(table of )?contents\b`)
	timeRE      = []*regexp.Regexp{
		regexp.MustCompile(`\b(?:19|20)\d{2}-\d{2}-\d{2}\b`),
		regexp.MustCompile(`(?i)\b(?:jan|feb|mar|apr|may|jun|jul|aug|sep|sept|oct|nov|dec)[a-z]*\.? (?:\d{1,2}(?:st|nd|rd|th)?,? )?(?:19|20)\d{2}\b`),
		regexp.MustCompile(`(?i)\b(?:currently|as of|new in)\b`),
	}
)

func lintSkill(fsys fs.FS, name string, opts LintOptions) []Issue {
	l := &linter{fsys: fsys, skill: name, opts: opts}
	raw, err := fs.ReadFile(fsys, name+"/SKILL.md")
	if err != nil {
		l.errorf("skillmd-missing", "", 0, "directory has no SKILL.md")
		return l.issues
	}
	fm, body, err := ParseSkillMD(raw)
	if err != nil {
		l.errorf("frontmatter-invalid", "SKILL.md", 1, "%v", err)
		return l.issues
	}
	l.lintFrontmatter(fm)
	l.lintBodyLength(body)
	refs := l.lintMarkdown("SKILL.md", string(raw))
	for _, ref := range refs {
		l.lintReference(ref)
	}
	if l.opts.CheckScripts && strings.Contains(string(raw), "scripts/validate.go") {
		l.lintScript()
	}
	l.lintEvals()
	if len(JobsOf(name)) > 0 {
		if _, err := fs.Stat(fsys, name+"/EVAL_RESULTS.md"); err != nil {
			l.errorf("eval-results-missing", "EVAL_RESULTS.md", 0, "skills with a job type need EVAL_RESULTS.md; generate it with `timmy skills eval %s --models ...`", name)
		}
	}
	return l.issues
}

func (l *linter) lintFrontmatter(fm Frontmatter) {
	const file = "SKILL.md"
	if !nameRE.MatchString(fm.Name) {
		l.errorf("name-format", file, 0, "name %q must match ^[a-z0-9-]{1,%d}$ (lowercase letters, digits and hyphens)", fm.Name, maxNameLen)
	}
	if strings.Contains(fm.Name, "anthropic") || strings.Contains(fm.Name, "claude") {
		l.errorf("name-reserved", file, 0, "name %q must not contain the reserved words \"anthropic\" or \"claude\"", fm.Name)
	}
	if fm.Name != l.skill {
		l.errorf("name-dir-mismatch", file, 0, "name %q does not match its directory %q", fm.Name, l.skill)
	}
	first, _, _ := strings.Cut(fm.Name, "-")
	if !strings.HasSuffix(first, "ing") {
		l.add(SeverityWarning, "name-gerund", file, 0, "name %q should start with a gerund such as \"writing-\" or \"ranking-\"", fm.Name)
	}

	n := utf8.RuneCountInString(fm.Description)
	if n == 0 || n > maxDescriptionLen {
		l.errorf("description-length", file, 0, "description is %d characters; it must be 1 to %d", n, maxDescriptionLen)
	}
	if xmlTagRE.MatchString(fm.Description) {
		l.errorf("description-xml", file, 0, "description must not contain XML tags")
	}
	if m := personRE.FindString(fm.Description); m != "" {
		l.errorf("description-person", file, 0, "description must be third person; found %q", m)
	}
	if !useWhenRE.MatchString(fm.Description) {
		l.errorf("description-use-when", file, 0, "description must say when to use the skill with a \"Use when ...\" clause")
	}
}

func (l *linter) lintBodyLength(body string) {
	n := 0
	if body != "" {
		n = len(strings.Split(strings.TrimSuffix(body, "\n"), "\n"))
	}
	if n >= maxBodyLines {
		l.errorf("body-too-long", "SKILL.md", 0, "SKILL.md body is %d lines; it must be under %d (move detail into reference files)", n, maxBodyLines)
		return
	}
	if n > warnBodyLines {
		l.add(SeverityWarning, "body-long", "SKILL.md", 0, "SKILL.md body is %d lines; aim for under %d", n, warnBodyLines)
	}
}

type mdLine struct {
	No    int
	Text  string
	Fence bool // inside or delimiting a fenced code block
	Old   bool // inside an "Old patterns" section
}

func scanMarkdown(text string) []mdLine {
	var out []mdLine
	inFence := false
	oldLevel := 0
	for i, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		isFence := strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~")
		ml := mdLine{No: i + 1, Text: line}
		if isFence {
			inFence = !inFence
			ml.Fence = true
		}
		if inFence {
			ml.Fence = true
		}
		if !ml.Fence {
			if m := headingRE.FindStringSubmatch(line); m != nil {
				level := len(m[1])
				if oldLevel > 0 && level <= oldLevel {
					oldLevel = 0
				}
				if oldRE.MatchString(m[2]) {
					oldLevel = level
				}
			}
		}
		ml.Old = oldLevel > 0
		out = append(out, ml)
	}
	return out
}

// lintMarkdown runs the rules shared by SKILL.md and reference files and
// returns the local markdown files the text links to, as skill-relative paths.
func (l *linter) lintMarkdown(file, text string) []string {
	var refs []string
	for _, ml := range scanMarkdown(text) {
		if ml.Fence {
			continue
		}
		if !ml.Old {
			if backslashRE.MatchString(ml.Text) {
				l.errorf("backslash-path", file, ml.No, "use forward slashes in paths")
			}
			for _, re := range timeRE {
				if m := re.FindString(ml.Text); m != "" {
					l.errorf("time-sensitive", file, ml.No, "time-sensitive wording %q; move history into an \"Old patterns\" section", m)
					break
				}
			}
		}
		if file != "SKILL.md" {
			continue
		}
		for _, m := range linkRE.FindAllStringSubmatch(ml.Text, -1) {
			target := localTarget(m[1])
			if target == "" {
				continue
			}
			rel := path.Join(path.Dir(file), target)
			if rel == ".." || strings.HasPrefix(rel, "../") {
				l.errorf("link-escapes", file, ml.No, "link %q leaves the skill directory", m[1])
				continue
			}
			if !l.opts.CheckScripts && strings.HasPrefix(rel, "scripts/") {
				continue // embedded skills carry no scripts
			}
			if _, err := fs.Stat(l.fsys, l.skill+"/"+rel); err != nil {
				l.errorf("link-broken", file, ml.No, "link %q does not resolve to a file in the skill", m[1])
				continue
			}
			if strings.HasSuffix(rel, ".md") && rel != "SKILL.md" && !slices.Contains(refs, rel) {
				refs = append(refs, rel)
			}
		}
	}
	return refs
}

func (l *linter) lintReference(ref string) {
	raw, err := fs.ReadFile(l.fsys, l.skill+"/"+ref)
	if err != nil {
		l.errorf("link-broken", ref, 0, "cannot read reference file: %v", err)
		return
	}
	text := string(raw)
	l.lintMarkdown(ref, text)
	lines := scanMarkdown(text)
	if len(lines) > maxReferenceLines && !hasTOC(lines) {
		l.errorf("toc-missing", ref, 0, "reference file has %d lines; files over %d lines must start with a table of contents", len(lines), maxReferenceLines)
	}
	for _, ml := range lines {
		if ml.Fence {
			continue
		}
		for _, m := range linkRE.FindAllStringSubmatch(ml.Text, -1) {
			target := localTarget(m[1])
			rel := path.Join(path.Dir(ref), target)
			if target != "" && strings.HasSuffix(rel, ".md") && rel != ref {
				l.errorf("reference-nesting", ref, ml.No, "reference files must not link to other reference files (%q); link it from SKILL.md instead", m[1])
			}
		}
	}
}

func hasTOC(lines []mdLine) bool {
	anchors := 0
	for _, ml := range lines[:min(len(lines), tocWindowLines)] {
		if tocRE.MatchString(ml.Text) {
			return true
		}
		anchors += strings.Count(ml.Text, "](#")
	}
	return anchors >= minTOCAnchors
}

func (l *linter) lintScript() {
	const file = "scripts/validate.go"
	src, err := fs.ReadFile(l.fsys, l.skill+"/"+file)
	if err != nil {
		l.errorf("script-missing", file, 0, "SKILL.md references %s but it does not exist", file)
		return
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, src, parser.ParseComments)
	if err != nil {
		l.errorf("script-parse", file, 0, "cannot parse: %v", err)
		return
	}
	if f.Doc == nil {
		l.errorf("script-package-doc", file, 0, "package %s needs a package doc comment", f.Name.Name)
	}
	if f.Name.Name != "validate" {
		l.errorf("script-package-name", file, 0, "package is %q; it must be \"validate\"", f.Name.Name)
	}
	hasValidate := false
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Recv == nil && fd.Name.Name == "Validate" {
			hasValidate = true
		}
	}
	if !hasValidate {
		l.errorf("script-validate-func", file, 0, "missing func Validate(output any) []string")
	}
	ast.Inspect(f, func(n ast.Node) bool {
		if gd, ok := n.(*ast.GenDecl); ok && gd.Tok == token.CONST {
			l.lintConsts(fset, file, gd)
			return false
		}
		if lit, ok := n.(*ast.BasicLit); ok && isMagic(lit) {
			l.errorf("script-magic-number", file, fset.Position(lit.Pos()).Line, "unnamed numeric literal %s; give it a named const with a justification comment", lit.Value)
		}
		return true
	})
}

func (l *linter) lintConsts(fset *token.FileSet, file string, gd *ast.GenDecl) {
	for _, spec := range gd.Specs {
		vs := spec.(*ast.ValueSpec)
		documented := vs.Doc != nil || vs.Comment != nil || (!gd.Lparen.IsValid() && gd.Doc != nil)
		if documented {
			continue
		}
		names := make([]string, len(vs.Names))
		for i, n := range vs.Names {
			names[i] = n.Name
		}
		l.errorf("script-const-comment", file, fset.Position(vs.Pos()).Line, "const %s needs a comment explaining why it has that value", strings.Join(names, ", "))
	}
}

// isMagic reports whether lit is a numeric literal other than 0 or 1.
func isMagic(lit *ast.BasicLit) bool {
	if lit.Kind != token.INT && lit.Kind != token.FLOAT && lit.Kind != token.IMAG {
		return false
	}
	if lit.Kind == token.IMAG {
		return true
	}
	v, err := strconv.ParseFloat(lit.Value, 64)
	return err != nil || (v != 0 && v != 1)
}

func (l *linter) lintEvals() {
	count := 0
	seen := map[string]bool{}
	entries, _ := fs.ReadDir(l.fsys, l.skill+"/evals")
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		file := "evals/" + e.Name()
		data, err := fs.ReadFile(l.fsys, l.skill+"/"+file)
		if err != nil {
			l.errorf("evals-format", file, 0, "cannot read: %v", err)
			continue
		}
		scenarios, errs := parseScenarios(data)
		for _, le := range errs {
			l.errorf("evals-format", file, le.Line, "%s", le.Msg)
		}
		for _, s := range scenarios {
			if seen[s.ID] {
				l.errorf("evals-format", file, 0, "duplicate scenario id %q", s.ID)
			}
			seen[s.ID] = true
		}
		count += len(scenarios)
	}
	if count < minEvalScenarios {
		l.errorf("evals-count", "evals", 0, "found %d eval scenarios in evals/*.jsonl; write at least %d before the skill", count, minEvalScenarios)
	}
}

// dirNames lists the visible directories of fsys.
func dirNames(fsys fs.FS) []string {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			names = append(names, e.Name())
		}
	}
	return names
}
