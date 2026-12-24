package outbox

import (
	"testing"
	"time"

	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/liveci"
	"GitHub-GitLab-Notifier/internal/messenger"
	"GitHub-GitLab-Notifier/internal/notify"
)

const pipelineKey = "gitlab:git.example.com/a/b:pipeline:1"

func (e *env) pipelineNotice(status, conclusion string) notify.Notification {
	return liveci.Render(i18n.EN, pipelineKey, liveci.State{Restarts: true,
		Run: liveci.Run{Number: 1, Name: "Pipeline", Status: status, Conclusion: conclusion, Updated: e.now.Truncate(time.Second)}})
}

// The message is edited where it was posted, whatever thread the chat's
// route names now.
func TestPipelineStaysInItsThread(t *testing.T) {
	e := newEnv(t, editCaps)
	e.snapshot(t, e.pipelineNotice("in_progress", ""))
	e.drain()
	e.pass(time.Minute)
	e.lateTopic(t, "failed", Payload{N: e.pipelineNotice("completed", "failed")})
	e.drain()
	e.counts(t, 1, 1)
	if got := e.m.NotificationEdits[0]; got.Ref.ID != "1" || got.Target.ThreadID != "" {
		t.Errorf("edit %+v", got)
	}
}

func TestPipelineOfDeletedThreadIsReplaced(t *testing.T) {
	e := newEnv(t, editCaps)
	e.snapshot(t, e.pipelineNotice("in_progress", ""))
	e.drain()
	e.pass(time.Minute)
	e.m.NotificationEditErr = messenger.ErrThreadNotFound
	e.lateTopic(t, "failed", Payload{N: e.pipelineNotice("completed", "failed")})
	e.drain()
	e.counts(t, 2, 1)
	if got := e.m.Sent[1]; got.Target.ThreadID != "7" || got.N.Heading != "❌ CI failed" {
		t.Errorf("sent %+v", got)
	}
}

func TestRedeliveredPipelineShowsCurrentState(t *testing.T) {
	e := newEnv(t, editCaps)
	e.m.Fail(func(call int, _ messenger.Target) error {
		if call == 1 {
			return messenger.ErrRejected
		}
		return nil
	})
	e.lateTopic(t, "running", Payload{N: e.pipelineNotice("in_progress", "")})
	e.drain()
	e.pass(time.Minute)
	e.lateTopic(t, "passed", Payload{N: e.pipelineNotice("completed", "success")})
	e.drain()
	e.pass(time.Minute)
	e.redeliver(t, "running")
	for _, edit := range e.m.NotificationEdits {
		if edit.N.Heading != "✅ CI passed" {
			t.Errorf("edited back to %q", edit.N.Heading)
		}
	}
	e.counts(t, 1, 1)
}
