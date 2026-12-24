package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/notify"
	"GitHub-GitLab-Notifier/internal/outbox"
	"GitHub-GitLab-Notifier/storage"
)

const glProject = `"project":{"path_with_namespace":"group/app","web_url":"https://git.example.com/group/app"}`

func newCIEnv(t *testing.T) *prEnv {
	p := newPREnv(t)
	p.connect(t, p.chat(t, 200, "en"), "https://git.example.com/group/app", "secret")
	return p
}

func (p *prEnv) gitlab(t *testing.T, event, body string) {
	t.Helper()
	p.seq++
	headers := map[string]string{"X-Gitlab-Event": event, "X-Gitlab-Token": "secret", "Idempotency-Key": fmt.Sprintf("gl-%d", p.seq)}
	if r := p.postOnly(t, headers, body); r.Code != 202 && r.Body.String() != "SKIPPED" {
		t.Fatalf("webhook: %d %s", r.Code, r.Body)
	}
}

// glBuild is a job of a pipeline event; end 0 means it is not finished.
func glBuild(id int, name, status string, start, end int) string {
	finished := "null"
	if end > 0 {
		finished = fmt.Sprintf(`"2026-12-24 10:%02d:00 UTC"`, end)
	}
	return fmt.Sprintf(`{"id":%d,"stage":"test","name":%q,"status":%q,"created_at":"2026-12-24 10:%02d:00 UTC","started_at":"2026-12-24 10:%02d:00 UTC","finished_at":%s}`,
		id, name, status, start, start, finished)
}

func (p *prEnv) pipeline(t *testing.T, status string, finished int, builds ...string) {
	t.Helper()
	at := "null"
	if finished > 0 {
		at = fmt.Sprintf(`"2026-12-24 10:%02d:30 UTC"`, finished)
	}
	p.gitlab(t, "Pipeline Hook", fmt.Sprintf(`{"object_kind":"pipeline","user":{"username":"dev"},%s,"object_attributes":{"id":31,"iid":3,"ref":"main",`+
		`"status":%q,"stages":["test"],"created_at":"2026-12-24 10:00:00 UTC","finished_at":%s},"builds":[%s]}`, glProject, status, at, strings.Join(builds, ",")))
}

func (p *prEnv) job(t *testing.T, id int, name, status string, start int) {
	t.Helper()
	p.gitlab(t, "Job Hook", fmt.Sprintf(`{"object_kind":"build","build_id":%d,"build_name":%q,"build_stage":"test","build_status":%q,"pipeline_id":31,`+
		`"build_created_at":"2026-12-24T10:%02d:00.5Z","build_started_at":"2026-12-24T10:%02d:00.9Z",%s}`, id, name, status, start, start, glProject))
}

func (p *prEnv) last(t *testing.T, sent, edits int) (lastSent, lastEdit string) {
	t.Helper()
	if len(p.sent) != sent || len(p.edit) != edits {
		var all []string
		for _, m := range p.sent {
			all = append(all, text(m))
		}
		t.Fatalf("%d sent, %d edits, want %d and %d\n%s", len(p.sent), len(p.edit), sent, edits, strings.Join(all, "\n---\n"))
	}
	if sent > 0 {
		lastSent = text(p.sent[sent-1])
	}
	if edits > 0 {
		lastEdit = text(p.edit[edits-1])
	}
	return lastSent, lastEdit
}

func wantText(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Fatalf("missing %q in\n%s", w, got)
		}
	}
}

func TestPipelineFailsAndIsFixed(t *testing.T) {
	p := newCIEnv(t)
	p.pipeline(t, "running", 0, glBuild(1, "lint", "running", 1, 0), glBuild(2, "unit", "pending", 1, 0))
	p.drain(time.Second)
	first, _ := p.last(t, 1, 0)
	wantText(t, first, "CI running", "#3 Pipeline", "lint", "unit")

	p.job(t, 1, "lint", "success", 1)
	p.drain(time.Minute)
	_, edit := p.last(t, 1, 1)
	wantText(t, edit, "CI running", "#3 Pipeline", "CI passed")

	p.pipeline(t, "failed", 5, glBuild(1, "lint", "success", 1, 2), glBuild(2, "unit", "failed", 1, 5))
	p.drain(time.Minute)
	reply, edit := p.last(t, 2, 2)
	wantText(t, edit, "CI failed")
	wantText(t, reply, "Pipeline failed", "#3", "unit")
	if strings.Contains(reply, "lint") {
		t.Fatalf("reply names a job that passed: %s", reply)
	}
	if fmt.Sprint(p.sent[1]["reply_parameters"]) == "<nil>" {
		t.Fatalf("not a reply: %v", p.sent[1])
	}

	// A late event of the finished run changes nothing in the text.
	p.job(t, 2, "unit", "running", 1)
	p.drain(time.Minute)
	if late := text(p.edit[len(p.edit)-1]); late != edit {
		t.Fatalf("late event changed the message:\n%s", late)
	}
	edits := len(p.edit)

	// The job is retried: the same message runs again.
	p.job(t, 3, "unit", "running", 9)
	p.drain(time.Minute)
	_, edit = p.last(t, 2, edits+1)
	wantText(t, edit, "CI running")
	if strings.Contains(edit, "CI failed") {
		t.Fatalf("the old job is still there: %s", edit)
	}

	p.pipeline(t, "success", 12, glBuild(1, "lint", "success", 1, 2), glBuild(3, "unit", "success", 9, 12))
	p.drain(time.Minute)
	reply, edit = p.last(t, 3, edits+2)
	wantText(t, edit, "CI passed")
	wantText(t, reply, "Pipeline fixed", "#3")

	// GitLab can be asked to send an event again: nothing new to tell.
	p.pipeline(t, "success", 12, glBuild(1, "lint", "success", 1, 2), glBuild(3, "unit", "success", 9, 12))
	p.drain(time.Minute)
	if len(p.sent) != 3 {
		t.Fatalf("repeated result was announced: %s", text(p.sent[len(p.sent)-1]))
	}
}

