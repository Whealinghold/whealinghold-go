package errreport

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Sentry posts events to a Sentry-compatible server as envelopes, with no SDK.
type Sentry struct {
	url    string // the envelope endpoint
	auth   string
	client *http.Client
}

// NewSentry reads a DSN of the form https://PUBLICKEY@host/PROJECTID. The DSN is a
// credential: errors here never include it.
func NewSentry(dsn string) (*Sentry, error) {
	u, err := url.Parse(dsn)
	project := ""
	if err == nil {
		project = strings.Trim(u.Path, "/")
	}
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User == nil || u.User.Username() == "" || u.Host == "" || project == "" || strings.Contains(project, "/") {
		return nil, fmt.Errorf("bad DSN: want https://KEY@HOST/PROJECT")
	}
	return &Sentry{
		url:    fmt.Sprintf("%s://%s/api/%s/envelope/", u.Scheme, u.Host, project),
		auth:   "Sentry sentry_version=7, sentry_client=wheal/1, sentry_key=" + u.User.Username(),
		client: &http.Client{Timeout: 5 * time.Second},
	}, nil
}

func (s *Sentry) Send(ctx context.Context, e Event) error {
	var id [16]byte
	rand.Read(id[:])
	eid := hex.EncodeToString(id[:])
	tags := map[string]string{}
	if e.Apply != "" {
		tags["apply"] = e.Apply
	}
	if e.File != "" {
		tags["lib_file"] = e.File
	}
	msg := e.Message
	if e.Err != "" {
		msg += ": " + e.Err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	// Encoding strings into a bytes.Buffer cannot fail, so the errors are dropped.
	_ = enc.Encode(map[string]any{"event_id": eid, "sent_at": time.Now().UTC().Format(time.RFC3339)})
	_ = enc.Encode(map[string]any{"type": "event"})
	_ = enc.Encode(map[string]any{"event_id": eid, "timestamp": e.Time.UTC().Format(time.RFC3339), "level": "error",
		"platform": "go", "logger": "wheal", "message": msg, "tags": tags})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url, &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-sentry-envelope")
	req.Header.Set("X-Sentry-Auth", s.auth)
	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("tracker unreachable: %w", urlErrCause(err))
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("tracker answered %s", resp.Status)
	}
	return nil
}

// urlErrCause drops the URL from a client error: it holds the host, not a secret, but
// the cause is all that helps.
func urlErrCause(err error) error {
	if ue, ok := errors.AsType[*url.Error](err); ok {
		return ue.Err
	}
	return err
}
