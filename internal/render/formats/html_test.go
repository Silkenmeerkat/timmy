package formats

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func renderHTML(t *testing.T, attitude int) string {
	t.Helper()
	var buf testBuffer
	if err := (htmlRenderer{testDeps()}).Render(&buf, sampleReport(t, attitude)); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestHTMLIdentity(t *testing.T) {
	r := HTML()
	if r.Format() != "html" || r.Extension() != ".html" {
		t.Errorf("format/ext = %s %s", r.Format(), r.Extension())
	}
}

func TestHTMLGolden(t *testing.T) {
	golden(t, "report_a2.html", []byte(renderHTML(t, 2)))
}

func TestHTMLEmptyReportGolden(t *testing.T) {
	rep := sampleReport(t, 0)
	rep.Findings, rep.Stories, rep.Drafts, rep.Grudges, rep.CheckErrors = nil, nil, nil, nil, nil
	var buf testBuffer
	if err := (htmlRenderer{testDeps()}).Render(&buf, rep); err != nil {
		t.Fatal(err)
	}
	golden(t, "empty.html", buf.Bytes())
}

func TestHTMLAttitudeZeroHasNoPersona(t *testing.T) {
	out := renderHTML(t, 0)
	if strings.Contains(out, "Not joking") || strings.Contains(out, "<blockquote") {
		t.Error("attitude 0 output must carry no persona lines")
	}
}

// walk visits every node of the parsed document.
func walk(n *html.Node, f func(*html.Node)) {
	f(n)
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		walk(c, f)
	}
}

func TestHTMLIsSelfContainedAndInert(t *testing.T) {
	var buf testBuffer
	if err := (htmlRenderer{testDeps()}).Render(&buf, hostileReport(t, 2)); err != nil {
		t.Fatal(err)
	}
	doc, err := html.Parse(strings.NewReader(buf.String()))
	if err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{
		"html": true, "head": true, "meta": true, "title": true, "style": true, "body": true,
		"main": true, "header": true, "section": true, "footer": true, "h1": true, "h2": true, "h3": true,
		"p": true, "ul": true, "ol": true, "li": true, "div": true, "span": true, "code": true, "blockquote": true, "strong": true,
	}
	var text strings.Builder
	walk(doc, func(n *html.Node) {
		if n.Type == html.TextNode {
			text.WriteString(n.Data)
		}
		if n.Type != html.ElementNode {
			return
		}
		if !allowed[n.Data] {
			t.Errorf("unexpected element <%s>", n.Data)
		}
		for _, a := range n.Attr {
			if strings.HasPrefix(a.Key, "on") || a.Key == "href" || a.Key == "src" {
				t.Errorf("<%s> has active attribute %s=%q", n.Data, a.Key, a.Val)
			}
		}
	})
	// The hostile strings must survive as text, not markup.
	for _, want := range []string{xssTitle, "<i>scan</i>", "<iframe src=//evil></iframe>", "<script>err()</script>"} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("text content lacks %q", want)
		}
	}
	if strings.Contains(buf.String(), "http://") || strings.Contains(buf.String(), "https://") {
		t.Error("report must not reference external assets")
	}
	if strings.Contains(buf.String(), "\x1b") {
		t.Error("control character leaked")
	}
}

func TestHTMLWriteError(t *testing.T) {
	if err := (htmlRenderer{testDeps()}).Render(failWriter{}, sampleReport(t, 0)); err == nil {
		t.Fatal("want write error")
	}
}
