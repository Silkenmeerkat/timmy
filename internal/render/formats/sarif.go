package formats

import (
	"cmp"
	"encoding/json"
	"io"
	"net/url"
	"slices"
	"strings"

	"github.com/Silkenmeerkat/timmy/internal/render"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

const (
	sarifVersion = "2.1.0"
	sarifSchema  = "https://json.schemastore.org/sarif-2.1.0.json"
	// factTFSource is the Terraform scout's source-location fact.
	factTFSource = "tf.source"
)

// sarifRenderer writes SARIF 2.1.0. facts is optional: when it holds
// tf.source facts, results get Terraform physical locations.
type sarifRenderer struct {
	d     deps
	facts *contracts.FactIndex
}

// SARIF returns the SARIF 2.1.0 renderer. facts may be nil; the renderer
// registered with render.Register has none, because render.Report carries no
// facts. Callers that hold the scan's FactIndex (timmy scan, the GitHub
// Action) construct their own with the index so findings on Terraform
// resources point at their file.
func SARIF(facts *contracts.FactIndex) render.Renderer {
	return sarifRenderer{d: defaultDeps(), facts: facts}
}

func (sarifRenderer) Format() string    { return "sarif" }
func (sarifRenderer) Extension() string { return ".sarif" }

type (
	sarifLog struct {
		Schema  string     `json:"$schema"`
		Version string     `json:"version"`
		Runs    []sarifRun `json:"runs"`
	}
	sarifRun struct {
		Tool        sarifTool         `json:"tool"`
		Invocations []sarifInvocation `json:"invocations"`
		Results     []sarifResult     `json:"results"`
		Properties  map[string]any    `json:"properties"`
	}
	sarifTool struct {
		Driver sarifDriver `json:"driver"`
	}
	sarifDriver struct {
		Name  string      `json:"name"`
		Rules []sarifRule `json:"rules"`
	}
	sarifRule struct {
		ID                   string         `json:"id"`
		Name                 string         `json:"name"`
		ShortDescription     sarifText      `json:"shortDescription"`
		FullDescription      *sarifText     `json:"fullDescription,omitempty"`
		Help                 sarifText      `json:"help"`
		DefaultConfiguration sarifConfig    `json:"defaultConfiguration"`
		Properties           map[string]any `json:"properties"`
	}
	sarifConfig struct {
		Level string `json:"level"`
	}
	sarifText struct {
		Text string `json:"text"`
	}
	sarifInvocation struct {
		Successful    bool                `json:"executionSuccessful"`
		EndTime       string              `json:"endTimeUtc"`
		Notifications []sarifNotification `json:"toolExecutionNotifications,omitempty"`
	}
	sarifNotification struct {
		Level   string    `json:"level"`
		Message sarifText `json:"message"`
	}
	sarifResult struct {
		RuleID       string            `json:"ruleId"`
		RuleIndex    int               `json:"ruleIndex"`
		Level        string            `json:"level"`
		Message      sarifText         `json:"message"`
		Locations    []sarifLocation   `json:"locations"`
		Fingerprints map[string]string `json:"partialFingerprints"`
		Properties   map[string]any    `json:"properties"`
	}
	sarifLocation struct {
		Physical *sarifPhysical `json:"physicalLocation,omitempty"`
		Logical  []sarifLogical `json:"logicalLocations"`
	}
	sarifPhysical struct {
		Artifact sarifArtifact `json:"artifactLocation"`
		Region   *sarifRegion  `json:"region,omitempty"`
	}
	sarifArtifact struct {
		URI string `json:"uri"`
	}
	sarifRegion struct {
		StartLine int64 `json:"startLine"`
	}
	sarifLogical struct {
		Name          string `json:"name"`
		FullyQualName string `json:"fullyQualifiedName"`
		Kind          string `json:"kind"`
	}
)

// sarifLevel maps a severity to a SARIF result level.
func sarifLevel(s contracts.Severity) string {
	if s == contracts.SeverityCritical || s == contracts.SeverityHigh {
		return "error"
	}
	if s == contracts.SeverityMedium {
		return "warning"
	}
	return "note"
}

// securitySeverity is the GitHub code-scanning "security-severity" score
// (0.1-10.0) for a severity; it picks the severity badge in the UI.
func securitySeverity(s contracts.Severity) string {
	if s == contracts.SeverityCritical {
		return "9.5"
	}
	if s == contracts.SeverityHigh {
		return "8.0"
	}
	if s == contracts.SeverityMedium {
		return "5.5"
	}
	return "3.0"
}

func (s sarifRenderer) Render(w io.Writer, r render.Report) error {
	fs := slices.Clone(r.Findings)
	slices.SortFunc(fs, func(a, b contracts.Finding) int {
		return cmp.Or(strings.Compare(a.CheckID, b.CheckID), strings.Compare(a.Resource.ID, b.Resource.ID))
	})
	var rules []sarifRule
	index := map[string]int{}
	var worst []contracts.Severity
	for _, f := range fs {
		i, seen := index[f.CheckID]
		if !seen {
			i = len(rules)
			index[f.CheckID] = i
			rules = append(rules, s.rule(f))
			worst = append(worst, f.Severity)
		}
		if f.Severity.Rank() > worst[i].Rank() {
			worst[i] = f.Severity
			rules[i].DefaultConfiguration.Level = sarifLevel(f.Severity)
			rules[i].Properties["security-severity"] = securitySeverity(f.Severity)
		}
	}
	results := make([]sarifResult, 0, len(fs))
	for _, f := range fs {
		results = append(results, sarifResult{
			RuleID: f.CheckID, RuleIndex: index[f.CheckID], Level: sarifLevel(f.Severity),
			Message:      sarifText{cleanText(f.Title + ": " + f.Detail)},
			Locations:    []sarifLocation{s.location(f.Resource)},
			Fingerprints: map[string]string{"timmy/findingId": f.ID},
			Properties: map[string]any{
				"severity": string(f.Severity), "blastRadius": cleanText(f.BlastRadius), "remediation": cleanText(f.Remediation),
			},
		})
	}
	grade, score := grade(r.Findings)
	inv := sarifInvocation{Successful: len(r.CheckErrors) == 0, EndTime: r.GeneratedAt.UTC().Format("2006-01-02T15:04:05Z07:00")}
	for _, e := range r.CheckErrors {
		inv.Notifications = append(inv.Notifications, sarifNotification{Level: "error", Message: sarifText{cleanText(e)}})
	}
	log := sarifLog{Schema: sarifSchema, Version: sarifVersion, Runs: []sarifRun{{
		Tool:        sarifTool{sarifDriver{Name: "Timmy", Rules: orEmpty(rules)}},
		Invocations: []sarifInvocation{inv},
		Results:     results,
		Properties:  map[string]any{"scanId": cleanText(r.ScanID), "grade": grade, "score": score},
	}}}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(log)
}

func orEmpty(r []sarifRule) []sarifRule {
	if r == nil {
		return []sarifRule{}
	}
	return r
}

// rule builds the rule for f's check from the check's metadata when it is
// registered, otherwise from the finding itself.
func (s sarifRenderer) rule(f contracts.Finding) sarifRule {
	rule := sarifRule{
		ID: f.CheckID, Name: f.CheckID,
		ShortDescription:     sarifText{cleanText(f.Title)},
		Help:                 sarifText{cleanText(f.Remediation)},
		DefaultConfiguration: sarifConfig{Level: sarifLevel(f.Severity)},
		Properties:           map[string]any{"security-severity": securitySeverity(f.Severity)},
	}
	if m, ok := s.d.checks(f.CheckID); ok {
		rule.ShortDescription = sarifText{cleanText(m.Title)}
		rule.FullDescription = &sarifText{cleanText(m.Docs)}
		rule.Properties["tags"] = m.Tags
	}
	return rule
}

// location is the logical location of res plus, when a tf.source fact names a
// file, its physical location.
func (s sarifRenderer) location(res contracts.ResourceRef) sarifLocation {
	loc := sarifLocation{Logical: []sarifLogical{{Name: res.ID, FullyQualName: res.ID, Kind: "resource"}}}
	if s.facts == nil {
		return loc
	}
	fact, ok := s.facts.Value(res.ID, factTFSource)
	if !ok {
		return loc
	}
	hint, ok := fact.Value.(map[string]any)
	if !ok {
		return loc
	}
	file, ok := hint["file"].(string)
	if !ok || file == "" {
		return loc
	}
	phys := &sarifPhysical{Artifact: sarifArtifact{URI: fileURI(file)}}
	if line, ok := lineHint(hint["line"]); ok {
		phys.Region = &sarifRegion{StartLine: line}
	}
	loc.Physical = phys
	return loc
}

// lineHint reads an optional 1-based line number from a tf.source hint.
func lineHint(v any) (int64, bool) {
	f, ok := v.(float64)
	if !ok || f < 1 || f != float64(int64(f)) {
		return 0, false
	}
	return int64(f), true
}

// fileURI renders a path as a URI reference: absolute paths become file URIs,
// relative ones stay relative (to the repository root).
func fileURI(path string) string {
	path = strings.ReplaceAll(path, "\\", "/")
	if strings.HasPrefix(path, "/") {
		return (&url.URL{Scheme: "file", Path: path}).String()
	}
	return (&url.URL{Path: path}).String()
}
