package liveci

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/notify"
)

func TestMain(m *testing.M) {
	if err := i18n.Load("../../locales"); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

func at(second int) time.Time {
	return time.Date(2026, 12, 24, 10, 0, second, 0, time.UTC)
}

// pipeline is what a pipeline event at the given second says.
func pipeline(second int, status, conclusion string, jobs ...Job) State {
	s := State{Restarts: true, Run: Run{Number: 3, Name: "Pipeline", Status: status, Conclusion: conclusion, Updated: at(second)}}
	return s.with(second, jobs)
}

func jobEvent(second int, j Job) State { return State{Restarts: true}.with(second, []Job{j}) }

func (s State) with(second int, jobs []Job) State {
	s.Jobs = map[string]Job{}
	for _, j := range jobs {
		j.Seen = at(second)
		s.Jobs[string(rune('0'+j.ID))] = j
	}
	return s
}

func ran(id int64, name, conclusion string, start, end int) Job {
	return Job{ID: id, Name: name, Status: "completed", Conclusion: conclusion, Created: at(0), Started: at(start), Completed: at(end)}
}

func reduce(events ...State) State {
	s := events[0]
	for _, e := range events[1:] {
		s = Merge(s, e)
	}
	return s
}

func wantRun(t *testing.T, s State, status, conclusion string) {
	t.Helper()
	if s.Run.Status != status || s.Run.Conclusion != conclusion {
		t.Fatalf("run is %q %q, want %q %q", s.Run.Status, s.Run.Conclusion, status, conclusion)
	}
}

func TestLateEventsDoNotReopenPipeline(t *testing.T) {
	failed := pipeline(20, "completed", "failed", ran(1, "test", "failed", 5, 19))
	for name, late := range map[string]State{
		"earlier running event":                       pipeline(5, "in_progress", ""),
		"running event, same time":                    pipeline(20, "in_progress", ""),
		"running job":                                 jobEvent(5, Job{ID: 1, Name: "test", Status: "in_progress", Created: at(0), Started: at(5)}),
		"job finished on a node whose clock is ahead": jobEvent(21, ran(1, "test", "failed", 5, 21)),
		"skipped job":                                 jobEvent(21, Job{ID: 2, Name: "deploy", Status: "completed", Conclusion: "skipped", Created: at(0), Completed: at(21)}),
		"job waiting since before the finish":         jobEvent(21, Job{ID: 2, Name: "deploy", Status: "manual", Created: at(0)}),
	} {
		t.Run(name, func(t *testing.T) {
			wantRun(t, Merge(failed, late), "completed", "failed")
			wantRun(t, Merge(late, failed), "completed", "failed")
		})
	}
}

func TestRetryReopensPipelineAndReplacesJob(t *testing.T) {
	failed := pipeline(20, "completed", "failed", ran(1, "test", "failed", 5, 19))
	queued := jobEvent(40, Job{ID: 2, Name: "test", Status: "queued", Created: at(40)})
	running := pipeline(41, "in_progress", "", Job{ID: 2, Name: "test", Status: "in_progress", Created: at(40), Started: at(41)})
	passed := pipeline(50, "completed", "success", ran(2, "test", "success", 41, 49))

	s := Merge(failed, queued)
	wantRun(t, s, "in_progress", "")
	if len(s.Jobs) != 1 || s.Jobs["2"].ID != 2 {
		t.Fatalf("the retried job is still listed: %+v", s.Jobs)
	}
	s = Merge(s, running)
	wantRun(t, s, "in_progress", "")
	s = Merge(s, passed)
	wantRun(t, s, "completed", "success")
	if s.Last.Conclusion != "failed" {
		t.Fatalf("previous result is %+v", s.Last)
	}
	if len(FailedJobs(s)) != 0 {
		t.Fatalf("failed jobs after the fix: %v", FailedJobs(s))
	}
}

func TestRestartedStateDoesNotDependOnOrder(t *testing.T) {
	events := []State{
		pipeline(1, "queued", "", Job{ID: 1, Name: "test", Status: "queued", Created: at(0)}, Job{ID: 3, Name: "deploy", Status: "queued", Created: at(0)}),
		pipeline(20, "completed", "failed", ran(1, "test", "failed", 5, 19), Job{ID: 3, Name: "deploy", Status: "completed", Conclusion: "skipped", Created: at(0)}),
		jobEvent(41, Job{ID: 4, Name: "test", Status: "in_progress", Created: at(40), Started: at(41)}),
		pipeline(50, "completed", "success", ran(4, "test", "success", 41, 45), ran(3, "deploy", "success", 46, 49)),
	}
	var want []byte
	var permute func(prefix, rest []State)
	permute = func(prefix, rest []State) {
		if len(rest) == 0 {
			got, _ := json.Marshal(reduce(prefix...))
			if want == nil {
				want = got
			}
			if string(got) != string(want) {
				t.Fatalf("order changes the state\ngot  %s\nwant %s", got, want)
			}
			return
		}
		for i := range rest {
			next := append(append([]State{}, rest[:i]...), rest[i+1:]...)
			permute(append(append([]State{}, prefix...), rest[i]), next)
		}
	}
	permute(nil, events)
	s := reduce(events...)
	wantRun(t, s, "completed", "success")
	if s.Last.Conclusion != "failed" || s.Jobs["3"].Conclusion != "success" {
		t.Fatalf("%+v", s)
	}
}

func TestSkippedJobWaitsAgainAfterRetry(t *testing.T) {
	failed := pipeline(20, "completed", "failed", Job{ID: 3, Name: "deploy", Status: "completed", Conclusion: "skipped", Created: at(0)})
	s := Merge(failed, pipeline(41, "in_progress", "", Job{ID: 3, Name: "deploy", Status: "queued", Created: at(0)}))
	if s.Jobs["3"].Status != "queued" {
		t.Fatalf("deploy is %+v", s.Jobs["3"])
	}
}

func TestNewResult(t *testing.T) {
	failed := pipeline(20, "completed", "failed")
	running := pipeline(41, "in_progress", "")
	passed := pipeline(50, "completed", "success")
	canceled := pipeline(45, "completed", "canceled")
	for _, tt := range []struct {
		name   string
		before []State
		event  State
		want   bool
	}{
		{"first failure", []State{running}, pipeline(50, "completed", "failed"), true},
		{"failure without a state", nil, failed, true},
		{"failure again after a retry", []State{failed, running}, pipeline(50, "completed", "failed"), true},
		{"same failure twice", []State{failed}, failed, false},
		{"old failure during the retry", []State{failed, running}, failed, false},
		{"fixed", []State{failed, running}, passed, true},
		{"fixed, retry not seen", []State{failed}, passed, true},
		{"fixed after a canceled retry", []State{failed, running, canceled}, passed, true},
		{"fixed twice", []State{failed, passed}, passed, false},
		{"ordinary success", []State{running}, passed, false},
		{"success without a state", nil, passed, false},
		{"success after success", []State{failed, passed}, pipeline(60, "completed", "success"), false},
		{"canceled", []State{running}, canceled, false},
		{"running", []State{failed}, running, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var before *State
			after := tt.event
			if len(tt.before) > 0 {
				s := reduce(tt.before...)
				before, after = &s, Merge(s, tt.event)
			}
			if got := NewResult(before, after); got != tt.want {
				t.Fatalf("got %v", got)
			}
		})
	}
}

