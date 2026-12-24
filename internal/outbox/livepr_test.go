package outbox

import (
	"encoding/json"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/livepr"
	"GitHub-GitLab-Notifier/internal/messenger"
	"GitHub-GitLab-Notifier/internal/notify"
	"GitHub-GitLab-Notifier/storage"
)

func TestMain(m *testing.M) {
	if err := i18n.Load("../../locales"); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

const prKey = "github:github.com/octo/hello:pr:12"

var editCaps = messenger.Caps{Edit: true}

func (e *env) pr(status livepr.Status, additions int) livepr.PR {
	return livepr.PR{Ref: "#12", Title: "Dark mode", Status: status, Updated: e.now,
		HasStats: additions > 0, Additions: additions, Files: additions}
}

// prEvent queues an event as the server does: the card row, then the reply.
func (e *env) prEvent(t *testing.T, pr livepr.PR, updateOnly bool, reply string) string {
	t.Helper()
	e.seq++
	id := fmt.Sprintf("pr-%d", e.seq)
	card := livepr.Render(i18n.EN, prKey, livepr.State{PR: pr})
	card.Final = !updateOnly
	payloads := []Payload{{Lang: i18n.EN, N: card, UpdateOnly: updateOnly}}
	if reply != "" {
		payloads = append(payloads, Payload{Lang: i18n.EN, N: notify.Notification{Compact: true, Heading: reply}, ReplyKey: prKey})
	}
	var items []storage.OutboxItem
	for _, p := range payloads {
		raw, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, storage.OutboxItem{DestinationID: e.a.ID, Payload: raw, NextAttemptAt: e.now})
	}
	if _, err := e.o.EnqueueDelivery(storage.Delivery{DeliveryID: id, Platform: "GitHub", ReceivedAt: e.now, HTTPStatus: 202}, items); err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *env) pass(d time.Duration) { e.now = e.now.Add(d) }

func (e *env) counts(t *testing.T, sent, edits int) {
	t.Helper()
	if len(e.m.Sent) != sent || len(e.m.NotificationEdits) != edits {
		t.Fatalf("%d sent %v, %d edits, want %d and %d", len(e.m.Sent), headings(e.m.Sent), len(e.m.NotificationEdits), sent, edits)
	}
}

func TestReplyFollowsEditedCard(t *testing.T) {
	e := newEnv(t, editCaps)
	e.prEvent(t, e.pr(livepr.Open, 1), false, "")
	e.drain()
	e.pass(time.Minute)
	id := e.prEvent(t, e.pr(livepr.Merged, 1), false, "merged")
	e.drain()
	e.counts(t, 2, 1)
	if got := e.m.Sent[1]; got.N.Heading != "merged" || got.Target.ReplyTo != "1" {
		t.Errorf("reply %+v", got)
	}
	if edit := e.m.NotificationEdits[0]; edit.Ref.ID != "1" || edit.N.Heading != "🟣 Merged" {
		t.Errorf("edit %+v", edit)
	}
	if e.status(t, id) != storage.DeliveryDelivered {
		t.Errorf("status %s", e.status(t, id))
	}
}

func TestReplyDroppedWhenCardIsNew(t *testing.T) {
	t.Run("no earlier card", func(t *testing.T) {
		e := newEnv(t, editCaps)
		id := e.prEvent(t, e.pr(livepr.Merged, 1), false, "merged")
		e.drain()
		e.counts(t, 1, 0)
		if e.status(t, id) != storage.DeliveryDelivered {
			t.Errorf("status %s", e.status(t, id))
		}
	})
	t.Run("editing disabled", func(t *testing.T) {
		e := newEnv(t, editCaps)
		e.o.SetEditMaxAge(0)
		e.prEvent(t, e.pr(livepr.Merged, 1), false, "merged")
		e.drain()
		e.counts(t, 1, 0)
	})
	t.Run("card deleted", func(t *testing.T) {
		e := newEnv(t, editCaps)
		e.prEvent(t, e.pr(livepr.Open, 1), false, "")
		e.drain()
		e.pass(time.Minute)
		e.m.NotificationEditErr = messenger.ErrMessageNotFound
		e.prEvent(t, e.pr(livepr.Merged, 1), false, "merged")
		e.drain()
		e.counts(t, 2, 1)
		if e.m.Sent[1].N.Heading != "🟣 Merged" {
			t.Errorf("sent %v", headings(e.m.Sent))
		}
	})
}

// An event that arrives while the card is being posted is not on that card,
// so it still needs its reply.
func TestReplyKeptWhenCardWasInFlight(t *testing.T) {
	e := newEnv(t, editCaps)
	e.prEvent(t, e.pr(livepr.Open, 1), false, "")
	e.m.Fail(func(call int, _ messenger.Target) error {
		if call == 1 {
			e.pass(time.Second)
			e.prEvent(t, e.pr(livepr.Merged, 1), false, "merged")
			e.pass(time.Second)
		}
		return nil
	})
	e.drain()
	e.pass(time.Minute)
	e.drain()
	e.counts(t, 2, 1)
	if e.m.Sent[1].N.Heading != "merged" || e.m.Sent[1].Target.ReplyTo != "1" {
		t.Errorf("sent %+v", e.m.Sent[1])
	}
}

