package renderers

import (
	"encoding/json"

	"github.com/Silkenmeerkat/timmy/internal/experiments"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

type toxic struct {
	Name       string         `json:"name"`
	Type       string         `json:"type"`
	Stream     string         `json:"stream"`
	Toxicity   float64        `json:"toxicity"`
	Attributes map[string]int `json:"attributes"`
}

type toxiproxyDraft struct {
	FindingID string `json:"finding_id"`
	Proxy     string `json:"proxy"`
	DurationS int    `json:"duration_s"`
	Toxic     toxic  `json:"toxic"`
}

// Toxiproxy renders a latency toxic for POST /proxies/{proxy}/toxics. The
// proxy name is a placeholder; the operator removes the toxic after duration_s.
func Toxiproxy(req contracts.ExperimentRequest, a experiments.Action) (string, error) {
	if _, _, err := splitNamespaced(req.Targets[0]); err != nil {
		return "", err
	}
	d := toxiproxyDraft{
		FindingID: req.FindingID,
		Proxy:     "REPLACE_ME_PROXY_NAME",
		DurationS: req.DurationS,
		Toxic: toxic{
			Name: "timmy-latency", Type: "latency", Stream: "downstream", Toxicity: 1,
			Attributes: map[string]int{"latency": a.IntParam("latency_ms"), "jitter": a.IntParam("jitter_ms")},
		},
	}
	b, _ := json.MarshalIndent(d, "", "  ") // plain values cannot fail to marshal
	return string(b) + "\n", nil
}
