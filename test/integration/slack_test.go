//go:build integration

package integration

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/Silkenmeerkat/timmy/test/integration/harness"
)

const (
	slackSecret   = "integration-signing-secret"
	slackBotToken = "xoxb-integration-token"
	slackAppToken = "xapp-integration-token"
	slackConfig   = noLLM + "slack:\n  enabled: true\n  channel: C0TIMMY\n"
)

var approveFixture = filepath.Join(harness.ModuleRoot(), "test", "fixtures", "slack", "interaction_approve.json")

// slackCall is one request the fake Slack Web API received.
type slackCall struct {
	Method string
	Form   url.Values
}

// fakeSlackAPI is a Slack Web API that records chat.postMessage requests.
type fakeSlackAPI struct {
	srv   *httptest.Server
	mu    sync.Mutex
	calls []slackCall
}

func newFakeSlackAPI(t *testing.T) *fakeSlackAPI {
	t.Helper()
	f := &fakeSlackAPI{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.mu.Lock()
		f.calls = append(f.calls, slackCall{Method: strings.TrimPrefix(r.URL.Path, "/"), Form: r.PostForm})
		n := len(f.calls)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "channel": r.PostForm.Get("channel"), "ts": "1700000000." + strconv.Itoa(1000+n)})
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeSlackAPI) all() []slackCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]slackCall(nil), f.calls...)
}

// waitForCalls waits until the fake has received n calls.
func (f *fakeSlackAPI) waitForCalls(t *testing.T, n int) []slackCall {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if got := f.all(); len(got) >= n {
			return got
		}
	}
	t.Fatalf("Slack API got %d calls, want %d: %+v", len(f.all()), n, f.all())
	return nil
}

func (p *project) slackEnv(api string, extra ...string) []string {
	return append(append([]string{}, p.env...), append([]string{
		"SLACK_BOT_TOKEN=" + slackBotToken, "SLACK_SIGNING_SECRET=" + slackSecret, "TIMMY_SLACK_API_URL=" + api,
	}, extra...)...)
}

func (p *project) runWith(env []string, args ...string) harness.Result {
	p.t.Helper()
	return harness.Run(p.t, p.dir, env, args...)
}

// scanned is a project at level 1 with a scan of the bad plan behind it.
func scanned(t *testing.T, extraConfig string) *project {
	t.Helper()
	p := newProject(t)
	p.config(1, slackConfig+extraConfig)
	harness.WantCode(t, p.run("scan", "--plan", badPlan, "--default-env", "staging"), 0)
	return p
}

func TestSlackPostSendsSummaryStoriesAndApprovalButtons(t *testing.T) {
	p := scanned(t, "")
	api := newFakeSlackAPI(t)
	r := p.runWith(p.slackEnv(api.srv.URL), "slack", "post")
	harness.WantCode(t, r, 0)
	if !strings.Contains(r.Stdout, "Posted scan 1 to C0TIMMY") {
		t.Fatalf("stdout = %q", r.Stdout)
	}
	if strings.Contains(r.Stdout+r.Stderr, slackBotToken) {
		t.Fatal("the bot token was printed")
	}
	calls := api.all()
	if len(calls) < 3 {
		t.Fatalf("calls = %+v, want a summary, stories and drafts", calls)
	}
	head := calls[0]
	if head.Method != "chat.postMessage" || head.Form.Get("channel") != "C0TIMMY" || head.Form.Get("token") != slackBotToken || head.Form.Get("thread_ts") != "" {
		t.Fatalf("summary call = %+v", head)
	}
	if !regexp.MustCompile(`Grade [A-F] \(\d+/100\), \d+ findings?`).MatchString(head.Form.Get("text")) {
		t.Errorf("summary text = %q", head.Form.Get("text"))
	}
	var stories, buttons int
	for _, c := range calls[1:] {
		if c.Form.Get("thread_ts") != "1700000000.1001" {
			t.Errorf("a reply is not in the summary's thread: %+v", c)
		}
		if strings.Contains(c.Form.Get("blocks"), `"action_id":"timmy_approve"`) {
			buttons++
		} else {
			stories++
		}
	}
	if stories == 0 || stories > 5 || buttons != len(p.report().Drafts) || buttons == 0 {
		t.Errorf("%d story replies and %d approval buttons for %d drafts", stories, buttons, len(p.report().Drafts))
	}
}