func TestUpdateOnlyNeverPosts(t *testing.T) {
	t.Run("no card", func(t *testing.T) {
		e := newEnv(t, editCaps)
		id := e.prEvent(t, e.pr(livepr.Open, 1), true, "")
		e.drain()
		e.counts(t, 0, 0)
		if e.status(t, id) != storage.DeliveryDelivered {
			t.Errorf("status %s", e.status(t, id))
		}
	})
	t.Run("card deleted", func(t *testing.T) {
		e := newEnv(t, editCaps)
		e.prEvent(t, e.pr(livepr.Open, 1), false, "")
		e.drain()
		e.pass(time.Minute)
		e.m.NotificationEditErr = messenger.ErrMessageNotFound
		id := e.prEvent(t, e.pr(livepr.Open, 2), true, "")
		e.pass(time.Minute)
		e.drain()
		e.counts(t, 1, 1)
		if e.status(t, id) != storage.DeliveryDelivered {
			t.Errorf("status %s", e.status(t, id))
		}
	})
	t.Run("card too old", func(t *testing.T) {
		e := newEnv(t, editCaps)
		e.prEvent(t, e.pr(livepr.Open, 1), false, "")
		e.drain()
		e.pass(8 * 24 * time.Hour)
		e.prEvent(t, e.pr(livepr.Open, 2), true, "")
		e.drain()
		e.counts(t, 1, 0)
	})
	t.Run("thread gone", func(t *testing.T) {
		e := newEnv(t, editCaps)
		e.prEvent(t, e.pr(livepr.Open, 1), false, "")
		e.drain()
		e.pass(time.Minute)
		e.m.NotificationEditErr = messenger.ErrThreadNotFound
		e.prEvent(t, e.pr(livepr.Open, 2), true, "")
		e.pass(time.Minute)
		e.drain()
		if len(e.m.Sent) != 1 {
			t.Errorf("sent %v", headings(e.m.Sent))
		}
	})
}

func TestSilentStateAppearsLater(t *testing.T) {
	e := newEnv(t, editCaps)
	e.prEvent(t, e.pr(livepr.Open, 42), true, "")
	e.drain()
	e.pass(30 * 24 * time.Hour)
	e.prEvent(t, e.pr(livepr.Merged, 0), false, "merged")
	e.drain()
	e.counts(t, 1, 0)
	if s, err := livepr.Read(e.m.Sent[0].N); err != nil || s.PR.Additions != 42 || s.PR.Status != livepr.Merged {
		t.Errorf("state %+v %v", s, err)
	}
}

func TestCoalescedOpenAndSilentPosts(t *testing.T) {
	e := newEnv(t, editCaps)
	e.prEvent(t, e.pr(livepr.Open, 1), false, "")
	e.prEvent(t, e.pr(livepr.Open, 2), true, "")
	e.drain()
	e.counts(t, 1, 0)
	if s, _ := livepr.Read(e.m.Sent[0].N); s.PR.Additions != 2 {
		t.Errorf("state %+v", s)
	}
}

func TestReplySentWhenCardFails(t *testing.T) {
	e := newEnv(t, editCaps)
	e.prEvent(t, e.pr(livepr.Open, 1), false, "")
	e.drain()
	e.pass(time.Minute)
	e.m.NotificationEditErr = messenger.ErrRejected
	e.prEvent(t, e.pr(livepr.Merged, 1), false, "merged")
	e.drain()
	e.counts(t, 2, 1)
	if e.m.Sent[1].N.Heading != "merged" {
		t.Errorf("sent %v", headings(e.m.Sent))
	}
}

// lateTopic queues an event the way a chat routed to thread 7 gets it.
func (e *env) lateTopic(t *testing.T, id string, p Payload) {
	t.Helper()
	p.Lang = i18n.EN
	raw, _ := json.Marshal(p)
	if _, err := e.o.EnqueueDelivery(storage.Delivery{DeliveryID: id, Platform: "GitHub", ReceivedAt: e.now},
		[]storage.OutboxItem{{DestinationID: e.a.ID, ThreadID: "7", Payload: raw, NextAttemptAt: e.now}}); err != nil {
		t.Fatal(err)
	}
}

