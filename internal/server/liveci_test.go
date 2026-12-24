package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"GitHub-GitLab-Notifier/internal/config"
	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/messenger"
	"GitHub-GitLab-Notifier/internal/messenger/telegram"
	"GitHub-GitLab-Notifier/internal/outbox"
)

// Signed webhooks -> dispatcher -> durable aggregate -> outbox -> real
// Telegram adapter. Only the external HTTP API is replaced by a local server.
func TestLiveCIFourJobsUpdateOneTelegramMessage(t *testing.T) {
	var mu sync.Mutex
	var sent, edited []map[string]any
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/getMe") {
			fmt.Fprint(w, `{"ok":true,"result":{"id":42,"is_bot":true,"first_name":"Bot","username":"test_bot"}}`)
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/sendMessage") && !strings.HasSuffix(r.URL.Path, "/editMessageText") {
			fmt.Fprint(w, `{"ok":true,"result":true}`)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		mu.Lock()
		defer mu.Unlock()
		id := 100
		if strings.HasSuffix(r.URL.Path, "/sendMessage") {
			sent = append(sent, body)
			id = 99 + len(sent)
		} else {
			edited = append(edited, body)
			id = int(body["message_id"].(float64))
		}
		fmt.Fprintf(w, `{"ok":true,"result":{"message_id":%d,"date":0,"chat":{"id":200,"type":"supergroup"}}}`, id)
	}))
	defer api.Close()
	rich := false
	adapter, err := telegram.New(config.Telegram{Token: "123456:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", APIURL: api.URL, RichMessages: &rich}, i18n.EN, "test")
	must(t, err)
	e := newEnv(t, Config{})
	now := time.Now()
	e.o = outbox.New(e.store, map[string]messenger.Messenger{"telegram": adapter}, nil, func() time.Time { return now })
	e.srv.queue = e.o
	e.connect(t, e.chat(t, 200, "en"), "https://github.com/octo/hello", "secret")
	repo := map[string]any{"full_name": "octo/hello", "html_url": "https://github.com/octo/hello"}
	seq := 0
	post := func(event string, body map[string]any) {
		t.Helper()
		seq++
		body["repository"] = repo
		payload, err := json.Marshal(body)
		must(t, err)
		headers := ghHeaders(event)
		headers["X-GitHub-Delivery"] = fmt.Sprintf("live-%d", seq)
		headers["X-Hub-Signature-256"] = sign("secret", string(payload))
		if r := e.postOnly(t, headers, string(payload)); r.Code != 202 {
			t.Fatalf("webhook: %d %s", r.Code, r.Body)
		}
	}
	run := func(action, conclusion string, attempt int) {
		post("workflow_run", map[string]any{"action": action, "workflow_run": map[string]any{
			"id": 42, "run_attempt": attempt, "name": "CI", "run_number": 57, "html_url": "https://github.com/octo/hello/actions/runs/42",
			"status": action, "conclusion": conclusion, "head_branch": "main", "run_started_at": "2026-10-30T10:00:00Z", "updated_at": "2026-10-30T10:02:05Z"}})
	}
	job := func(id int, action, conclusion string) {
		post("workflow_job", map[string]any{"action": action, "workflow_job": map[string]any{
			"id": id, "run_id": 42, "run_attempt": 1, "name": fmt.Sprintf("job-%d", id), "workflow_name": "CI", "head_branch": "main",
			"html_url": fmt.Sprintf("https://github.com/octo/hello/actions/runs/42/job/%d", id), "status": action, "conclusion": conclusion,
			"created_at": "2026-10-30T10:00:00Z", "started_at": "2026-10-30T10:00:05Z", "completed_at": "2026-10-30T10:02:00Z"}})
	}
	drain := func(wait time.Duration) { now = now.Add(wait); e.o.Drain(context.Background()) }
	run("requested", "", 1)
	drain(time.Second)
	for i := 1; i <= 4; i++ {
		job(i, "queued", "")
	}
	drain(2 * time.Second)
	run("in_progress", "", 1)
	job(2, "in_progress", "")
	drain(2 * time.Second)
	for i, result := range []string{"success", "failure", "success", "skipped"} {
		job(i+1, "completed", result)
	}
	run("completed", "failure", 1)
	drain(time.Second)
	// Late run/job events must preserve both final status and completed jobs.
	run("in_progress", "", 1)
	job(2, "queued", "")
	drain(time.Second)
	run("requested", "", 2)
	drain(time.Second)
	mu.Lock()
	defer mu.Unlock()
	if len(sent) != 3 || len(edited) != 4 {
		t.Fatalf("sends=%d edits=%d: %+v", len(sent), len(edited), edited)
	}
	for _, edit := range edited {
		if edit["message_id"] != float64(100) {
			t.Fatal("edited another run message")
		}
	}
	if !strings.Contains(fmt.Sprint(sent[0]["text"]), "CI queued") || !strings.Contains(fmt.Sprint(edited[1]["text"]), "CI running") {
		t.Fatal("missing queued/running stages")
	}
	final := fmt.Sprint(edited[2]["text"])
	for _, want := range []string{"CI failed", "job-1", "job-2", "job-3", "job-4", "2m 5s"} {
		if !strings.Contains(final, want) {
			t.Fatalf("final missing %q: %s", want, final)
		}
	}
	if final != fmt.Sprint(edited[3]["text"]) {
		t.Fatal("late webhook regressed final content")
	}
	markup, _ := json.Marshal(edited[2]["reply_markup"])
	if !strings.Contains(string(markup), "Failed job") || !strings.Contains(string(markup), "/job/2") {
		t.Fatalf("missing failed-job button: %s", markup)
	}
	if !strings.Contains(fmt.Sprint(sent[1]["text"]), "Workflow failed") {
		t.Fatalf("missing reply about the failure: %v", sent[1]["text"])
	}
	if strings.Contains(fmt.Sprint(sent[2]["text"]), "job-1") {
		t.Fatal("rerun retained old jobs")
	}
}
