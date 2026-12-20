package slack

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Silkenmeerkat/timmy/internal/cli"
	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/internal/memory"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// syncBuffer is a bytes.Buffer safe to read while a command still writes.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// project is a state directory with a seeded memory database.
type project struct {
	t     *testing.T
	state string
	deps  *cli.Deps
	out   *syncBuffer
	env   map[string]string
}

func newProject(t *testing.T) *project {
	t.Helper()
	state := t.TempDir()
	cfg := config.Default()
	cfg.Level = contracts.LevelDare
	cfg.Slack = config.Slack{Enabled: true, Channel: "C0TIMMY"}
	out := &syncBuffer{}
	return &project{t: t, state: state, out: out,
		deps: &cli.Deps{Config: cfg, StateDir: state, Clock: contracts.FixedClock(now), Stdout: out, Stderr: out, Actor: "user:test"},
		env:  map[string]string{"SLACK_BOT_TOKEN": "xoxb-test-token"},
	}
}

func (p *project) getenv(k string) string { return p.env[k] }

// seed stores one scan with a finding and a story.
func (p *project) seed() {
	p.t.Helper()
	ctx := context.Background()
	store, err := memory.Open(ctx, "sqlite://"+filepath.Join(p.state, "timmy.db"), contracts.FixedClock(scanStart))
	if err != nil {
		p.t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	ref := contracts.ResourceRef{Provider: contracts.ProviderAWS, Kind: "rds.db_instance", ID: "db1", Region: "us-east-1"}
	fact, err := contracts.NewFact(ref, "rds.backup_retention_days", 0, "aws:rds:Describe", scanStart)
	if err != nil {
		p.t.Fatal(err)
	}
	meta := contracts.CheckMeta{ID: "aws.rds.no_backups", Title: "no backups", Provider: "aws", ResourceKinds: []string{"rds.db_instance"}, DefaultSeverity: contracts.SeverityHigh, Docs: "https://example.test/docs"}
	finding, err := contracts.NewFinding(meta, ref, contracts.FindingInput{Detail: "retention is 0", Evidence: []string{fact.ID}, BlastRadius: "all orders", Remediation: "set retention to 7"})
	if err != nil {
		p.t.Fatal(err)
	}
	id, err := store.StartScan(ctx)
	if err != nil {
		p.t.Fatal(err)
	}
	if err := store.RecordFacts(ctx, id, []contracts.Fact{fact}); err != nil {
		p.t.Fatal(err)
	}
	if _, err := store.RecordFindings(ctx, id, []contracts.Finding{finding}); err != nil {
		p.t.Fatal(err)
	}
	story := contracts.Story{FindingIDs: []string{finding.ID}, Rank: 1, Headline: "Orders die with db1", Narrative: "No backups.", CitedFactIDs: []string{fact.ID}}
	if err := store.RecordStories(ctx, id, []contracts.Story{story}); err != nil {
		p.t.Fatal(err)
	}
}

func (p *project) run(ctx context.Context, args ...string) error {
	p.t.Helper()
	cmd := Command(p.deps, Env{Getenv: p.getenv})
	cmd.SetArgs(args)
	cmd.SetOut(p.out)
	cmd.SetErr(p.out)
	return cmd.ExecuteContext(ctx)
}

func wantUsage(t *testing.T, err error, substr string) {
	t.Helper()
	if err == nil || cli.ExitCodeOf(err) != cli.ExitUsage || !strings.Contains(err.Error(), substr) {
		t.Fatalf("err = %v (exit %d), want a usage error containing %q", err, cli.ExitCodeOf(err), substr)
	}
	if strings.Contains(err.Error(), "xoxb-test-token") {
		t.Fatalf("error leaks the bot token: %v", err)
	}
}

func TestCommandsRefuseWhenSlackIsDisabled(t *testing.T) {
	for _, args := range [][]string{{"post"}, {"serve"}} {
		p := newProject(t)
		p.deps.Config.Slack.Enabled = false
		wantUsage(t, p.run(context.Background(), args...), "slack.enabled")
	}
}

func TestCommandsNeedTheBotToken(t *testing.T) {
	for _, args := range [][]string{{"post"}, {"serve"}} {
		p := newProject(t)
		delete(p.env, "SLACK_BOT_TOKEN")
		wantUsage(t, p.run(context.Background(), args...), "SLACK_BOT_TOKEN")
	}
}

func TestPostSendsTheLastScan(t *testing.T) {
	p := newProject(t)
	p.seed()
	fs := newFakeSlack(t)
	p.env["TIMMY_SLACK_API_URL"] = fs.srv.URL
	if err := p.run(context.Background(), "post"); err != nil {
		t.Fatal(err)
	}
	calls := fs.all()
	if len(calls) != 2 {
		t.Fatalf("calls = %+v, want the summary and one story", calls)
	}
	if calls[0].Form.Get("channel") != "C0TIMMY" || calls[0].Form.Get("token") != "xoxb-test-token" || !strings.Contains(calls[0].Form.Get("text"), "scan 1") {
		t.Fatalf("summary call = %v", calls[0].Form)
	}
	if calls[1].Form.Get("thread_ts") == "" || !strings.Contains(calls[1].Form.Get("text"), "Orders die with db1") {
		t.Fatalf("story call = %v", calls[1].Form)
	}
	if !strings.Contains(p.out.String(), "Posted scan 1 to C0TIMMY") {
		t.Fatalf("stdout = %q", p.out.String())
	}
}

func TestPostCommandErrors(t *testing.T) {
	p := newProject(t)
	p.deps.Config.Slack.Channel = ""
	wantUsage(t, p.run(context.Background(), "post"), "slack.channel")

	p = newProject(t) // no scan yet
	wantUsage(t, p.run(context.Background(), "post"), "timmy scan")

	p = newProject(t)
	p.deps.Config.Storage.URL = "mysql://nope"
	if err := p.run(context.Background(), "post"); err == nil {
		t.Fatal("post with an unusable database succeeded")
	}

	p = newProject(t)
	p.seed()
	fs := newFakeSlack(t)
	fs.fail = "channel_not_found"
	p.env["TIMMY_SLACK_API_URL"] = fs.srv.URL
	err := p.run(context.Background(), "post")
	if err == nil || !strings.Contains(err.Error(), "channel_not_found") || strings.Contains(err.Error(), "xoxb") {
		t.Fatalf("err = %v", err)
	}
}

func TestStorageURLFollowsTheStateDirForTheDefaultOnly(t *testing.T) {
	cfg := config.Default()
	if got := storageURL(cfg, ".timmy"); got != "sqlite://.timmy/timmy.db" {
		t.Errorf("default state dir: %q", got)
	}
	if got := storageURL(cfg, "/var/timmy"); got != "sqlite:///var/timmy/timmy.db" {
		t.Errorf("custom state dir: %q", got)
	}
	cfg.Storage.URL = "postgres://db/timmy"
	if got := storageURL(cfg, "/var/timmy"); got != "postgres://db/timmy" {
		t.Errorf("explicit url: %q", got)
	}
}

func TestOpenStoreReturnsAUsableStore(t *testing.T) {
	p := newProject(t)
	p.seed()
	h := handlerFor(p.deps, nil)
	store, err := h.Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if sc, err := store.LatestScan(context.Background()); err != nil || sc.ID != 1 {
		t.Fatalf("scan = %+v, %v", sc, err)
	}
	p.deps.Config.Storage.URL = "mysql://nope"
	if s, err := handlerFor(p.deps, nil).Open(context.Background()); err == nil || s != nil {
		t.Fatalf("Open on a bad url = %v, %v, want a nil store and an error", s, err)
	}
}

var listening = regexp.MustCompile(`Listening for Slack on http://(\S+)`)

func TestServeHTTP(t *testing.T) {
	p := newProject(t)
	p.seed()
	p.env["SLACK_SIGNING_SECRET"] = testSecret
	fs := newFakeSlack(t)
	p.env["TIMMY_SLACK_API_URL"] = fs.srv.URL
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- p.run(ctx, "serve", "--listen", "127.0.0.1:0") }()

	var addr string
	for deadline := time.Now().Add(5 * time.Second); addr == "" && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if m := listening.FindStringSubmatch(p.out.String()); m != nil {
			addr = m[1]
		}
	}
	if addr == "" {
		t.Fatalf("server never announced its address: %q", p.out.String())
	}
	req := signed(t, "/slack/commands", form("text", "status", "user_id", "U1"), now)
	httpReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+addr+"/slack/commands", req.Body)
	httpReq.Header = req.Header
	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "Grade ") || !strings.Contains(string(body), "Level: 1") {
		t.Fatalf("status %d body %s", resp.StatusCode, body)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("serve = %v, want a clean stop", err)
	}
}