func TestSlackPostWithoutScanIsAUsageError(t *testing.T) {
	p := newProject(t)
	p.config(1, slackConfig)
	r := p.runWith(p.slackEnv("http://127.0.0.1:1"), "slack", "post")
	harness.WantCode(t, r, 2)
	if !strings.Contains(r.Stderr, "timmy scan") {
		t.Errorf("stderr = %q", r.Stderr)
	}
}

func TestSlackRefusals(t *testing.T) {
	p := newProject(t)
	p.config(0, noLLM) // slack.enabled is false
	r := p.runWith(p.slackEnv("http://127.0.0.1:1"), "slack", "post")
	harness.WantCode(t, r, 2)
	if !strings.Contains(r.Stderr, "slack.enabled") {
		t.Errorf("stderr = %q", r.Stderr)
	}
	harness.WantCode(t, p.runWith(p.slackEnv("http://127.0.0.1:1"), "slack", "serve"), 2)

	p.config(0, slackConfig)
	r = p.runWith(p.env, "slack", "post") // no tokens in the environment
	harness.WantCode(t, r, 2)
	if !strings.Contains(r.Stderr, "SLACK_BOT_TOKEN") {
		t.Errorf("stderr = %q", r.Stderr)
	}
	r = p.runWith(append(append([]string{}, p.env...), "SLACK_BOT_TOKEN="+slackBotToken), "slack", "serve")
	harness.WantCode(t, r, 2)
	if !strings.Contains(r.Stderr, "SLACK_SIGNING_SECRET") {
		t.Errorf("stderr = %q", r.Stderr)
	}

	// A grounded Timmy posts nothing.
	harness.WantCode(t, p.run("grounded", "--reason", "freeze"), 0)
	api := newFakeSlackAPI(t)
	harness.WantCode(t, p.runWith(p.slackEnv(api.srv.URL), "slack", "post"), 3)
	harness.WantCode(t, p.runWith(p.slackEnv(api.srv.URL), "slack", "serve"), 3)
	if len(api.all()) != 0 {
		t.Errorf("a grounded Timmy called Slack: %+v", api.all())
	}
}

// syncBuf is a bytes.Buffer safe for the exec goroutine to write while a test reads.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// serverProc is a running `timmy slack serve`.
type serverProc struct {
	t   *testing.T
	cmd *exec.Cmd
	out *syncBuf
}

func (p *project) startServe(env []string, args ...string) *serverProc {
	p.t.Helper()
	coverDir := os.Getenv("TIMMY_GOCOVERDIR")
	if coverDir == "" {
		coverDir = p.t.TempDir()
	}
	cmd := exec.Command(harness.Binary(p.t), append([]string{"slack", "serve"}, args...)...)
	cmd.Dir = p.dir
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + p.dir, "USER=integration", "GOCOVERDIR=" + coverDir}, env...)
	out := &syncBuf{}
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		p.t.Fatal(err)
	}
	s := &serverProc{t: p.t, cmd: cmd, out: out}
	p.t.Cleanup(func() { _ = cmd.Process.Kill() })
	return s
}

// waitFor returns the first submatch of re once the server printed it.
func (s *serverProc) waitFor(re *regexp.Regexp) string {
	s.t.Helper()
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if m := re.FindStringSubmatch(s.out.String()); m != nil {
			return m[len(m)-1]
		}
	}
	s.t.Fatalf("server never printed %v: %q", re, s.out.String())
	return ""
}

