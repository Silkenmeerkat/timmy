package formats

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/internal/render"
)

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestJSONRendererIdentity(t *testing.T) {
	r := JSON()
	if r.Format() != "json" || r.Extension() != ".json" {
		t.Errorf("format/ext = %s %s", r.Format(), r.Extension())
	}
}

func TestJSONRendersReportAsIs(t *testing.T) {
	rep := sampleReport(t, 2)
	var buf testBuffer
	if err := JSON().Render(&buf, rep); err != nil {
		t.Fatal(err)
	}
	var back render.Report
	if err := json.Unmarshal(buf.Bytes(), &back); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(rep, back); diff != "" {
		t.Errorf("round trip (-want +got):\n%s", diff)
	}
	if got := buf.String(); got[len(got)-1] != '\n' {
		t.Error("missing trailing newline")
	}
	golden(t, "report.json", buf.Bytes())
}

func TestJSONDoesNotEscapeHTML(t *testing.T) {
	var buf testBuffer
	if err := JSON().Render(&buf, hostileReport(t, 0)); err != nil {
		t.Fatal(err)
	}
	if !contains(buf.String(), "<script>alert(1)</script>") {
		t.Error("JSON must carry the data verbatim, not \\u003c escapes")
	}
}

func TestJSONWriteError(t *testing.T) {
	if err := JSON().Render(failWriter{}, sampleReport(t, 0)); err == nil {
		t.Fatal("want write error")
	}
}
