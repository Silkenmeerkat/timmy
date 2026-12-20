package slack

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	slackapi "github.com/slack-go/slack"
)

const (
	// maxClockSkew is how far a request timestamp may be from our clock. Slack
	// recommends five minutes; older requests may be replays.
	maxClockSkew = 5 * time.Minute
	// maxBodyBytes caps request bodies (Slack's are a few kilobytes).
	maxBodyBytes = 1 << 20
	// shutdownGrace is how long in-flight requests get after the context ends.
	shutdownGrace = 5 * time.Second
)

// NewHTTPHandler serves Slack's slash-command (/slack/commands) and
// interactivity (/slack/interactivity) webhooks. Every request must carry a
// valid X-Slack-Signature made with secret, and a timestamp within five
// minutes of the handler's clock.
func NewHTTPHandler(h Handler, secret string) (http.Handler, error) {
	if secret == "" {
		return nil, errors.New("SLACK_SIGNING_SECRET is not set: it is needed to verify requests from Slack")
	}
	s := &httpServer{h: h, secret: secret}
	mux := http.NewServeMux()
	mux.HandleFunc("/slack/commands", s.verified(s.commands))
	mux.HandleFunc("/slack/interactivity", s.verified(s.interactivity))
	return mux, nil
}

type httpServer struct {
	h      Handler
	secret string
}

// verified wraps next: POST only, signed, fresh; next gets the parsed form.
func (s *httpServer) verified(next func(http.ResponseWriter, *http.Request, url.Values)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		body, err := readBody(w, r)
		if err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, "unreadable request", http.StatusBadRequest)
			return
		}
		if !s.authentic(r.Header, body) {
			http.Error(w, "invalid signature", http.StatusUnauthorized)
			return
		}
		form, err := url.ParseQuery(string(body))
		if err != nil {
			http.Error(w, "malformed form", http.StatusBadRequest)
			return
		}
		next(w, r, form)
	}
}

func readBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	return io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
}

// authentic checks the signature and that the timestamp is fresh.
func (s *httpServer) authentic(header http.Header, body []byte) bool {
	stamp := header.Get("X-Slack-Request-Timestamp")
	secs, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil {
		return false
	}
	if skew := s.h.Clock.Now().Sub(time.Unix(secs, 0)); skew > maxClockSkew || skew < -maxClockSkew {
		return false
	}
	// slack-go checks timestamps against the system clock, so verify here with ours.
	mac := hmac.New(sha256.New, []byte(s.secret))
	mac.Write([]byte("v0:" + stamp + ":"))
	mac.Write(body)
	want := "v0=" + hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(want), []byte(header.Get("X-Slack-Signature")))
}

func (s *httpServer) commands(w http.ResponseWriter, r *http.Request, form url.Values) {
	reply := s.h.Command(r.Context(), slackapi.SlashCommand{
		Command: form.Get("command"), Text: form.Get("text"),
		UserID: form.Get("user_id"), ChannelID: form.Get("channel_id"),
	})
	kind := "ephemeral"
	if reply.InChannel {
		kind = "in_channel"
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"response_type": kind, "text": reply.Text})
}

func (s *httpServer) interactivity(w http.ResponseWriter, r *http.Request, form url.Values) {
	var cb slackapi.InteractionCallback
	if err := json.Unmarshal([]byte(form.Get("payload")), &cb); err != nil {
		http.Error(w, "malformed payload", http.StatusBadRequest)
		return
	}
	if err := s.h.Interaction(r.Context(), cb); err != nil {
		http.Error(w, "could not handle the interaction", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// Serve serves h on ln until ctx ends, then shuts down gracefully. A clean
// shutdown returns nil.
func Serve(ctx context.Context, ln net.Listener, h http.Handler) error {
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownGrace)
	defer cancel()
	_ = srv.Shutdown(sctx)
	<-errc // Serve returns http.ErrServerClosed once Shutdown has been called
	return nil
}
