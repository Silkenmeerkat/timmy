package githubaction

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"
)

const (
	// Marker is the hidden HTML comment that identifies Timmy's pull request comment.
	Marker = "<!-- timmy-report -->"
	// MaxCommentChars is GitHub's limit for a comment body.
	MaxCommentChars = 65536
	// TruncationNote ends a report that was too long for one comment.
	TruncationNote = "_The report was too long for a comment and was cut here. The full report is in the `timmy-report` files of this run._"

	perPage  = 100
	maxPages = 50 // 5000 comments: far more than a pull request should have
)

// BuildComment is the comment body for a Markdown report: the hidden marker,
// then the report, cut on a line boundary under GitHub's limit when it is too
// long (with an open code fence closed and a note saying so).
func BuildComment(markdown string) string {
	body := Marker + "\n" + markdown
	if utf8.RuneCountInString(body) <= MaxCommentChars {
		return body
	}
	tail := "\n\n" + TruncationNote
	budget := MaxCommentChars - utf8.RuneCountInString(tail) - len("\n```") // room for a closing fence
	cut := []rune(body)[:budget]
	head := string(cut)
	if i := strings.LastIndex(head, "\n"); i > len(Marker) {
		head = head[:i]
	}
	if strings.Count(head, "```")%2 == 1 {
		head += "\n```"
	}
	return head + tail
}

// Client is the slice of the GitHub REST API the action uses: issue comments.
type Client struct {
	BaseURL string // GITHUB_API_URL
	Token   string // never logged or put in an error
	HTTP    *http.Client
}

type apiComment struct {
	ID   int64  `json:"id"`
	Body string `json:"body"`
	URL  string `json:"html_url"`
	User struct {
		Type string `json:"type"`
	} `json:"user"`
}

// Upsert makes body the comment of pull request pr in repo ("owner/name"): it
// updates the first comment that carries Marker and was written by a bot
// (github-actions[bot] for GITHUB_TOKEN; anyone can paste the marker), else creates one. It returns
// the comment's URL and whether it was created.
func (c Client) Upsert(ctx context.Context, repo string, pr int, body string) (string, bool, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || owner == "" || name == "" {
		return "", false, fmt.Errorf("repository %q must be owner/name", repo)
	}
	list := fmt.Sprintf("/repos/%s/%s/issues/%d/comments", url.PathEscape(owner), url.PathEscape(name), pr)
	existing, err := c.find(ctx, list)
	if err != nil {
		return "", false, err
	}
	payload := map[string]string{"body": body}
	var got apiComment
	if existing != nil {
		err = c.do(ctx, http.MethodPatch, fmt.Sprintf("/repos/%s/%s/issues/comments/%d", url.PathEscape(owner), url.PathEscape(name), existing.ID), payload, &got)
		return got.URL, false, err
	}
	err = c.do(ctx, http.MethodPost, list, payload, &got)
	return got.URL, true, err
}

// find returns the first bot-written comment carrying Marker, paging through all of them.
func (c Client) find(ctx context.Context, list string) (*apiComment, error) {
	for page := 1; page <= maxPages; page++ {
		var comments []apiComment
		if err := c.do(ctx, http.MethodGet, fmt.Sprintf("%s?per_page=%d&page=%d", list, perPage, page), nil, &comments); err != nil {
			return nil, err
		}
		for i := range comments {
			if comments[i].User.Type == "Bot" && strings.Contains(comments[i].Body, Marker) {
				return &comments[i], nil
			}
		}
		if len(comments) == 0 { // the server may clamp per_page, so only an empty page ends the listing
			break
		}
	}
	return nil, nil
}

func (c Client) do(ctx context.Context, method, path string, in, out any) error {
	var rd io.Reader
	if in != nil {
		raw, _ := json.Marshal(in) // a map of strings always marshals
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.BaseURL, "/")+path, rd)
	if err != nil {
		return c.redact(err)
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return c.redact(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return c.redact(fmt.Errorf("github: %s %s: %s: %s", method, strings.SplitN(path, "?", 2)[0], resp.Status, strings.TrimSpace(string(snippet))))
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return c.redact(fmt.Errorf("github: %s %s: unreadable response: %w", method, strings.SplitN(path, "?", 2)[0], err))
	}
	return nil
}

// redact removes the token from an error message.
func (c Client) redact(err error) error {
	if c.Token == "" {
		return err
	}
	return fmt.Errorf("%s", strings.ReplaceAll(err.Error(), c.Token, "***"))
}

// PullRequestNumber reads the pull request number from the event payload
// (GITHUB_EVENT_PATH). Pushes and other events have none: ok is false.
func PullRequestNumber(event []byte) (int, bool, error) {
	var e struct {
		Number      int `json:"number"`
		PullRequest *struct {
			Number int `json:"number"`
		} `json:"pull_request"`
		Issue *struct {
			Number      int              `json:"number"`
			PullRequest *json.RawMessage `json:"pull_request"`
		} `json:"issue"`
	}
	if err := json.Unmarshal(event, &e); err != nil {
		return 0, false, fmt.Errorf("reading the event payload: %w", err)
	}
	switch {
	case e.PullRequest != nil && e.PullRequest.Number != 0:
		return e.PullRequest.Number, true, nil
	case e.PullRequest != nil && e.Number != 0:
		return e.Number, true, nil
	case e.Issue != nil && e.Issue.PullRequest != nil:
		return e.Issue.Number, true, nil
	}
	return 0, false, nil
}