func jobLines(n notify.Notification) string {
	var b strings.Builder
	for _, item := range n.Sections[0].Items {
		for _, p := range item {
			b.WriteString(p.Text)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func TestRenderPipelineJobs(t *testing.T) {
	lint := ran(1, "lint", "failed", 1, 4)
	lint.Stage, lint.AllowFailure, lint.URL = "test", true, "https://x/1"
	build := ran(2, "build", "success", 1, 4)
	build.Stage = "build"
	test := ran(3, "unit", "failed", 5, 9)
	test.Stage, test.URL = "test", "https://x/3"
	deploy := Job{ID: 4, Name: "a-deploy", Stage: "deploy", Status: "manual"}
	s := pipeline(10, "completed", "failed", lint, build, test, deploy)
	s.Run.Stages, s.Run.Duration = []string{"build", "test", "deploy"}, 125

	n := Render(i18n.EN, "k", s)
	want := "build — ✅ CI passed · 3s\nlint — ❌ CI failed · 3s (allowed to fail)\nunit — ❌ CI failed · 4s\na-deploy — ✋ Waiting for a manual start\n"
	if got := jobLines(n); got != want {
		t.Fatalf("jobs:\n%s\nwant:\n%s", got, want)
	}
	if len(n.Buttons) != 2 || n.Buttons[1].URL != "https://x/3" {
		t.Fatalf("buttons: %+v", n.Buttons)
	}
	if !Restarts(n) || !n.Final {
		t.Fatal("not a finished restartable notification")
	}
	if names := FailedJobs(s); len(names) != 1 || names[0] != "unit" {
		t.Fatalf("failed jobs: %v", names)
	}
	if d := n.Fields[len(n.Fields)-1].Value[0].Text; d != "2m 5s" {
		t.Fatalf("duration %q", d)
	}
}

func TestRenderManualPipeline(t *testing.T) {
	build := ran(1, "build", "success", 1, 4)
	s := pipeline(5, "manual", "", build, Job{ID: 2, Name: "deploy", Status: "manual"})
	if n := Render(i18n.EN, "k", s); n.Heading != "✋ Waiting for a manual start" || n.Final {
		t.Fatalf("%q final=%v", n.Heading, n.Final)
	}
	s = Merge(s, jobEvent(9, Job{ID: 2, Name: "deploy", Status: "in_progress", Started: at(9)}))
	if n := Render(i18n.EN, "k", s); n.Heading != "⚙️ CI running" {
		t.Fatalf("%q", n.Heading)
	}
}

// GitLab first reports such a job as created; nothing else has a time by then.
func TestQueuedTurnsManual(t *testing.T) {
	for _, second := range []int{0, 5} {
		queued := pipeline(0, "queued", "", Job{ID: 1, Name: "deploy", Status: "queued", Created: at(0)})
		manual := pipeline(second, "manual", "", Job{ID: 1, Name: "deploy", Status: "manual", Created: at(0)})
		for _, s := range []State{Merge(queued, manual), Merge(manual, queued)} {
			if s.Run.Status != "manual" || s.Jobs["1"].Status != "manual" {
				t.Fatalf("after %ds: run %q, job %q", second, s.Run.Status, s.Jobs["1"].Status)
			}
		}
	}
}