// stop asks the server to stop (SIGTERM) and requires a clean exit.
func (s *serverProc) stop() {
	s.t.Helper()
	if err := s.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		s.t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			s.t.Fatalf("serve exited with %v\n%s", err, s.out.String())
		}
	case <-time.After(15 * time.Second):
		s.t.Fatalf("serve did not stop\n%s", s.out.String())
	}
}

func slackSigned(t *testing.T, base, path, body string, at time.Time) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, base+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	stamp := strconv.FormatInt(at.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(slackSecret))
	mac.Write([]byte("v0:" + stamp + ":" + body))
	req.Header.Set("X-Slack-Request-Timestamp", stamp)
	req.Header.Set("X-Slack-Signature", "v0="+hex.EncodeToString(mac.Sum(nil)))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return req
}

func doSlack(t *testing.T, req *http.Request) (int, string) {
	t.Helper()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func slashBody(user, text string) string {
	return url.Values{"command": {"/timmy"}, "text": {text}, "user_id": {user}, "channel_id": {"C0TIMMY"}}.Encode()
}

func TestSlackServeHTTPApprovalsStatusAndGrounding(t *testing.T) {
	p := scanned(t, "")
	api := newFakeSlackAPI(t)
	srv := p.startServe(p.slackEnv(api.srv.URL), "--listen", "127.0.0.1:0")
	base := "http://" + srv.waitFor(regexp.MustCompile(`Listening for Slack on http://(\S+)`))

	// Requests that are not from Slack are refused.
	bad := slackSigned(t, base, "/slack/commands", slashBody("U1", "grounded"), scanNow)
	bad.Header.Set("X-Slack-Signature", "v0="+strings.Repeat("0", 64))
	if code, _ := doSlack(t, bad); code != http.StatusUnauthorized {
		t.Errorf("forged request: status %d", code)
	}
	stale := slackSigned(t, base, "/slack/commands", slashBody("U1", "grounded"), scanNow.Add(-10*time.Minute))
	if code, _ := doSlack(t, stale); code != http.StatusUnauthorized {
		t.Errorf("stale request: status %d", code)
	}
	if _, err := os.Stat(filepath.Join(p.dir, ".timmy", "GROUNDED")); !os.IsNotExist(err) {
		t.Fatal("a rejected request grounded Timmy")
	}

	// An approval click records an audit event and changes nothing else.
	var drafts []struct {
		Request struct {
			ID string `json:"id"`
		} `json:"request"`
	}
	for _, d := range p.report().Drafts {
		var one struct {
			Request struct {
				ID string `json:"id"`
			} `json:"request"`
		}
		if err := json.Unmarshal(d, &one); err != nil {
			t.Fatal(err)
		}
		drafts = append(drafts, one)
	}
	template, err := os.ReadFile(approveFixture)
	if err != nil {
		t.Fatal(err)
	}
	payload := strings.ReplaceAll(string(template), "__REQUEST_ID__", drafts[0].Request.ID)
	before := p.auditKinds()
	req := slackSigned(t, base, "/slack/interactivity", url.Values{"payload": {payload}}.Encode(), scanNow)
	if code, body := doSlack(t, req); code != http.StatusOK {
		t.Fatalf("interaction: status %d %s", code, body)
	}
	calls := api.waitForCalls(t, 1)
	if len(calls) != 1 || calls[0].Method != "chat.postMessage" || calls[0].Form.Get("text") != "Approvals are recorded but experiments are disabled until v0.2" || calls[0].Form.Get("thread_ts") != "1700000000.000100" {
		t.Fatalf("Slack calls = %+v, want exactly the approval reply in the thread", calls)
	}
	after := p.auditKinds()
	if after["experiment.approval_recorded"] != 1 || len(after) != len(before)+1 {
		t.Fatalf("audit before %v, after %v: want one new approval event and nothing else", before, after)
	}
	events, err := p.memory().AuditLog().Events(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	last := events[len(events)-1]
	if last.Kind != "experiment.approval_recorded" || last.Actor != "slack:U0APPROVER" || last.Payload["request_id"] != drafts[0].Request.ID {
		t.Fatalf("last audit event = %+v", last)
	}

	// /timmy status.
	code, body := doSlack(t, slackSigned(t, base, "/slack/commands", slashBody("U1", "status"), scanNow))
	var status struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(body), &status); err != nil || code != http.StatusOK {
		t.Fatalf("status: %d %s %v", code, body, err)
	}
	for _, want := range []string{"Grounded: no", "Level: 1", "scan 1", "Grade "} {
		if !strings.Contains(status.Text, want) {
			t.Errorf("status %q lacks %q", status.Text, want)
		}
	}

	// /timmy ungrounded cannot release anything; /timmy grounded can ground.
	_, body = doSlack(t, slackSigned(t, base, "/slack/commands", slashBody("U1", "ungrounded"), scanNow))
	if !strings.Contains(body, "timmy ungrounded") {
		t.Errorf("ungrounded reply = %s", body)
	}
	if code, _ := doSlack(t, slackSigned(t, base, "/slack/commands", slashBody("U2", "grounded fire in the server room"), scanNow)); code != http.StatusOK {
		t.Fatalf("grounded: status %d", code)
	}
	lock, err := os.ReadFile(filepath.Join(p.dir, ".timmy", "GROUNDED"))
	if err != nil || !strings.Contains(string(lock), `"by":"slack:U2"`) || !strings.Contains(string(lock), "fire in the server room") {
		t.Fatalf("lock file = %s, %v", lock, err)
	}
	if p.auditKinds()["killswitch.engaged"] != 1 {
		t.Errorf("audit = %v, want killswitch.engaged", p.auditKinds())
	}
	// Grounded: a further click is not recorded.
	req = slackSigned(t, base, "/slack/interactivity", url.Values{"payload": {payload}}.Encode(), scanNow)
	doSlack(t, req)
	api.waitForCalls(t, 2)
	if got := p.auditKinds()["experiment.approval_recorded"]; got != 1 {
		t.Errorf("approvals recorded = %d after grounding, want still 1", got)
	}
	srv.stop()

	// The CLI can still let Timmy out.
	harness.WantCode(t, p.run("ungrounded"), 0)
}

// fakeSocketServer is Slack's Socket Mode endpoint: it sends one slash command
// and relays the acknowledgement.
func fakeSocketServer(t *testing.T, acks chan<- map[string]any) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	mux := http.NewServeMux()
	mux.HandleFunc("/apps.connections.open", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+slackAppToken {
			t.Errorf("apps.connections.open Authorization = %q", r.Header.Get("Authorization"))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "url": "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"})
	})
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_ = conn.WriteJSON(map[string]any{"type": "hello"})
		_ = conn.WriteJSON(map[string]any{
			"type": "slash_commands", "envelope_id": "e1", "accepts_response_payload": true,
			"payload": map[string]string{"command": "/timmy", "text": "status", "user_id": "U1", "channel_id": "C0TIMMY"},
		})
		var ack map[string]any
		if err := conn.ReadJSON(&ack); err == nil {
			acks <- ack
		}
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestSlackServeSocketMode(t *testing.T) {
	p := scanned(t, "  socket_mode: true\n")
	acks := make(chan map[string]any, 1)
	slack := fakeSocketServer(t, acks)
	srv := p.startServe(p.slackEnv(slack.URL, "SLACK_APP_TOKEN="+slackAppToken))
	srv.waitFor(regexp.MustCompile(`(Socket Mode)`))
	select {
	case ack := <-acks:
		payload, _ := ack["payload"].(map[string]any)
		text, _ := payload["text"].(string)
		if ack["envelope_id"] != "e1" || !strings.Contains(text, "Grounded: no") || !strings.Contains(text, "Grade ") {
			t.Fatalf("ack = %v", ack)
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("no acknowledgement\n%s", srv.out.String())
	}
	srv.stop()
	if strings.Contains(srv.out.String(), slackAppToken) || strings.Contains(srv.out.String(), slackBotToken) {
		t.Error("a token was printed")
	}
}
