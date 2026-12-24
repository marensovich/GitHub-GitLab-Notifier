package server

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

const ghRepo = `"repository":{"full_name":"octo/hello","html_url":"https://github.com/octo/hello"}`

func newActionsEnv(t *testing.T) *prEnv {
	p := newPREnv(t)
	p.connect(t, p.chat(t, 200, "en"), "https://github.com/octo/hello", "secret")
	return p
}

func (p *prEnv) github(t *testing.T, event, body string) {
	t.Helper()
	p.seq++
	headers := ghHeaders(event)
	headers["X-GitHub-Delivery"] = fmt.Sprintf("actions-%d", p.seq)
	headers["X-Hub-Signature-256"] = sign("secret", body)
	if r := p.postOnly(t, headers, body); r.Code != 202 {
		t.Fatalf("webhook: %d %s", r.Code, r.Body)
	}
}

func (p *prEnv) workflowRun(t *testing.T, action, conclusion string, attempt int) {
	t.Helper()
	p.github(t, "workflow_run", fmt.Sprintf(`{"action":%q,%s,"workflow_run":{"id":42,"run_attempt":%d,"name":"CI","run_number":57,`+
		`"html_url":"https://github.com/octo/hello/actions/runs/42","head_branch":"main","conclusion":%q,"actor":{"login":"dev"},`+
		`"run_started_at":"2026-12-24T10:00:00Z","updated_at":"2026-12-24T10:02:00Z"}}`, action, ghRepo, attempt, conclusion))
}

func TestFailedWorkflowIsAnnounced(t *testing.T) {
	for _, conclusion := range []string{"failure", "timed_out", "startup_failure"} {
		t.Run(conclusion, func(t *testing.T) {
			p := newActionsEnv(t)
			p.workflowRun(t, "requested", "", 1)
			p.drain(time.Second)
			p.workflowRun(t, "completed", conclusion, 1)
			p.drain(time.Minute)
			reply, edit := p.last(t, 2, 1)
			wantText(t, edit, "CI failed")
			wantText(t, reply, "Workflow failed", "#57 CI", "dev")
			if fmt.Sprint(p.sent[1]["reply_parameters"]) == "<nil>" {
				t.Fatalf("not a reply: %v", p.sent[1])
			}

			// GitHub can deliver the same result again, and jobs may come late.
			p.workflowRun(t, "completed", conclusion, 1)
			p.github(t, "workflow_job", `{"action":"completed",`+ghRepo+`,"workflow_job":{"id":1,"run_id":42,"run_attempt":1,"name":"unit","conclusion":"failure"}}`)
			p.drain(time.Minute)
			if len(p.sent) != 2 {
				t.Fatalf("the result was announced again: %s", text(p.sent[len(p.sent)-1]))
			}
		})
	}
}

func TestOtherWorkflowResultsAreQuiet(t *testing.T) {
	for _, conclusion := range []string{"success", "cancelled", "skipped", "neutral", "action_required"} {
		t.Run(conclusion, func(t *testing.T) {
			p := newActionsEnv(t)
			p.workflowRun(t, "requested", "", 1)
			p.drain(time.Second)
			p.workflowRun(t, "completed", conclusion, 1)
			p.drain(time.Minute)
			p.last(t, 1, 1)
		})
	}
}

// A new message about the failure already notifies: no reply on top of it.
func TestWorkflowFirstSeenFailed(t *testing.T) {
	p := newActionsEnv(t)
	p.workflowRun(t, "completed", "failure", 1)
	p.drain(time.Minute)
	sent, _ := p.last(t, 1, 0)
	wantText(t, sent, "CI failed")
}

func TestFailedWorkflowWithoutEdits(t *testing.T) {
	p := newActionsEnv(t)
	p.o.SetEditMaxAge(0)
	p.workflowRun(t, "requested", "", 1)
	p.drain(time.Minute)
	p.workflowRun(t, "completed", "failure", 1)
	p.drain(time.Minute)
	sent, _ := p.last(t, 2, 0)
	wantText(t, sent, "CI failed")
	if strings.Contains(sent, "Workflow failed") {
		t.Fatal("reply next to a new message")
	}
}

func TestEveryFailedAttemptIsAnnounced(t *testing.T) {
	p := newActionsEnv(t)
	for attempt := 1; attempt <= 2; attempt++ {
		p.workflowRun(t, "requested", "", attempt)
		p.drain(time.Minute)
		p.workflowRun(t, "completed", "failure", attempt)
		p.drain(time.Minute)
		reply, _ := p.last(t, attempt*2, attempt)
		wantText(t, reply, "Workflow failed", fmt.Sprintf("/attempts/%d", attempt))
	}
}

func (p *prEnv) workflowJob(t *testing.T, id int, name, conclusion string) {
	t.Helper()
	p.github(t, "workflow_job", fmt.Sprintf(`{"action":"completed",%s,"workflow_job":{"id":%d,"run_id":42,"run_attempt":1,"name":%q,"conclusion":%q,`+
		`"started_at":"2026-12-24T10:00:00Z","completed_at":"2026-12-24T10:01:00Z"}}`, ghRepo, id, name, conclusion))
}

func TestWorkflowReplyNamesFailedJobs(t *testing.T) {
	p := newActionsEnv(t)
	p.workflowRun(t, "requested", "", 1)
	p.drain(time.Second)
	p.workflowJob(t, 1, "lint", "success")
	p.workflowJob(t, 2, "unit <linux>", "failure")
	p.workflowRun(t, "completed", "failure", 1)
	// GitHub does not promise the order: this job is told after its run.
	p.workflowJob(t, 3, "e2e", "timed_out")
	p.drain(time.Minute)
	reply := text(p.sent[len(p.sent)-1])
	wantText(t, reply, "Workflow failed", "e2e, unit &lt;linux&gt;")
	if len(p.sent) != 2 || strings.Contains(reply, "lint") {
		t.Fatalf("%d sent, reply: %s", len(p.sent), reply)
	}
}

func TestWorkflowReplyNamesFewJobs(t *testing.T) {
	p := newActionsEnv(t)
	p.workflowRun(t, "requested", "", 1)
	p.drain(time.Second)
	for i := 1; i <= 7; i++ {
		p.workflowJob(t, i, fmt.Sprintf("job-%d", i), "failure")
	}
	p.workflowRun(t, "completed", "failure", 1)
	p.drain(time.Minute)
	reply, _ := p.last(t, 2, 1)
	wantText(t, reply, "job-1, job-2, job-3, job-4, job-5, +2")
}
