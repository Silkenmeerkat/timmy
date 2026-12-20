package slack

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

const testSecret = "s3cr3t-signing"

// signed builds a request to path with a valid Slack signature made at ts.
func signed(t *testing.T, path, body string, ts time.Time) *http.Request {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	stamp := strconv.FormatInt(ts.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(testSecret))
	mac.Write([]byte("v0:" + stamp + ":" + body))
	req.Header.Set("X-Slack-Request-Timestamp", stamp)
	req.Header.Set("X-Slack-Signature", "v0="+hex.EncodeToString(mac.Sum(nil)))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return req
}

func serve(t *testing.T, r *rig, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	h, err := NewHTTPHandler(r.h, testSecret)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func form(kv ...string) string {
	v := url.Values{}
	for i := 0; i < len(kv); i += 2 {
		v.Set(kv[i], kv[i+1])
	}
	return v.Encode()
}

func TestNewHTTPHandlerNeedsASecret(t *testing.T) {
	if _, err := NewHTTPHandler(newRig(t).h, ""); err == nil || !strings.Contains(err.Error(), "SLACK_SIGNING_SECRET") {
		t.Fatalf("err = %v, want a pointer to SLACK_SIGNING_SECRET", err)
	}
}

func TestHTTPSlashCommand(t *testing.T) {
	r := newRig(t)
	body := form("command", "/timmy", "text", "grounded the sky is falling", "user_id", "U9", "channel_id", "C5")
	rec := serve(t, r, signed(t, "/slack/commands", body, now))
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("status %d, type %q, body %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body)
	}
	var got map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["response_type"] != "in_channel" || !strings.Contains(got["text"], "grounded") {
		t.Fatalf("response = %v", got)
	}
	if st := r.sw.Status(); !st.Grounded || st.By != "slack:U9" || st.Reason != "the sky is falling" {
		t.Fatalf("state = %+v", st)
	}
}

func TestHTTPSlashCommandIsEphemeralByDefault(t *testing.T) {
	r := newRig(t)
	rec := serve(t, r, signed(t, "/slack/commands", form("text", "status", "user_id", "U9"), now))
	var got map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["response_type"] != "ephemeral" || !strings.Contains(got["text"], "Grounded: no") {
		t.Fatalf("response = %v", got)
	}
}

func TestHTTPInteractivity(t *testing.T) {
	r := newRig(t)
	cb := approval("U7", "exp-1")
	raw, _ := json.Marshal(cb)
	rec := serve(t, r, signed(t, "/slack/interactivity", form("payload", string(raw)), now))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if len(r.store.events) != 1 || r.store.events[0].Kind != "experiment.approval_recorded" {
		t.Fatalf("events = %v", r.store.events)
	}
	if calls := r.slack.all(); len(calls) != 1 || calls[0].Form.Get("text") != ApprovalReply {
		t.Fatalf("calls = %+v", calls)
	}
}

func TestHTTPInteractivityFailures(t *testing.T) {
	r := newRig(t)
	if rec := serve(t, r, signed(t, "/slack/interactivity", form("payload", "{nope"), now)); rec.Code != http.StatusBadRequest {
		t.Errorf("bad payload: status %d", rec.Code)
	}
	r.store.auditErr = context.DeadlineExceeded
	raw, _ := json.Marshal(approval("U7", "exp-1"))
	rec := serve(t, r, signed(t, "/slack/interactivity", form("payload", string(raw)), now))
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "deadline") {
		t.Errorf("handler failure: status %d body %q, want a 500 that does not leak the cause", rec.Code, rec.Body)
	}
}

