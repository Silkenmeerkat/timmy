package formats

import (
	"testing"

	"github.com/Silkenmeerkat/timmy/internal/render"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

const (
	xssTitle  = `<script>alert(1)</script>`
	xssDetail = "\"><img src=x onerror=alert(1)>\n# Injected heading\n- injected item"
	xssID     = "[click](javascript:alert(1))"
)

// hostileReport carries markup and control characters in every field that
// originates in infrastructure.
func hostileReport(t *testing.T, attitude int) render.Report {
	t.Helper()
	ref := contracts.ResourceRef{Provider: contracts.ProviderTerraform, Kind: "rds.db_instance", ID: xssID}
	f, err := contracts.NewFinding(testMetas["tf.rds.multi_az"], ref, contracts.FindingInput{
		Title: xssTitle, Detail: xssDetail, Evidence: []string{"f1"},
		BlastRadius: "<b>everything</b> `tick` ``double``\x1b[31m", Remediation: "run `rm -rf /` | pipe",
	})
	if err != nil {
		t.Fatal(err)
	}
	return render.Report{
		ScanID: "<i>scan</i>", GeneratedAt: generated, Attitude: attitude, FactCount: 1,
		Findings: []contracts.Finding{f},
		Stories:  []contracts.Story{{FindingIDs: []string{f.ID}, Rank: 1, Headline: "**bold** <u>x</u>", Narrative: "<iframe src=//evil></iframe>\r\nnext", CitedFactIDs: []string{"f1"}}},
		Drafts: []contracts.ExperimentDraft{{
			Request:  contracts.ExperimentRequest{ID: "e", FindingID: f.ID, Action: "<a>", Engine: contracts.EngineAWSFIS, Environment: "<e>", Hypothesis: "<h>"},
			Filename: "x.json",
		}},
		Grudges:     []render.Grudge{{Finding: f, TimesSeen: 2}},
		CheckErrors: []string{"<script>err()</script>"},
	}
}