// The card stays where it was posted, also when the chat's route names
// another thread: one deleted since, or one made after the card.
func TestCardAndReplyStayTogether(t *testing.T) {
	e := newEnv(t, editCaps)
	e.prEvent(t, e.pr(livepr.Open, 1), false, "")
	e.drain()
	e.pass(time.Minute)
	e.lateTopic(t, "silent", Payload{N: livepr.Render(i18n.EN, prKey, livepr.State{PR: e.pr(livepr.Open, 2)}), UpdateOnly: true})
	e.pass(time.Minute)
	e.drain()
	e.counts(t, 1, 1)
	if got := e.m.NotificationEdits[0]; got.Ref.ID != "1" || got.Target.ThreadID != "" {
		t.Errorf("edit %+v", got)
	}
	if ref, err := e.store.MessageFor(e.a.ID, prKey); err != nil || ref.ThreadID != "" {
		t.Errorf("reference %+v %v", ref, err)
	}
	e.lateTopic(t, "reply", Payload{N: notify.Notification{Compact: true, Heading: "merged"}, ReplyKey: prKey})
	e.drain()
	if got := e.m.Sent[len(e.m.Sent)-1]; got.N.Heading != "merged" || got.Target.ReplyTo != "1" || got.Target.ThreadID != "" {
		t.Errorf("sent %+v", got)
	}
}

// A card whose thread is gone is replaced in the chat's current thread.
func TestCardOfDeletedThreadIsReplaced(t *testing.T) {
	e := newEnv(t, editCaps)
	e.prEvent(t, e.pr(livepr.Open, 1), false, "")
	e.drain()
	e.pass(time.Minute)
	e.m.NotificationEditErr = messenger.ErrThreadNotFound
	e.lateTopic(t, "merged", Payload{N: livepr.Render(i18n.EN, prKey, livepr.State{PR: e.pr(livepr.Merged, 1)})})
	e.pass(time.Minute)
	e.drain()
	e.counts(t, 2, 1)
	if got := e.m.Sent[1]; got.Target.ThreadID != "7" || got.N.Heading != "🟣 Merged" {
		t.Errorf("sent %+v", got)
	}
}

func TestRedeliveredCardShowsCurrentState(t *testing.T) {
	e := newEnv(t, editCaps)
	e.m.Fail(func(call int, _ messenger.Target) error {
		if call == 1 {
			return messenger.ErrRejected
		}
		return nil
	})
	first := e.prEvent(t, e.pr(livepr.Open, 1), false, "")
	e.drain()
	e.pass(time.Minute)
	e.prEvent(t, e.pr(livepr.Merged, 1), false, "merged")
	e.drain()
	e.counts(t, 1, 0)
	e.pass(time.Minute)
	e.redeliver(t, first)
	for _, edit := range e.m.NotificationEdits {
		if edit.N.Heading != "🟣 Merged" {
			t.Errorf("edited back to %q", edit.N.Heading)
		}
	}
	e.counts(t, 1, 1)
}

// A card posted by a late redelivery is as new as any other.
func TestLateRedeliveredCardIsEditable(t *testing.T) {
	e := newEnv(t, editCaps)
	e.m.Fail(func(call int, _ messenger.Target) error {
		if call <= 2 {
			return messenger.ErrRejected
		}
		return nil
	})
	id := e.prEvent(t, e.pr(livepr.Merged, 1), false, "merged")
	e.drain()
	e.pass(8 * 24 * time.Hour)
	e.redeliver(t, id)
	e.counts(t, 1, 0) // the card alone, without the reply
	e.pass(time.Hour)
	e.prEvent(t, e.pr(livepr.Merged, 2), true, "")
	e.pass(time.Minute)
	e.drain()
	e.counts(t, 1, 1)
}

func (e *env) redeliver(t *testing.T, id string) {
	t.Helper()
	_, row, err := e.store.DeliveryState("GitHub", id)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := e.o.RequeueDead(row); err != nil || n == 0 {
		t.Fatalf("requeued %d %v", n, err)
	}
	e.drain()
}

// Queue times follow the order in which events are stored, also when two
// webhooks are handled at once.
func TestQueueTimesFollowStoredOrder(t *testing.T) {
	e := newEnv(t, editCaps)
	start, paused, second := e.now, make(chan struct{}), make(chan struct{})
	var calls atomic.Int64
	e.o.clock = func() time.Time {
		n := calls.Add(1)
		if n == 1 {
			close(paused)
			select {
			case <-second:
			case <-time.After(200 * time.Millisecond):
			}
		}
		return start.Add(time.Duration(n) * time.Second)
	}
	enqueue := func(id string) {
		raw, _ := json.Marshal(Payload{N: livepr.Render(i18n.EN, prKey, livepr.State{PR: livepr.PR{Status: livepr.Open}})})
		if _, err := e.o.EnqueueDelivery(storage.Delivery{DeliveryID: id, Platform: "GitHub", ReceivedAt: start},
			[]storage.OutboxItem{{DestinationID: e.a.ID, Payload: raw, NextAttemptAt: start}}); err != nil {
			t.Error(err)
		}
	}
	firstDone := make(chan struct{})
	go func() { enqueue("1"); close(firstDone) }()
	<-paused
	enqueue("2")
	close(second)
	<-firstDone
	it, err := e.store.ClaimNext("telegram", start.Add(time.Hour), nil)
	if err != nil || it == nil {
		t.Fatal(it, err)
	}
	var p Payload
	if err := json.Unmarshal(it.Payload, &p); err != nil || !p.QueuedAt.After(start.Add(time.Second)) {
		t.Errorf("the merged row is as old as its first event: %v %v", p.QueuedAt, err)
	}
}
