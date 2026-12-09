package outbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"GitHub-GitLab-Notifier/internal/messenger"
	"GitHub-GitLab-Notifier/internal/notify"
	"GitHub-GitLab-Notifier/storage"
)

func (e *env) keyed(t *testing.T, n notify.Notification, thread string, dests ...storage.Destination) string {
	t.Helper()
	e.seq++
	id := fmt.Sprintf("keyed-%d", e.seq)
	var items []storage.OutboxItem
	for _, d := range dests {
		payload, err := json.Marshal(Payload{N: n, Look: "classic"})
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, storage.OutboxItem{DestinationID: d.ID, ThreadID: thread, Payload: payload, NextAttemptAt: e.now})
	}
	if _, err := e.store.EnqueueDelivery(storage.Delivery{DeliveryID: id, Platform: "GitHub", ReceivedAt: e.now}, items); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestKeyedMessagesEditPerDestinationAndAccumulateState(t *testing.T) {
	e := newEnv(t, messenger.Caps{Edit: true})
	e.keyed(t, notify.Notification{Key: "run:1", Heading: "first", State: map[string]json.RawMessage{"job-1": json.RawMessage(`{"status":"done"}`)}}, "", e.a, e.b)
	e.keyed(t, notify.Notification{Key: "run:1", Heading: "second", State: map[string]json.RawMessage{"job-2": json.RawMessage(`{"status":"running"}`)}}, "", e.a, e.b)
	e.drain()
	if len(e.m.SentList()) != 2 || len(e.m.NotificationEdits) != 2 {
		t.Fatalf("sends=%d edits=%d", len(e.m.SentList()), len(e.m.NotificationEdits))
	}
	for _, edit := range e.m.NotificationEdits {
		if edit.N.Heading != "second" || len(edit.N.State) != 2 {
			t.Errorf("edit lost state: %+v", edit)
		}
	}
	for _, d := range []storage.Destination{e.a, e.b} {
		ref, err := e.store.MessageFor(d.ID, "run:1")
		if err != nil || ref == nil {
			t.Fatalf("reference: %+v %v", ref, err)
		}
		var state map[string]json.RawMessage
		if err := json.Unmarshal(ref.State, &state); err != nil || len(state) != 2 {
			t.Errorf("stored state %s: %v", ref.State, err)
		}
	}
}

func TestDeletedMessageIsReplacedAndNewReferenceIsUsed(t *testing.T) {
	e := newEnv(t, messenger.Caps{Edit: true})
	n := notify.Notification{Key: "run:1"}
	e.keyed(t, n, "", e.a)
	e.drain()
	e.m.NotificationEditErr = messenger.ErrMessageNotFound
	e.keyed(t, n, "", e.a)
	e.drain()
	e.m.NotificationEditErr = nil
	e.keyed(t, n, "", e.a)
	e.drain()
	if len(e.m.SentList()) != 2 || len(e.m.NotificationEdits) != 2 || e.m.NotificationEdits[1].Ref.ID != "2" {
		t.Fatalf("replacement not used: %+v", e.m.NotificationEdits)
	}
}

func TestTransientEditFailureRetriesWithoutSendingAgain(t *testing.T) {
	e := newEnv(t, messenger.Caps{Edit: true})
	n := notify.Notification{Key: "run:1"}
	e.keyed(t, n, "", e.a)
	e.drain()
	e.m.NotificationEditErr = errors.New("network outage")
	id := e.keyed(t, n, "", e.a)
	e.drain()
	if len(e.m.SentList()) != 1 || e.status(t, id) != storage.DeliveryQueued {
		t.Fatal("edit outage caused a duplicate send or lost retry")
	}
	e.m.NotificationEditErr = nil
	e.now = e.now.Add(Delay(1))
	e.drain()
	if len(e.m.SentList()) != 1 || len(e.m.NotificationEdits) != 2 || e.status(t, id) != storage.DeliveryDelivered {
		t.Fatal("edit was not retried")
	}
}

