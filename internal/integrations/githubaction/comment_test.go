package githubaction

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/google/go-cmp/cmp"
)

func TestBuildCommentCarriesTheMarker(t *testing.T) {
	body := BuildComment("# Report\n\nAll fine.\n")
	if !strings.HasPrefix(body, Marker+"\n") || !strings.Contains(body, "# Report") {
		t.Errorf("body = %q", body)
	}
}

func TestBuildCommentTruncatesUnderGitHubsLimit(t *testing.T) {
	long := "# Report\n\n" + strings.Repeat("a finding line é\n", 10000)
	body := BuildComment(long)
	if utf8.RuneCountInString(body) > MaxCommentChars {
		t.Errorf("body has %d characters, limit %d", utf8.RuneCountInString(body), MaxCommentChars)
	}
	if !utf8.ValidString(body) || !strings.HasPrefix(body, Marker) || !strings.Contains(body, TruncationNote) {
		t.Errorf("bad truncated body: valid=%v tail=%q", utf8.ValidString(body), body[len(body)-200:])
	}
	if strings.Contains(body, "line é\nline") { // cut on a line boundary
		t.Error("cut inside a line")
	}
}

func TestBuildCommentClosesAnOpenCodeFence(t *testing.T) {
	long := "```hcl\n" + strings.Repeat("resource \"x\" \"y\" {}\n", 10000)
	body := BuildComment(long)
	if n := strings.Count(body, "```"); n%2 != 0 {
		t.Errorf("unbalanced fences (%d)", n)
	}
}

func TestBuildCommentCutsWithoutNewlines(t *testing.T) {
	body := BuildComment(strings.Repeat("é", 70000))
	if utf8.RuneCountInString(body) > MaxCommentChars || !strings.Contains(body, TruncationNote) {
		t.Errorf("chars=%d", utf8.RuneCountInString(body))
	}
}

// fakeGitHub is an in-memory issue comments API.
type fakeGitHub struct {
	mu       sync.Mutex
	comments []comment
	nextID   int
	requests []string
	auth     []string
	fail     map[string]int // "METHOD path" -> status
	pageSize int
}

type comment struct {
	ID   int64  `json:"id"`
	Body string `json:"body"`
	URL  string `json:"html_url"`
	User user   `json:"user"`
}

type user struct {
	Type string `json:"type"`
}

var (
	bot   = user{Type: "Bot"}
	human = user{Type: "User"}
)

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := r.Method + " " + r.URL.Path
	f.requests = append(f.requests, key)
	f.auth = append(f.auth, r.Header.Get("Authorization"))
	if code := f.fail[key]; code != 0 {
		http.Error(w, "nope", code)
		return
	}
	raw, _ := io.ReadAll(r.Body)
	var in struct{ Body string }
	_ = json.Unmarshal(raw, &in)
	switch {
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/issues/7/comments"):
		size := f.pageSize
		if size == 0 {
			size = 100
		}
		page := 1
		_, _ = fmt.Sscan(r.URL.Query().Get("page"), &page)
		lo, hi := (page-1)*size, min(page*size, len(f.comments))
		var out []comment
		if lo < len(f.comments) {
			out = f.comments[lo:hi]
		}
		_ = json.NewEncoder(w).Encode(out)
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/issues/7/comments"):
		f.nextID++
		c := comment{User: bot, ID: int64(1000 + f.nextID), Body: in.Body, URL: fmt.Sprintf("https://example.test/c/%d", 1000+f.nextID)}
		f.comments = append(f.comments, c)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(c)
	case r.Method == http.MethodPatch && strings.Contains(r.URL.Path, "/issues/comments/"):
		for i := range f.comments {
			if strings.HasSuffix(r.URL.Path, fmt.Sprintf("/%d", f.comments[i].ID)) {
				f.comments[i].Body = in.Body
				_ = json.NewEncoder(w).Encode(f.comments[i])
				return
			}
		}
		http.NotFound(w, r)
	default:
		http.NotFound(w, r)
	}
}

