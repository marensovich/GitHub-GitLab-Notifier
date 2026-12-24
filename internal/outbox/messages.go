package outbox

import (
	"encoding/json"
	"errors"
	"time"

	"GitHub-GitLab-Notifier/internal/liveci"
	"GitHub-GitLab-Notifier/internal/messenger"
	"GitHub-GitLab-Notifier/internal/notify"
	"GitHub-GitLab-Notifier/storage"
)

func (o *Outbox) editorFor(m messenger.Messenger, to messenger.Target, previous *storage.Message) (messenger.NotificationEditor, bool) {
	editor, ok := m.(messenger.NotificationEditor)
	return editor, ok && m.Caps().Edit && previous != nil && previous.ChatID == to.ChatID &&
		previous.ThreadID == to.ThreadID && o.editMaxAge > 0 && o.clock().Sub(previous.CreatedAt) < o.editMaxAge
}

// SetEditMaxAge configures the age of a remote message after which an update
// sends a replacement. Call before Run; zero disables editing.
func (o *Outbox) SetEditMaxAge(age time.Duration) { o.editMaxAge = age }

// failedJobs names the failed jobs of the run that a sent message shows, for a
// reply whose own event does not list them: GitHub reports jobs separately.
// GitLab lists them, and its pipeline may already have run again.
func failedJobs(state []byte) string {
	var n notify.Notification
	if err := json.Unmarshal(state, &n.State); err != nil || !liveci.Has(n) {
		return ""
	}
	s, err := liveci.Read(n)
	if err != nil || s.Restarts {
		return ""
	}
	return liveci.FailedJobsText(s)
}

func (o *Outbox) previousMessage(destID int64, p *Payload) (*storage.Message, error) {
	if p.N.Key == "" {
		return nil, nil
	}
	m, err := o.store.MessageFor(destID, p.N.Key)
	if err != nil || m == nil {
		return m, err
	}
	// CI and pull request snapshots have already been reduced atomically at enqueue time. A
	// remote reference may hold an older snapshot or a different private scope.
	if aggregated(p.N) {
		return m, nil
	}
	var state map[string]json.RawMessage
	if err := json.Unmarshal(m.State, &state); err != nil {
		return nil, err
	}
	if state == nil {
		state = map[string]json.RawMessage{}
	}
	// Each incoming entry replaces that named entry; absent entries survive.
	// CI handlers can use job IDs as names and enforce their own event order.
	for key, value := range p.N.State {
		state[key] = value
	}
	p.N.State = state
	return m, nil
}

func (o *Outbox) completeMessage(it *storage.OutboxItem, to messenger.Target, p Payload, previous *storage.Message, edited bool, attempts []notify.Attempt) error {
	if p.N.Key == "" {
		return o.store.MarkDone(it.ID)
	}
	var last notify.Attempt
	if len(attempts) > 0 {
		last = attempts[len(attempts)-1]
	}
	if last.MessageID == "" {
		return errors.New("successful notification has no message ID")
	}
	state, err := json.Marshal(p.N.State)
	if err != nil {
		return err
	}
	if p.N.State == nil {
		state = []byte("{}")
	}
	now := o.clock()
	created := now
	if !p.QueuedAt.IsZero() {
		// The newest event the message shows: replies to later events, such as
		// one that arrived during the send, are still due.
		created = p.QueuedAt
	}
	if edited && previous != nil {
		created = previous.CreatedAt
	}
	return o.store.MarkDoneWithMessage(it.ID, &storage.Message{
		DestinationID: it.DestinationID, Key: p.N.Key, MessageID: last.MessageID,
		ChatID: to.ChatID, ThreadID: to.ThreadID, Format: last.Format, State: state,
		CreatedAt: created, UpdatedAt: now,
	})
}
