package handler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/liveci"
	"GitHub-GitLab-Notifier/internal/notify"
	"GitHub-GitLab-Notifier/internal/platform"
)

type ciEvent struct {
	h    EventHandler
	body []byte
}

// Four jobs include parallel execution, a failed job and a skipped deployment.
func ciSequence(t *testing.T) []ciEvent {
	t.Helper()
	base := time.Date(2026, 10, 30, 10, 0, 0, 0, time.UTC)
	repo := map[string]any{"full_name": "octo/hello", "html_url": "https://github.com/octo/hello"}
	var events []ciEvent
	run := func(action, conclusion string, seconds int) {
		body, err := json.Marshal(map[string]any{"action": action, "repository": repo, "workflow_run": map[string]any{
			"id": 42, "run_attempt": 1, "name": "Build & Test", "run_number": 57, "html_url": "https://github.com/octo/hello/actions/runs/42",
			"head_branch": "main", "head_sha": "59b20b8d5c6ff8d09518454d4dd8b7b30f095ab5", "head_commit": map[string]any{"message": "fix: handle <empty> payload"},
			"actor":  map[string]any{"login": "octocat", "html_url": "https://github.com/octocat"},
			"status": action, "conclusion": conclusion, "run_started_at": base, "updated_at": base.Add(time.Duration(seconds) * time.Second)}})
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, ciEvent{&GitHubWorkflowRunHandler{}, body})
	}
	job := func(id int, action, conclusion string, seconds int) {
		names := []string{"lint", "test <linux>", "build", "deploy"}
		j := map[string]any{"id": id, "run_id": 42, "run_attempt": 1, "name": names[id-1], "workflow_name": "Build & Test",
			"html_url": fmt.Sprintf("https://github.com/octo/hello/actions/runs/42/job/%d", id), "head_branch": "main",
			"head_sha": "59b20b8d5c6ff8d09518454d4dd8b7b30f095ab5", "status": action, "conclusion": conclusion, "created_at": base}
		if action != "queued" && conclusion != "skipped" {
			j["started_at"] = base.Add(5 * time.Second)
		}
		if action == "completed" {
			j["completed_at"] = base.Add(time.Duration(seconds) * time.Second)
		}
		body, err := json.Marshal(map[string]any{"action": action, "repository": repo, "workflow_job": j})
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, ciEvent{&GitHubWorkflowJobHandler{}, body})
	}
	run("requested", "", 0)
	for i := 1; i <= 4; i++ {
		job(i, "queued", "", 0)
	}
	run("in_progress", "", 5)
	for i := 1; i <= 3; i++ {
		job(i, "in_progress", "", 5)
	}
	job(1, "completed", "success", 17)
	job(2, "completed", "failure", 105)
	job(3, "completed", "success", 110)
	job(4, "completed", "skipped", 110)
	run("completed", "failure", 125)
	return events
}

func reduceCI(t *testing.T, events []ciEvent) liveci.State {
	t.Helper()
	var state liveci.State
	for _, event := range events {
		n, err := event.h.Handle(i18n.EN, event.body)
		if err != nil {
			t.Fatal(err)
		}
		if n.Key != "github:github.com/octo/hello:run:42:1" {
			t.Fatalf("job/run keys diverged: %q", n.Key)
		}
		partial, err := liveci.Read(n)
		if err != nil {
			t.Fatal(err)
		}
		state = liveci.Merge(state, partial)
	}
	return state
}

func TestCIShuffledEventsConverge(t *testing.T) {
	events := ciSequence(t)
	want, _ := json.Marshal(reduceCI(t, events))
	rng := rand.New(rand.NewSource(21))
	for i := 0; i < 100; i++ {
		shuffled := append([]ciEvent(nil), events...)
		rng.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
		// Retries of individual GitHub deliveries are idempotent as well.
		shuffled = append(shuffled, shuffled...)
		got, _ := json.Marshal(reduceCI(t, shuffled))
		if !bytes.Equal(got, want) {
			t.Fatalf("permutation %d differs\ngot %s\nwant %s", i, got, want)
		}
	}
}

type ciSnapshot struct{ state liveci.State }

func (ciSnapshot) GetEventType() platform.EventType { return platform.GitHubWorkflowRun }
func (h ciSnapshot) Handle(lang i18n.Lang, _ []byte) (notify.Notification, error) {
	return liveci.Render(lang, "github:github.com/octo/hello:run:42:1", h.state), nil
}

func TestGoldenLiveCISequence(t *testing.T) {
	events := ciSequence(t)
	stages := []struct {
		name string
		end  int
	}{{"queued", 5}, {"running", 9}, {"failed_job", 11}, {"completed", 14}}
	for _, stage := range stages {
		h := ciSnapshot{reduceCI(t, events[:stage.end])}
		for _, renderer := range []struct {
			name   string
			render func(*testing.T, EventHandler, []byte) []byte
		}{
			{"telegram", renderGolden}, {"discord", renderDiscordGolden}, {"max", renderMaxGolden},
		} {
			t.Run(stage.name+"/"+renderer.name, func(t *testing.T) {
				path := filepath.Join("testdata", "liveci", stage.name+"."+renderer.name+".golden")
				got := renderer.render(t, h, nil)
				if *update {
					if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, got, 0644); err != nil {
						t.Fatal(err)
					}
					return
				}
				want, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(got, bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))) {
					t.Fatalf("differs from %s\n%s", path, got)
				}
			})
		}
	}
}

func TestJobRequiresAttemptAndIgnoresUnrelatedActions(t *testing.T) {
	for _, body := range []string{
		`{"action":"completed","workflow_job":{"id":1,"run_id":42},"repository":{"html_url":"https://github.com/a/b"}}`,
		`{"action":"waiting","workflow_job":{"id":1,"run_id":42,"run_attempt":1}}`,
	} {
		if _, err := (&GitHubWorkflowJobHandler{}).Handle(i18n.EN, []byte(body)); err != ErrSkip {
			t.Fatalf("err=%v", err)
		}
	}
}

func TestLiveCITerminalConclusions(t *testing.T) {
	for conclusion, heading := range map[string]string{
		"success": i18n.MsgCISuccess, "failure": i18n.MsgCIFailed, "timed_out": i18n.MsgCIFailed,
		"action_required": i18n.MsgCIFailed, "cancelled": i18n.MsgCICancelled,
		"skipped": i18n.MsgCISkipped, "neutral": i18n.MsgCICompleted,
	} {
		t.Run(conclusion, func(t *testing.T) {
			n, err := (&GitHubWorkflowRunHandler{}).Handle(i18n.EN, []byte(fmt.Sprintf(`{"action":"completed","repository":{"html_url":"https://github.com/a/b"},"workflow_run":{"id":42,"run_attempt":1,"conclusion":%q}}`, conclusion)))
			if err != nil || !n.Final || n.Heading != i18n.T(i18n.EN, heading) {
				t.Fatalf("notification=%+v error=%v", n, err)
			}
		})
	}
}

func TestCILargeMatrixRenderLimits(t *testing.T) {
	s := reduceCI(t, ciSequence(t))
	for i := 0; i < 256; i++ {
		s.Jobs[fmt.Sprint(i+10)] = liveci.Job{ID: int64(i + 10), Name: strings.Repeat("matrix <&> 🛠️", 50), URL: "https://github.com/octo/hello/actions/runs/42/job/10", Status: "completed", Conclusion: "success"}
	}
	h := ciSnapshot{s}
	renderGolden(t, h, nil)
	renderDiscordGolden(t, h, nil)
	renderMaxGolden(t, h, nil)
}
