package slack

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync"
	"testing"

	slackapi "github.com/slack-go/slack"
)

// call is one request the fake Slack API received.
type call struct {
	Method string // "chat.postMessage"
	Auth   string // the Authorization header
	Form   url.Values
}

// fakeSlack is an httptest Slack Web API that records every request.
type fakeSlack struct {
	srv   *httptest.Server
	mu    sync.Mutex
	calls []call
	// fail makes every method answer {"ok":false,"error":fail}.
	fail string
}

func newFakeSlack(t *testing.T) *fakeSlack {
	t.Helper()
	f := &fakeSlack{}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeSlack) serve(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	f.mu.Lock()
	f.calls = append(f.calls, call{Method: r.URL.Path[1:], Auth: r.Header.Get("Authorization"), Form: r.PostForm})
	n := len(f.calls)
	fail := f.fail
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if fail != "" {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": fail})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "channel": r.PostForm.Get("channel"), "ts": "1700000000." + strconv.Itoa(1000+n)})
}

// api is a real slack-go client pointed at the fake.
func (f *fakeSlack) api() *slackapi.Client {
	return slackapi.New("xoxb-test-token", slackapi.OptionAPIURL(f.srv.URL+"/"))
}

func (f *fakeSlack) all() []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]call(nil), f.calls...)
}

// blocksOf decodes the "blocks" form field of c.
func blocksOf(t *testing.T, c call) slackapi.Blocks {
	t.Helper()
	var b slackapi.Blocks
	if err := json.Unmarshal([]byte(c.Form.Get("blocks")), &b); err != nil {
		t.Fatalf("blocks of %v: %v", c.Form, err)
	}
	return b
}

// failingAfter lets ok posts through, then fails every post with "boom".
type failingAfter struct {
	API
	ok int
}

func (f *failingAfter) PostMessageContext(ctx context.Context, ch string, o ...slackapi.MsgOption) (string, string, error) {
	if f.ok > 0 {
		f.ok--
		return f.API.PostMessageContext(ctx, ch, o...)
	}
	return "", "", errors.New("boom")
}

func jsonOf(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}