func newFake(t *testing.T) (*fakeGitHub, Client) {
	t.Helper()
	f := &fakeGitHub{fail: map[string]int{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, Client{BaseURL: srv.URL + "/", Token: "s3cr3t-token", HTTP: srv.Client()}
}

func TestUpsertCreatesThenUpdatesTheSameComment(t *testing.T) {
	f, c := newFake(t)
	f.comments = []comment{{ID: 1, Body: "someone else's comment"}}
	ctx := context.Background()

	url, created, err := c.Upsert(ctx, "acme/infra", 7, BuildComment("first"))
	if err != nil || !created || url == "" {
		t.Fatalf("first upsert: %q %v %v", url, created, err)
	}
	url2, created, err := c.Upsert(ctx, "acme/infra", 7, BuildComment("second"))
	if err != nil || created {
		t.Fatalf("second upsert: %v %v", created, err)
	}
	if url2 != url {
		t.Errorf("url changed: %q -> %q", url, url2)
	}
	if len(f.comments) != 2 || !strings.Contains(f.comments[1].Body, "second") || f.comments[0].Body != "someone else's comment" {
		t.Errorf("comments = %+v", f.comments)
	}
	for _, a := range f.auth {
		if a != "Bearer s3cr3t-token" {
			t.Errorf("Authorization = %q", a)
		}
	}
	for _, r := range f.requests {
		if !strings.Contains(r, "/comments") {
			t.Errorf("unexpected endpoint %s", r)
		}
	}
}

func TestUpsertFindsTheMarkerOnLaterPages(t *testing.T) {
	f, c := newFake(t)
	f.pageSize = 2
	for i := range 5 {
		f.comments = append(f.comments, comment{ID: int64(i + 1), Body: "chatter"})
	}
	f.comments = append(f.comments, comment{ID: 99, Body: Marker + "\nold", User: bot})
	_, created, err := c.Upsert(context.Background(), "acme/infra", 7, BuildComment("new"))
	if err != nil || created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	if diff := cmp.Diff(true, strings.Contains(f.comments[5].Body, "new")); diff != "" {
		t.Errorf("marker comment not updated: %+v", f.comments)
	}
}

func TestUpsertErrorsNeverLeakTheToken(t *testing.T) {
	for name, key := range map[string]string{
		"list":   "GET /repos/acme/infra/issues/7/comments",
		"create": "POST /repos/acme/infra/issues/7/comments",
	} {
		t.Run(name, func(t *testing.T) {
			f, c := newFake(t)
			f.fail[key] = http.StatusForbidden
			_, _, err := c.Upsert(context.Background(), "acme/infra", 7, BuildComment("x"))
			if err == nil || !strings.Contains(err.Error(), "403") {
				t.Fatalf("err = %v", err)
			}
			if strings.Contains(err.Error(), "s3cr3t-token") {
				t.Errorf("token leaked: %v", err)
			}
		})
	}
	t.Run("update", func(t *testing.T) {
		f, c := newFake(t)
		f.comments = []comment{{ID: 5, Body: Marker, User: bot}}
		f.fail["PATCH /repos/acme/infra/issues/comments/5"] = http.StatusInternalServerError
		if _, _, err := c.Upsert(context.Background(), "acme/infra", 7, BuildComment("x")); err == nil || !strings.Contains(err.Error(), "500") {
			t.Errorf("err = %v", err)
		}
	})
}

func TestUpsertRedactsTheTokenFromTransportErrors(t *testing.T) {
	c := Client{BaseURL: "http://127.0.0.1:1/s3cr3t-token", Token: "s3cr3t-token", HTTP: http.DefaultClient}
	_, _, err := c.Upsert(context.Background(), "acme/infra", 7, "x")
	if err == nil || strings.Contains(err.Error(), "s3cr3t-token") {
		t.Errorf("err = %v", err)
	}
}

func TestUpsertRejectsBadResponsesAndRequests(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("not json")) }))
	defer bad.Close()
	c := Client{BaseURL: bad.URL, Token: "t", HTTP: bad.Client()}
	if _, _, err := c.Upsert(context.Background(), "acme/infra", 7, "x"); err == nil {
		t.Error("garbage list response accepted")
	}
	if _, _, err := c.Upsert(context.Background(), "no-slash", 7, "x"); err == nil {
		t.Error("bad repository accepted")
	}
	c.BaseURL = "://bad"
	if _, _, err := c.Upsert(context.Background(), "acme/infra", 7, "x"); err == nil {
		t.Error("bad base URL accepted")
	}
}

func TestUpsertRejectsAnUnreadableCreateResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte("[]"))
			return
		}
		_, _ = w.Write([]byte("{"))
	}))
	defer srv.Close()
	c := Client{BaseURL: srv.URL, Token: "t", HTTP: srv.Client()}
	if _, _, err := c.Upsert(context.Background(), "acme/infra", 7, "x"); err == nil {
		t.Error("garbage create response accepted")
	}
}

func TestPullRequestNumber(t *testing.T) {
	for name, tc := range map[string]struct {
		event string
		want  int
		ok    bool
	}{
		"pull_request":        {`{"pull_request":{"number":12}}`, 12, true},
		"number only":         {`{"number":4,"pull_request":{}}`, 4, true},
		"issue comment on PR": {`{"issue":{"number":9,"pull_request":{"url":"x"}}}`, 9, true},
		"issue comment":       {`{"issue":{"number":9}}`, 0, false},
		"push":                {`{"ref":"refs/heads/main"}`, 0, false},
	} {
		t.Run(name, func(t *testing.T) {
			got, ok, err := PullRequestNumber([]byte(tc.event))
			if err != nil || got != tc.want || ok != tc.ok {
				t.Errorf("got %d %v %v", got, ok, err)
			}
		})
	}
	if _, _, err := PullRequestNumber([]byte("{")); err == nil {
		t.Error("garbage event accepted")
	}
}

func TestRedactWithoutATokenKeepsTheMessage(t *testing.T) {
	c := Client{BaseURL: "http://127.0.0.1:1", HTTP: http.DefaultClient}
	_, _, err := c.Upsert(context.Background(), "acme/infra", 7, "x")
	if err == nil || !strings.Contains(err.Error(), "127.0.0.1") {
		t.Errorf("err = %v", err)
	}
}

func TestUpsertIgnoresMarkerCommentsNotWrittenByABot(t *testing.T) {
	f, c := newFake(t)
	f.comments = []comment{
		{ID: 1, Body: Marker + "\nplanted by a human", User: human},
		{ID: 2, Body: Marker + "\nTimmy's", User: bot},
		{ID: 3, Body: Marker + "\nanother bot", User: bot},
	}
	_, created, err := c.Upsert(context.Background(), "acme/infra", 7, BuildComment("new"))
	if err != nil || created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	if !strings.Contains(f.comments[1].Body, "new") || strings.Contains(f.comments[0].Body, "new") || strings.Contains(f.comments[2].Body, "new") {
		t.Errorf("wrong comment updated: %+v", f.comments)
	}
	if got := f.requests[len(f.requests)-1]; got != "PATCH /repos/acme/infra/issues/comments/2" {
		t.Errorf("last request = %s", got)
	}
}

func TestUpsertCreatesWhenOnlyAHumanCarriesTheMarker(t *testing.T) {
	f, c := newFake(t)
	f.comments = []comment{{ID: 1, Body: Marker + "\nmine now", User: human}}
	_, created, err := c.Upsert(context.Background(), "acme/infra", 7, BuildComment("new"))
	if err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	if len(f.comments) != 2 || f.comments[0].Body != Marker+"\nmine now" {
		t.Errorf("comments = %+v", f.comments)
	}
}
