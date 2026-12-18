// Package validate is the output validator of the writing-remediations skill.
// Timmy runs it in-process on every decoded Remediation; the model never runs
// it. A remediation is text for a human to review and apply, so the validator
// also refuses snippets that destroy data or weaken its protection
// (docs/PLAN.md §2 rules 1 and 4).
package validate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	// MaxSnippetBytes keeps a snippet small enough for a PR comment or Slack
	// thread; larger fixes belong in a reviewed change, not a suggestion.
	MaxSnippetBytes = 8000
	// MaxExplanationRunes allows one short paragraph of reasoning.
	MaxExplanationRunes = 600

	formatTerraform  = "terraform"
	formatKubernetes = "kubernetes_yaml"
	formatText       = "text"
	// allowedFormats is shown in the error message for an unknown format.
	allowedFormats = formatTerraform + ", " + formatKubernetes + ", " + formatText

	dataTagFragment   = "<data"
	dataCloseFragment = "</data"
)

// destructive matches commands and settings that delete data or switch off the
// safeguards around it. Whitespace around "=" is flexible and case is ignored.
var destructive = regexp.MustCompile(`(?i)` + strings.Join([]string{
	`terraform\s+destroy`,
	`force_destroy\s*=\s*true`,
	`skip_final_snapshot\s*=\s*true`,
	`deletion_protection\s*=\s*false`,
	`prevent_destroy\s*=\s*false`,
	`kubectl\s+delete`,
	`aws\s+\S+\s+(?:delete|remove)-\S+`,
	`aws\s+s3\s+(?:rm|rb)\b`,
	`\brm\s+-\w*r`,
	`\|\s*(?:sh|bash)\b`,
}, "|"))

var (
	terraformBlock = regexp.MustCompile(`(?m)^\s*(?:resource|module)\s+"`)
	apiVersionLine = regexp.MustCompile(`(?m)^\s*apiVersion:`)
	kindLine       = regexp.MustCompile(`(?m)^\s*kind:`)
)

type remediation struct {
	FindingID   string `json:"finding_id"`
	Format      string `json:"format"`
	Snippet     string `json:"snippet"`
	Explanation string `json:"explanation"`
}

// Validate checks a Remediation (as a value, pointer or generic map) and
// returns one message per problem; an empty result means it passed.
func Validate(output any) []string {
	raw, err := json.Marshal(output)
	if err != nil {
		return []string{fmt.Sprintf("output is not a Remediation: %v", err)}
	}
	var r remediation
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return []string{fmt.Sprintf("output is not a Remediation (want finding_id, format, snippet, explanation): %v", err)}
	}

	var msgs []string
	add := func(format string, args ...any) { msgs = append(msgs, fmt.Sprintf(format, args...)) }

	if strings.TrimSpace(r.FindingID) == "" {
		add("finding_id is empty; copy the id of the finding you are fixing")
	}
	msgs = append(msgs, checkSnippet(r)...)
	if strings.TrimSpace(r.Explanation) == "" {
		add("explanation is empty; say in a sentence or two why the change fixes the finding")
	}
	if got := utf8.RuneCountInString(r.Explanation); got > MaxExplanationRunes {
		add("explanation has %d characters, max %d; shorten it", got, MaxExplanationRunes)
	}
	for _, f := range []struct{ name, text string }{{"snippet", r.Snippet}, {"explanation", r.Explanation}} {
		lower := strings.ToLower(f.text)
		if strings.Contains(lower, dataTagFragment) || strings.Contains(lower, dataCloseFragment) {
			add("%s contains a <data> tag; never copy data blocks into output", f.name)
		}
	}
	return msgs
}

func checkSnippet(r remediation) []string {
	var msgs []string
	add := func(format string, args ...any) { msgs = append(msgs, fmt.Sprintf(format, args...)) }
	empty := strings.TrimSpace(r.Snippet) == ""

	if r.Format == formatText {
		if !empty {
			add("snippet must be empty for format %s; put prose in explanation", formatText)
		}
		return msgs
	}
	if r.Format != formatTerraform && r.Format != formatKubernetes {
		return append(msgs, fmt.Sprintf("format %q is not allowed; use one of %s", r.Format, allowedFormats))
	}
	if empty {
		return append(msgs, fmt.Sprintf("snippet is empty for format %s; provide the change, or use format %s", r.Format, formatText))
	}
	if len(r.Snippet) > MaxSnippetBytes {
		add("snippet is %d bytes, max %d; propose a smaller change", len(r.Snippet), MaxSnippetBytes)
	}
	if r.Format == formatTerraform && !terraformBlock.MatchString(r.Snippet) {
		add(`terraform snippet must declare a resource "..." or module "..." block`)
	}
	if r.Format == formatKubernetes && !apiVersionLine.MatchString(r.Snippet) {
		add("kubernetes_yaml snippet must contain apiVersion:")
	}
	if r.Format == formatKubernetes && !kindLine.MatchString(r.Snippet) {
		add("kubernetes_yaml snippet must contain kind:")
	}
	if m := destructive.FindString(r.Snippet); m != "" {
		add("snippet contains %q, which destroys data or weakens protection; propose a non-destructive change", m)
	}
	return msgs
}