func TestRateLimitedEditWaitsWithoutReplacement(t *testing.T) {
	e := newEnv(t, messenger.Caps{Edit: true})
	n := notify.Notification{Key: "run:1"}
	e.keyed(t, n, "", e.a)
	e.drain()
	e.m.NotificationEditErr = &messenger.RateLimited{RetryAfter: time.Minute}
	id := e.keyed(t, n, "", e.a)
	e.drain()
	e.now = e.now.Add(59 * time.Second)
	e.drain()
	if len(e.m.NotificationEdits) != 1 || len(e.m.SentList()) != 1 {
		t.Fatal("rate limit produced a premature retry or replacement")
	}
	e.m.NotificationEditErr = nil
	e.now = e.now.Add(time.Second)
	e.drain()
	if len(e.m.NotificationEdits) != 2 || e.status(t, id) != storage.DeliveryDelivered {
		t.Fatal("edit did not resume after retry_after")
	}
}

func TestEditAgeUsesOriginalSendTime(t *testing.T) {
	e := newEnv(t, messenger.Caps{Edit: true})
	n := notify.Notification{Key: "run:1"}
	created := e.now
	e.keyed(t, n, "", e.a)
	e.drain()
	e.now = created.Add(6 * 24 * time.Hour)
	e.keyed(t, n, "", e.a)
	e.drain()
	ref, err := e.store.MessageFor(e.a.ID, n.Key)
	if err != nil || ref == nil || !ref.CreatedAt.Equal(created) {
		t.Fatalf("edit reset message age: %+v %v", ref, err)
	}
	e.now = created.Add(7 * 24 * time.Hour)
	e.keyed(t, n, "", e.a)
	e.drain()
	if len(e.m.SentList()) != 2 || len(e.m.NotificationEdits) != 1 {
		t.Fatal("old message was edited instead of replaced")
	}
	ref, _ = e.store.MessageFor(e.a.ID, n.Key)
	if !ref.CreatedAt.Equal(e.now) {
		t.Error("replacement kept the old creation time")
	}
}

func TestEditingDisabledOrTargetChangedSendsNewMessage(t *testing.T) {
	for _, scenario := range []string{"no capability", "disabled", "thread", "chat", "unkeyed"} {
		t.Run(scenario, func(t *testing.T) {
			e := newEnv(t, messenger.Caps{Edit: scenario != "no capability"})
			if scenario == "disabled" {
				e.o.SetEditMaxAge(0)
			}
			n := notify.Notification{Key: "run:1"}
			if scenario == "unkeyed" {
				n.Key = ""
			}
			e.keyed(t, n, "", e.a)
			e.drain()
			thread := ""
			if scenario == "thread" {
				thread = "5"
			}
			if scenario == "chat" {
				if err := e.store.MoveDestination(e.a.ID, "-99"); err != nil {
					t.Fatal(err)
				}
			}
			e.keyed(t, n, thread, e.a)
			e.drain()
			if len(e.m.SentList()) != 2 || len(e.m.NotificationEdits) != 0 {
				t.Fatal("message was edited in an incompatible target")
			}
		})
	}
}

func TestReferenceSurvivesDatabaseReopen(t *testing.T) {
	e := newEnv(t, messenger.Caps{Edit: true})
	n := notify.Notification{Key: "run:1"}
	e.keyed(t, n, "", e.a)
	e.drain()
	if err := e.store.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := storage.Open(e.path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	e.store = s
	e.o = New(s, map[string]messenger.Messenger{"telegram": e.m}, e.metrics, func() time.Time { return e.now })
	e.keyed(t, n, "", e.a)
	e.drain()
	if len(e.m.SentList()) != 1 || len(e.m.NotificationEdits) != 1 || e.m.NotificationEdits[0].Ref.ID != "1" {
		t.Fatal("restart lost the remote message ID")
	}
}
