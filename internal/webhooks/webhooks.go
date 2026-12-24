// Package webhooks creates the bot's webhook in a GitHub or GitLab
// repository with a token its owner gives for that one setup.
package webhooks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"GitHub-GitLab-Notifier/internal/personal"
)

var (
	// ErrBadToken: the platform does not know the token.
	ErrBadToken = errors.New("the token was refused")
	// ErrNoAccess: the token may not manage webhooks of the repository, or
	// does not see it.
	ErrNoAccess = errors.New("no access to the webhooks of the repository")
	// ErrAddress: the platform does not accept the webhook, usually because
	// its address is not public.
	ErrAddress = errors.New("the webhook was refused")
)

// hostPattern is a host name with at least one dot and an optional port.
var hostPattern = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)+(:[0-9]{1,5})?$`)

// githubEvents and gitlabEvents are the events the bot has messages for.
var (
	githubEvents = []string{"push", "star", "fork", "pull_request", "pull_request_review", "issues", "issue_comment", "release", "workflow_run", "workflow_job", "deployment_status"}
	gitlabEvents = []string{"push_events", "tag_push_events", "merge_requests_events", "issues_events", "note_events", "job_events", "pipeline_events", "releases_events", "deployment_events"}
)

// Client manages webhooks. It keeps no tokens, and its errors name the host
// and the HTTP status only.
type Client struct {
	HTTP *http.Client
	// BaseURL returns the API root for a platform and host; nil means
	// personal.DefaultBaseURL, which is always https.
	BaseURL func(platform, host string) string
}

// Ensure makes the repository send its events to target, signed with
// secret. It updates the webhook that has this address, if there is one, and
// reports whether it created a new one.
func (c Client) Ensure(ctx context.Context, repoURL, platform, token, target, secret string) (created bool, err error) {
	u, err := url.Parse(repoURL)
	if err != nil {
		return false, errors.New("bad repository address")
	}
	host := strings.TrimPrefix(strings.ToLower(u.Host), "www.")
	path := strings.Trim(u.Path, "/")
	parts := strings.Split(path, "/")
	bad := func(s string) bool { return s == "" || s == "." || s == ".." }
	if !hostPattern.MatchString(host) || len(parts) < 2 || slices.ContainsFunc(parts, bad) {
		return false, errors.New("bad repository address")
	}
	base := c.BaseURL
	if base == nil {
		base = personal.DefaultBaseURL
	}
	s := session{client: http.Client{}, host: host, token: token, github: platform == "GitHub"}
	if c.HTTP != nil {
		s.client = *c.HTTP
	}
	// A redirect could carry the token to another host.
	s.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if s.github {
		if len(parts) != 2 {
			return false, errors.New("bad repository address")
		}
		s.hooks = base("github", host) + "/repos/" + url.PathEscape(parts[0]) + "/" + url.PathEscape(parts[1]) + "/hooks"
		return s.ensureGitHub(ctx, target, secret)
	}
	s.hooks = base("gitlab", host) + "/projects/" + url.PathEscape(path) + "/hooks"
	return s.ensureGitLab(ctx, target, secret)
}

// session is the setup of one repository.
type session struct {
	client http.Client
	host   string
	token  string
	github bool
	hooks  string // API URL of the repository's webhooks
}

func (s *session) ensureGitHub(ctx context.Context, target, secret string) (bool, error) {
	var list []struct {
		ID     int64    `json:"id"`
		Events []string `json:"events"`
		Config struct {
			URL         string `json:"url"`
			InsecureSSL any    `json:"insecure_ssl"` // "0", "1" or a number
		} `json:"config"`
	}
	if err := s.do(ctx, http.MethodGet, s.hooks+"?per_page=100", nil, &list); err != nil {
		return false, err
	}
	config := map[string]any{"url": target, "content_type": "json", "secret": secret, "insecure_ssl": "0"}
	body := map[string]any{"active": true, "events": githubEvents, "config": config}
	for _, hook := range list {
		if !sameURL(hook.Config.URL, target) {
			continue
		}
		if hook.Config.InsecureSSL != nil {
			config["insecure_ssl"] = hook.Config.InsecureSSL
		}
		body["events"] = withEvents(hook.Events)
		return false, s.do(ctx, http.MethodPatch, fmt.Sprintf("%s/%d", s.hooks, hook.ID), body, nil)
	}
	body["name"] = "web"
	return true, s.do(ctx, http.MethodPost, s.hooks, body, nil)
}

// withEvents adds the bot's events to those of a webhook; "*" has them all.
func withEvents(have []string) []string {
	if slices.Contains(have, "*") {
		return []string{"*"}
	}
	events := slices.Clone(have)
	for _, e := range githubEvents {
		if !slices.Contains(events, e) {
			events = append(events, e)
		}
	}
	return events
}

func (s *session) ensureGitLab(ctx context.Context, target, secret string) (bool, error) {
	var list []struct {
		ID  int64  `json:"id"`
		URL string `json:"url"`
	}
	if err := s.do(ctx, http.MethodGet, s.hooks+"?per_page=100", nil, &list); err != nil {
		return false, err
	}
	body := map[string]any{"url": target, "token": secret}
	for _, e := range gitlabEvents {
		body[e] = true
	}
	for _, hook := range list {
		if sameURL(hook.URL, target) {
			return false, s.do(ctx, http.MethodPut, fmt.Sprintf("%s/%d", s.hooks, hook.ID), body, nil)
		}
	}
	body["enable_ssl_verification"] = true
	// Confidential items are for the owner to switch on.
	body["confidential_issues_events"], body["confidential_note_events"] = false, false
	return true, s.do(ctx, http.MethodPost, s.hooks, body, nil)
}

func sameURL(a, b string) bool {
	return strings.EqualFold(strings.TrimRight(a, "/"), strings.TrimRight(b, "/"))
}

// do sends one API request and decodes the answer into out, unless nil.
func (s *session) do(ctx context.Context, method, address string, body, out any) error {
	var payload io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, address, payload)
	if err != nil {
		return fmt.Errorf("%s: bad address", s.host)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if s.github {
		req.Header.Set("Authorization", "Bearer "+s.token)
		req.Header.Set("Accept", "application/vnd.github+json")
	} else {
		req.Header.Set("PRIVATE-TOKEN", s.token)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		// The error repeats the URL and may carry more; keep the host.
		return fmt.Errorf("%s: unreachable", s.host)
	}
	defer resp.Body.Close()
	switch code := resp.StatusCode; {
	case code == http.StatusUnauthorized:
		return ErrBadToken
	case code == http.StatusForbidden, code == http.StatusNotFound:
		return ErrNoAccess
	case code == http.StatusUnprocessableEntity, code == http.StatusBadRequest:
		return ErrAddress
	case code < 200 || code > 299:
		return fmt.Errorf("%s answered %d", s.host, code)
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out); err != nil {
		return fmt.Errorf("%s: unexpected answer", s.host)
	}
	return nil
}