func TestPipelineSuccessAndCancelAreQuiet(t *testing.T) {
	for _, status := range []string{"success", "canceled", "manual"} {
		p := newCIEnv(t)
		p.pipeline(t, "running", 0)
		p.drain(time.Second)
		p.pipeline(t, status, 5)
		p.drain(time.Minute)
		p.last(t, 1, 1)
	}
}

// A failure that is the first thing the chat learns is told once.
func TestPipelineFirstSeenFailed(t *testing.T) {
	p := newCIEnv(t)
	p.pipeline(t, "failed", 5, glBuild(2, "unit", "failed", 1, 5))
	p.drain(time.Second)
	sent, _ := p.last(t, 1, 0)
	wantText(t, sent, "CI failed", "unit")
}

func TestJobEventsNeverPost(t *testing.T) {
	p := newCIEnv(t)
	p.job(t, 2, "unit", "running", 1)
	p.drain(time.Minute)
	p.last(t, 0, 0)
	p.pipeline(t, "running", 0)
	p.drain(time.Minute)
	sent, _ := p.last(t, 1, 0)
	wantText(t, sent, "#3 Pipeline", "unit")
}

func TestSkippedPipelineIsNotPosted(t *testing.T) {
	p := newCIEnv(t)
	p.pipeline(t, "skipped", 0)
	p.drain(time.Minute)
	p.last(t, 0, 0)
}

func TestPipelineWithoutEditsPostsOnlyResults(t *testing.T) {
	p := newCIEnv(t)
	p.o.SetEditMaxAge(0)
	p.pipeline(t, "running", 0)
	p.job(t, 2, "unit", "running", 1)
	p.drain(time.Minute)
	p.last(t, 0, 0)
	p.pipeline(t, "failed", 5, glBuild(2, "unit", "failed", 1, 5))
	p.drain(time.Minute)
	sent, _ := p.last(t, 1, 0)
	wantText(t, sent, "CI failed")
}

// A message posted by an older version has no stored pipeline behind it: a
// job event must not replace it with a list of one job.
func TestJobEventKeepsMessageOfUnknownPipeline(t *testing.T) {
	p := newCIEnv(t)
	dest := p.destination(t)
	p.queue(t, dest, outbox.Payload{Lang: i18n.EN, N: notify.Notification{Key: "gitlab:git.example.com/group/app:pipeline:31", Heading: "CI failed"}})
	p.drain(time.Second)
	p.last(t, 1, 0)
	p.job(t, 3, "unit", "running", 9)
	p.drain(time.Minute)
	p.last(t, 1, 0)
	p.pipeline(t, "success", 12)
	p.drain(time.Minute)
	_, edit := p.last(t, 1, 1)
	wantText(t, edit, "CI passed", "#3 Pipeline")
}

func (p *prEnv) destination(t *testing.T) int64 {
	t.Helper()
	repo, err := p.store.FindRepo("https://git.example.com/group/app")
	must(t, err)
	subs, err := p.store.Subscribers(repo.ID)
	must(t, err)
	return subs[0].ID
}

func (p *prEnv) queue(t *testing.T, dest int64, pl outbox.Payload) {
	t.Helper()
	raw, err := json.Marshal(pl)
	must(t, err)
	_, err = p.o.EnqueueDelivery(storage.Delivery{DeliveryID: "old", Platform: "GITLAB", ReceivedAt: p.now},
		[]storage.OutboxItem{{DestinationID: dest, Payload: raw, NextAttemptAt: p.now}})
	must(t, err)
}