func TestServeHTTPErrors(t *testing.T) {
	p := newProject(t)
	wantUsage(t, p.run(context.Background(), "serve"), "SLACK_SIGNING_SECRET")

	p = newProject(t)
	p.env["SLACK_SIGNING_SECRET"] = testSecret
	err := p.run(context.Background(), "serve", "--listen", "256.0.0.1:99999")
	if err == nil || cli.ExitCodeOf(err) != cli.ExitError {
		t.Fatalf("err = %v, want a listen failure", err)
	}
}

func TestServeSocketMode(t *testing.T) {
	p := newProject(t)
	p.deps.Config.Slack.SocketMode = true
	wantUsage(t, p.run(context.Background(), "serve"), "SLACK_APP_TOKEN")

	p = newProject(t)
	p.seed()
	p.deps.Config.Slack.SocketMode = true
	p.env["SLACK_APP_TOKEN"] = "xapp-test-token"
	fs := newFakeSocketMode(t, envelope("e1", "slash_commands", map[string]string{"command": "/timmy", "text": "status", "user_id": "U1"}))
	p.env["TIMMY_SLACK_API_URL"] = fs.srv.URL
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- p.run(ctx, "serve") }()
	ack := fs.ack(t)
	payload, _ := ack["payload"].(map[string]any)
	if !strings.Contains(payload["text"].(string), "Grade ") {
		t.Fatalf("ack = %v", ack)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("serve = %v", err)
	}
	if !strings.Contains(p.out.String(), "Socket Mode") {
		t.Fatalf("stdout = %q", p.out.String())
	}
}

func TestServeSocketModeBadAppToken(t *testing.T) {
	p := newProject(t)
	p.deps.Config.Slack.SocketMode = true
	p.env["SLACK_APP_TOKEN"] = "xapp-test-token"
	fs := newFakeSocketMode(t)
	fs.openErr = "invalid_auth"
	p.env["TIMMY_SLACK_API_URL"] = fs.srv.URL
	err := p.run(context.Background(), "serve")
	if err == nil || !strings.Contains(err.Error(), "invalid_auth") || strings.Contains(err.Error(), "xapp-") {
		t.Fatalf("err = %v", err)
	}
}
