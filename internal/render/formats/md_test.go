package formats

import (
	"regexp"
	"strings"
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func renderMD(t *testing.T, d deps, attitude int) string {
	t.Helper()
	var buf testBuffer
	if err := (markdown{d}).Render(&buf, sampleReport(t, attitude)); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestMarkdownIdentity(t *testing.T) {
	r := Markdown()
	if r.Format() != "md" || r.Extension() != ".md" {
		t.Errorf("format/ext = %s %s", r.Format(), r.Extension())
	}
}

func TestMarkdownGoldenAttitudeZero(t *testing.T) {
	out := renderMD(t, testDeps(), 0)
	golden(t, "report_a0.md", []byte(out))
	if strings.Contains(out, "Not joking") || strings.Contains(out, "> ") {
		t.Error("attitude 0 output must carry no persona lines")
	}
}

func TestMarkdownGoldenAttitudeTwo(t *testing.T) {
	golden(t, "report_a2.md", []byte(renderMD(t, testDeps(), 2)))
}

func TestMarkdownEmptyReport(t *testing.T) {
	var buf testBuffer
	rep := sampleReport(t, 0)
	rep.Findings, rep.Stories, rep.Drafts, rep.Grudges, rep.CheckErrors = nil, nil, nil, nil, nil
	if err := (markdown{testDeps()}).Render(&buf, rep); err != nil {
		t.Fatal(err)
	}
	golden(t, "empty.md", buf.Bytes())
}

func TestMarkdownEscapesHostileText(t *testing.T) {
	var buf testBuffer
	if err := (markdown{testDeps()}).Render(&buf, hostileReport(t, 2)); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, bad := range []string{"\x1b", "\r"} {
		if strings.Contains(out, bad) {
			t.Errorf("output contains raw %q:\n%s", bad, out)
		}
	}
	outside := regexp.MustCompile("`+[^`\n]+`+").ReplaceAllString(out, "")
	for i, r := range outside {
		if r == '<' && (i == 0 || outside[i-1] != '\\') {
			t.Errorf("unescaped < at %d", i)
		}
	}
	for i := strings.Index(out, "[click]("); i >= 0; {
		if i == 0 || out[i-1] != 0x60 {
			t.Errorf("live link syntax outside a code span at %d", i)
		}
		j := strings.Index(out[i+1:], "[click](")
		if j < 0 {
			break
		}
		i += 1 + j
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "# Injected") || strings.HasPrefix(line, "- injected") {
			t.Errorf("injected block syntax at line start: %q", line)
		}
	}
	golden(t, "hostile.md", buf.Bytes())
}

func TestMarkdownWriteError(t *testing.T) {
	if err := (markdown{testDeps()}).Render(failWriter{}, sampleReport(t, 0)); err == nil {
		t.Fatal("want write error")
	}
}

func TestMdEscape(t *testing.T) {
	tests := map[string]string{
		"plain text":   "plain text",
		"a*b_c`d":      "a\\*b\\_c\\`d",
		"[x](y)":       "\\[x\\](y)",
		"<b>&</b>":     "\\<b\\>\\&\\</b\\>",
		"a|b":          "a\\|b",
		"x\n# h":       "x \\# h",
		`back\slash`:   `back\\slash`,
		"!img ~s~":     "\\!img \\~s\\~",
		"\x1b[31mred":  "\\[31mred",
		"two\r\nlines": "two lines",
		"  padded  ":   "padded",
	}
	for in, want := range tests {
		if got := mdEscape(in); got != want {
			t.Errorf("mdEscape(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMdCode(t *testing.T) {
	tests := map[string]string{
		"id":        "`id`",
		"a`b":       "``a`b``",
		"a``b`c":    "```a``b`c```",
		"`lead":     "`` `lead ``",
		"trail`":    "`` trail` ``",
		"multi\nln": "`multi ln`",
	}
	for in, want := range tests {
		if got := mdCode(in); got != want {
			t.Errorf("mdCode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMarkdownSeverityHeadingsOnlyForPresentSeverities(t *testing.T) {
	out := renderMD(t, testDeps(), 0)
	for _, h := range []string{"### Critical (1)", "### High (1)", "### Medium (1)", "### Low (1)"} {
		if !strings.Contains(out, h) {
			t.Errorf("missing %q", h)
		}
	}
	_ = contracts.SeverityLow
}
