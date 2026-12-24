package outbox

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/livepr"
	"GitHub-GitLab-Notifier/internal/messenger"
	"GitHub-GitLab-Notifier/internal/notify"
	"GitHub-GitLab-Notifier/storage"
)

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

// A reply cannot point into another thread; it is sent without the link.
func TestReplyToCardInAnotherThread(t *testing.T) {
	e := newEnv(t, editCaps)
	e.prEvent(t, e.pr(livepr.Open, 1), false, "")
	e.drain()
	e.pass(time.Minute)
	raw, _ := json.Marshal(Payload{N: notify.Notification{Compact: true, Heading: "merged"}, ReplyKey: prKey})
	if _, err := e.o.EnqueueDelivery(storage.Delivery{DeliveryID: "other", Platform: "GitHub", ReceivedAt: e.now},
		[]storage.OutboxItem{{DestinationID: e.a.ID, ThreadID: "7", Payload: raw, NextAttemptAt: e.now}}); err != nil {
		t.Fatal(err)
	}
	e.drain()
	if got := e.m.Sent[len(e.m.Sent)-1]; got.N.Heading != "merged" || got.Target.ReplyTo != "" || got.Target.ThreadID != "7" {
		t.Errorf("sent %+v", got)
	}
}