func TestHTTPRejectsUnsignedAndForgedRequests(t *testing.T) {
	body := form("text", "grounded", "user_id", "U1")
	missing := httptest.NewRequest(http.MethodPost, "/slack/commands", strings.NewReader(body))
	forged := signed(t, "/slack/commands", body, now)
	forged.Header.Set("X-Slack-Signature", "v0="+strings.Repeat("0", 64))
	tampered := signed(t, "/slack/commands", body, now)
	tampered.Body = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body+"x")).Body
	badStamp := signed(t, "/slack/commands", body, now)
	badStamp.Header.Set("X-Slack-Request-Timestamp", "yesterday")
	for name, req := range map[string]*http.Request{"missing": missing, "forged": forged, "tampered": tampered, "bad timestamp": badStamp} {
		r := newRig(t)
		rec := serve(t, r, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status %d, want 401", name, rec.Code)
		}
		if r.sw.Status().Grounded {
			t.Errorf("%s: the command ran", name)
		}
		if strings.Contains(rec.Body.String(), testSecret) {
			t.Errorf("%s: body leaks the secret", name)
		}
	}
}

func TestHTTPRejectsStaleAndFutureTimestamps(t *testing.T) {
	body := form("text", "grounded", "user_id", "U1")
	cases := map[string]struct {
		at   time.Time
		want int
	}{
		"fresh edge":  {now.Add(-maxClockSkew), http.StatusOK},
		"stale":       {now.Add(-maxClockSkew - time.Second), http.StatusUnauthorized},
		"future":      {now.Add(maxClockSkew + time.Second), http.StatusUnauthorized},
		"future edge": {now.Add(maxClockSkew), http.StatusOK},
	}
	for name, c := range cases {
		r := newRig(t)
		rec := serve(t, r, signed(t, "/slack/commands", body, c.at))
		if rec.Code != c.want {
			t.Errorf("%s: status %d, want %d", name, rec.Code, c.want)
		}
		if grounded := r.sw.Status().Grounded; grounded != (c.want == http.StatusOK) {
			t.Errorf("%s: grounded = %v", name, grounded)
		}
	}
}

func TestHTTPRejectsOtherMethodsPathsAndBigBodies(t *testing.T) {
	r := newRig(t)
	get := httptest.NewRequest(http.MethodGet, "/slack/commands", nil)
	if rec := serve(t, r, get); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET: status %d", rec.Code)
	}
	if rec := serve(t, r, signed(t, "/elsewhere", "a=b", now)); rec.Code != http.StatusNotFound {
		t.Errorf("unknown path: status %d", rec.Code)
	}
	big := signed(t, "/slack/commands", "text="+strings.Repeat("a", maxBodyBytes+1), now)
	if rec := serve(t, r, big); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("big body: status %d", rec.Code)
	}
	badForm := signed(t, "/slack/commands", "text=%zz", now)
	if rec := serve(t, r, badForm); rec.Code != http.StatusBadRequest {
		t.Errorf("bad form: status %d", rec.Code)
	}
	badForm = signed(t, "/slack/interactivity", "payload=%zz", now)
	if rec := serve(t, r, badForm); rec.Code != http.StatusBadRequest {
		t.Errorf("bad interaction form: status %d", rec.Code)
	}
}

func TestServeStopsWhenTheContextEnds(t *testing.T) {
	r := newRig(t)
	h, err := NewHTTPHandler(r.h, testSecret)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, ln, h) }()

	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+ln.Addr().String()+"/slack/commands", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("status %d", resp.StatusCode)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Serve = %v, want nil after a clean shutdown", err)
	}
}

func TestServeReportsListenerFailure(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = ln.Close()
	if err := Serve(context.Background(), ln, http.NotFoundHandler()); err == nil {
		t.Fatal("Serve on a closed listener succeeded")
	}
}

type brokenBody struct{}

func (brokenBody) Read([]byte) (int, error) { return 0, net.ErrClosed }

func TestHTTPUnreadableBody(t *testing.T) {
	req := signed(t, "/slack/commands", "a=b", now)
	req.Body = io.NopCloser(brokenBody{})
	if rec := serve(t, newRig(t), req); rec.Code != http.StatusBadRequest {
		t.Fatalf("status %d, want 400", rec.Code)
	}
}
