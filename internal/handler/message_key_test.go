package handler

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"GitHub-GitLab-Notifier/internal/i18n"
)

func TestWorkflowMessageKeySeparatesAttemptsAndHosts(t *testing.T) {
	raw, err := os.ReadFile("testdata/github/workflow_run/success.json")
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	run := payload["workflow_run"].(map[string]any)
	run["id"] = 42
	h := &GitHubWorkflowRunHandler{}
	renderKey := func() string {
		body, _ := json.Marshal(payload)
		n, err := h.Handle(i18n.EN, body)
		if err != nil {
			t.Fatal(err)
		}
		if !n.Final {
			t.Error("completed workflow is not marked final")
		}
		if attempt, ok := run["run_attempt"].(int); n.Key != "" && ok && attempt == 2 && !strings.HasSuffix(n.Item.URL, "/attempts/2") {
			t.Errorf("rerun link=%q", n.Item.URL)
		}
		return n.Key
	}
	first := renderKey()
	if first != "github:github.com/octo/hello:run:42:1" {
		t.Fatalf("key=%q", first)
	}
	run["run_attempt"] = 2
	if key := renderKey(); key == first || !strings.HasSuffix(key, ":2") {
		t.Errorf("rerun key=%q", key)
	}
	payload["repository"].(map[string]any)["html_url"] = "https://git.example.com/octo/hello"
	if key := renderKey(); !strings.Contains(key, "git.example.com") {
		t.Errorf("enterprise host lost: %q", key)
	}
	delete(run, "id")
	if key := renderKey(); key != "" {
		t.Errorf("missing ID produced key=%q", key)
	}
}

func TestPipelineMessageKey(t *testing.T) {
	n, err := (&GitLabPipelineHandler{}).Handle(i18n.EN, []byte(`{"project":{"web_url":"https://git.example.com/team/app"},"object_attributes":{"id":123,"status":"success"}}`))
	if err != nil || !n.Final || n.Key != "gitlab:git.example.com/team/app:pipeline:123" {
		t.Fatalf("key=%q err=%v", n.Key, err)
	}
}
