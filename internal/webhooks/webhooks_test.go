package webhooks

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

const (
	token  = "tok-SECRET"
	target = "https://bot.example.com/webhook"
)

type call struct {
	Method, Path, Auth string
	Body               map[string]any
}

// serve answers the list of webhooks with list and changes with status.
func serve(t *testing.T, list string, status int) (Client, *[]call) {
	t.Helper()
	var calls []call
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := call{Method: r.Method, Path: r.URL.EscapedPath(), Auth: r.Header.Get("Authorization") + r.Header.Get("PRIVATE-TOKEN")}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &c.Body)
		calls = append(calls, c)
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, list)
			return
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"message":"`+token+`"}`)
	}))
	t.Cleanup(srv.Close)
	return Client{HTTP: srv.Client(), BaseURL: func(string, string) string { return srv.URL }}, &calls
}

func strs(v any) []string {
	var out []string
	list, _ := v.([]any)
	for _, s := range list {
		out = append(out, s.(string))
	}
	return out
}

func TestGitHubCreates(t *testing.T) {
	c, calls := serve(t, `[{"id":1,"events":["push"],"config":{"url":"https://other.example.com/webhook"}}]`, 201)
	created, err := c.Ensure(context.Background(), "https://github.com/octo/hello", "GitHub", token, target, "s3cret")
	if err != nil || !created || len(*calls) != 2 {
		t.Fatalf("created %v, err %v, calls %+v", created, err, *calls)
	}
	got := (*calls)[1]
	cfg, _ := got.Body["config"].(map[string]any)
	if got.Method != "POST" || got.Path != "/repos/octo/hello/hooks" || got.Auth != "Bearer "+token || got.Body["active"] != true ||
		cfg["url"] != target || cfg["secret"] != "s3cret" || cfg["content_type"] != "json" || cfg["insecure_ssl"] != "0" {
		t.Errorf("request %+v", got)
	}
	for _, e := range []string{"push", "pull_request", "pull_request_review", "issues", "issue_comment", "release", "star", "fork", "workflow_run", "workflow_job", "deployment_status"} {
		if !slices.Contains(strs(got.Body["events"]), e) {
			t.Errorf("no event %s", e)
		}
	}
}

func TestGitHubUpdatesOwnWebhook(t *testing.T) {
	for _, tt := range []struct {
		events      string
		keep, never string
	}{
		{`["push","gollum"]`, "gollum", "*"},
		{`["*"]`, "*", "push"},
	} {
		c, calls := serve(t, `[{"id":9,"events":`+tt.events+`,"config":{"url":"`+target+`/","insecure_ssl":"1"}}]`, 200)
		created, err := c.Ensure(context.Background(), "https://github.com/octo/hello", "GitHub", token, target, "s3cret")
		if err != nil || created || len(*calls) != 2 {
			t.Fatalf("created %v, err %v, calls %+v", created, err, *calls)
		}
		got := (*calls)[1]
		cfg, _ := got.Body["config"].(map[string]any)
		events := strs(got.Body["events"])
		if got.Method != "PATCH" || got.Path != "/repos/octo/hello/hooks/9" || cfg["secret"] != "s3cret" || cfg["insecure_ssl"] != "1" {
			t.Errorf("request %+v", got)
		}
		if !slices.Contains(events, tt.keep) || slices.Contains(events, tt.never) {
			t.Errorf("events %v", events)
		}
	}
}

func TestGitLab(t *testing.T) {
	c, calls := serve(t, `[]`, 201)
	created, err := c.Ensure(context.Background(), "https://git.example.com/group/sub/app", "GitLab", token, target, "s3cret")
	if err != nil || !created || len(*calls) != 2 {
		t.Fatalf("created %v, err %v, calls %+v", created, err, *calls)
	}
	got := (*calls)[1]
	if got.Method != "POST" || got.Path != "/projects/group%2Fsub%2Fapp/hooks" || got.Auth != token || got.Body["url"] != target || got.Body["token"] != "s3cret" ||
		got.Body["enable_ssl_verification"] != true || got.Body["confidential_issues_events"] != false || got.Body["confidential_note_events"] != false {
		t.Errorf("request %+v", got)
	}
	for _, e := range []string{"push", "tag_push", "merge_requests", "issues", "note", "job", "pipeline", "releases", "deployment"} {
		if got.Body[e+"_events"] != true {
			t.Errorf("no %s events", e)
		}
	}

	c, calls = serve(t, `[{"id":4,"url":"`+target+`"}]`, 200)
	created, err = c.Ensure(context.Background(), "https://git.example.com/group/app", "GitLab", token, target, "s3cret")
	if err != nil || created {
		t.Fatalf("created %v, err %v", created, err)
	}
	got = (*calls)[1]
	if got.Method != "PUT" || got.Path != "/projects/group%2Fapp/hooks/4" || got.Body["token"] != "s3cret" || got.Body["job_events"] != true {
		t.Errorf("request %+v", got)
	}
	for _, own := range []string{"enable_ssl_verification", "confidential_issues_events", "confidential_note_events"} {
		if _, sent := got.Body[own]; sent {
			t.Errorf("the owner's %s was overwritten", own)
		}
	}
}

func TestErrors(t *testing.T) {
	for status, want := range map[int]error{401: ErrBadToken, 403: ErrNoAccess, 404: ErrNoAccess, 422: ErrAddress, 500: nil, 307: nil} {
		c, _ := serve(t, `[]`, status)
		_, err := c.Ensure(context.Background(), "https://github.com/octo/hello", "GitHub", token, target, "s3cret")
		if err == nil || want != nil && !errors.Is(err, want) || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%d: %v", status, err)
		}
	}
	gone := Client{BaseURL: func(string, string) string { return "http://127.0.0.1:1/" + token }}
	if _, err := gone.Ensure(context.Background(), "https://github.com/octo/hello", "GitHub", token, target, "x"); err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("unreachable: %v", err)
	}
	c, calls := serve(t, `[]`, 201)
	for _, url := range []string{"https://localhost/a/b", "https://github.com/octo", "https://github.com/a/../b"} {
		if _, err := c.Ensure(context.Background(), url, "GitHub", token, target, "x"); err == nil || len(*calls) != 0 {
			t.Errorf("%s: err %v, calls %+v", url, err, *calls)
		}
	}
}

func TestRedirectNotFollowed(t *testing.T) {
	hit := false
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer other.Close()
	srv := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusFound))
	defer srv.Close()
	c := Client{BaseURL: func(string, string) string { return srv.URL }}
	if _, err := c.Ensure(context.Background(), "https://git.example.com/a/b", "GitLab", token, target, "x"); err == nil || hit {
		t.Errorf("err %v, followed %v", err, hit)
	}
}

func TestDefaultHosts(t *testing.T) {
	var got []string
	c := Client{BaseURL: func(platform, host string) string { got = append(got, platform+" "+host); return "http://127.0.0.1:1" }}
	_, _ = c.Ensure(context.Background(), "https://www.GitHub.com/octo/hello", "GitHub", token, target, "x")
	_, _ = c.Ensure(context.Background(), "http://git.corp:8443/a/b", "GitLab", token, target, "x")
	if !slices.Equal(got, []string{"github github.com", "gitlab git.corp:8443"}) {
		t.Errorf("asked %q", got)
	}
}
