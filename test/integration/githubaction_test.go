//go:build integration

package integration

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Silkenmeerkat/timmy/test/integration/harness"
)

const actionToken = "ghs_integration_secret_token"

// fakeGitHub serves the issue comments endpoints and records every request.
type fakeGitHub struct {
	mu       sync.Mutex
	comments []map[string]any
	requests []string
	deny     bool
}

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r.Method+" "+r.URL.Path)
	if r.Header.Get("Authorization") != "Bearer "+actionToken {
		http.Error(w, "bad credentials", http.StatusUnauthorized)
		return
	}
	if f.deny {
		http.Error(w, "Resource not accessible by integration", http.StatusForbidden)
		return
	}
	raw, _ := io.ReadAll(r.Body)
	var in struct{ Body string }
	_ = json.Unmarshal(raw, &in)
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/infra/issues/7/comments":
		if r.URL.Query().Get("page") != "1" {
			_ = json.NewEncoder(w).Encode([]any{})
			return
		}
		_ = json.NewEncoder(w).Encode(f.comments)
	case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/infra/issues/7/comments":
		c := map[string]any{"user": map[string]any{"type": "Bot"}, "id": len(f.comments) + 1, "body": in.Body, "html_url": "https://example.test/comment"}
		f.comments = append(f.comments, c)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(c)
	case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/repos/acme/infra/issues/comments/"):
		f.comments[0]["body"] = in.Body
		_ = json.NewEncoder(w).Encode(f.comments[0])
	default:
		http.NotFound(w, r)
	}
}

// actionRun is a workspace plus the environment the runner would set.
type actionRun struct {
	p      *project
	gh     *fakeGitHub
	env    map[string]string
	output string
}

func newActionRun(t *testing.T, event string) *actionRun {
	t.Helper()
	gh := &fakeGitHub{}
	srv := httptest.NewServer(gh)
	t.Cleanup(srv.Close)
	p := newProject(t)
	p.config(0, noLLM)
	plan, err := os.ReadFile(badPlan)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(p.dir, "infra"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.dir, "infra", "plan.json"), plan, 0o600); err != nil {
		t.Fatal(err)
	}
	a := &actionRun{p: p, gh: gh, output: filepath.Join(p.dir, "github_output")}
	a.env = map[string]string{
		"INPUT_TERRAFORM-PLAN-JSON": "infra/plan.json",
		"INPUT_CONFIG":              "timmy.yaml",
		"INPUT_GITHUB-TOKEN":        actionToken,
		"GITHUB_API_URL":            srv.URL,
		"GITHUB_REPOSITORY":         "acme/infra",
		"GITHUB_EVENT_PATH":         filepath.Join(harness.ModuleRoot(), "test", "fixtures", "githubaction", event),
		"GITHUB_WORKSPACE":          p.dir,
		"GITHUB_OUTPUT":             a.output,
	}
	return a
}

func (a *actionRun) run() harness.Result {
	a.p.t.Helper()
	var env []string
	for k, v := range a.env {
		env = append(env, k+"="+v)
	}
	return harness.Run(a.p.t, a.p.dir, append(env, a.p.env...), "action")
}

func (a *actionRun) outputs() string {
	a.p.t.Helper()
	b, err := os.ReadFile(a.output)
	if err != nil {
		a.p.t.Fatal(err)
	}
	return string(b)
}

func TestActionCommentsOnThePullRequestAndUpdatesItNextTime(t *testing.T) {
	a := newActionRun(t, "event_pr.json")
	r := a.run()
	harness.WantCode(t, r, 0)
	if len(a.gh.comments) != 1 {
		t.Fatalf("comments = %v\n%s", a.gh.comments, r.Stdout)
	}
	body, _ := a.gh.comments[0]["body"].(string)
	if !strings.HasPrefix(body, "<!-- timmy-report -->\n") || !strings.Contains(body, "aws.rds.single_az") {
		t.Errorf("comment body:\n%s", body)
	}
	if !strings.Contains(r.Stdout, "Posted the pull request comment: https://example.test/comment") {
		t.Errorf("stdout:\n%s", r.Stdout)
	}
	out := a.outputs()
	if !strings.Contains(out, "grade=") || !strings.Contains(out, "findings=") || !strings.Contains(out, "sarif-file=") {
		t.Errorf("outputs:\n%s", out)
	}
	sarifPath := filepath.Join(a.p.dir, "out", "report.sarif")
	var sarif struct {
		Version string `json:"version"`
	}
	raw, err := os.ReadFile(sarifPath)
	if err != nil || json.Unmarshal(raw, &sarif) != nil || sarif.Version != "2.1.0" {
		t.Errorf("sarif: %v %s", err, raw)
	}
	if _, err := os.Stat(filepath.Join(a.p.dir, "out", "experiments")); err == nil {
		t.Error("the action drafted experiments at level 0")
	}

	harness.WantCode(t, a.run(), 0)
	if len(a.gh.comments) != 1 {
		t.Errorf("second run created another comment: %d", len(a.gh.comments))
	}
	for _, req := range a.gh.requests {
		if !strings.Contains(req, "/comments") {
			t.Errorf("unexpected API request %q", req)
		}
	}
}

func TestActionFailsAtFailOnButStillReports(t *testing.T) {
	a := newActionRun(t, "event_pr.json")
	a.env["INPUT_FAIL-ON"] = "low"
	r := a.run()
	harness.WantCode(t, r, 5)
	if len(a.gh.comments) != 1 || !strings.Contains(a.outputs(), "grade=") {
		t.Errorf("comment and outputs expected even when failing: %v", a.gh.comments)
	}
}

func TestActionOnAPushSkipsTheComment(t *testing.T) {
	a := newActionRun(t, "event_push.json")
	r := a.run()
	harness.WantCode(t, r, 0)
	if len(a.gh.requests) != 0 || !strings.Contains(r.Stdout, "::notice::") {
		t.Errorf("requests %v\n%s", a.gh.requests, r.Stdout)
	}
	if _, err := os.Stat(filepath.Join(a.p.dir, "out", "report.sarif")); err != nil {
		t.Error(err)
	}
}

func TestActionNeverLeaksTheTokenAndSurvivesADeniedComment(t *testing.T) {
	a := newActionRun(t, "event_pr.json")
	a.gh.deny = true
	r := a.run()
	harness.WantCode(t, r, 0)
	if !strings.Contains(r.Stdout, "::warning::") || !strings.Contains(r.Stdout, "403") {
		t.Errorf("stdout:\n%s", r.Stdout)
	}
	if strings.Contains(r.Stdout+r.Stderr, actionToken) {
		t.Error("the token was logged")
	}
}

func TestActionWithoutAPlanIsAUsageError(t *testing.T) {
	a := newActionRun(t, "event_pr.json")
	delete(a.env, "INPUT_TERRAFORM-PLAN-JSON")
	r := a.run()
	harness.WantCode(t, r, 2)
	if !strings.Contains(r.Stderr, "terraform-plan-json") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
}
