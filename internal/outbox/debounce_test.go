package outbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"GitHub-GitLab-Notifier/internal/messenger"
	"GitHub-GitLab-Notifier/internal/notify"
	"GitHub-GitLab-Notifier/storage"
)

func (e *env) snapshot(t *testing.T, n notify.Notification, dests ...storage.Destination) string {
	t.Helper()
	e.seq++
	id := fmt.Sprintf("snapshot-%d", e.seq)
	if len(dests) == 0 {
		dests = []storage.Destination{e.a}
	}
	var items []storage.OutboxItem
	for _, d := range dests {
		payload, err := json.Marshal(Payload{N: n, Look: "classic"})
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, storage.OutboxItem{DestinationID: d.ID, Payload: payload, NextAttemptAt: e.now})
	}
	if _, err := e.o.EnqueueDelivery(storage.Delivery{DeliveryID: id, Platform: "GitHub", ReceivedAt: e.now}, items); err != nil {
		t.Fatal(err)
	}
	return id
}

func progress(i int) notify.Notification {
	return notify.Notification{Key: "run:1", Heading: fmt.Sprintf("progress-%d", i),
		State: map[string]json.RawMessage{fmt.Sprintf("job-%d", i): json.RawMessage(`{"status":"done"}`)}}
}

func TestBurstOfThirtyUpdatesMakesOneEdit(t *testing.T) {
	e := newEnv(t, messenger.Caps{Edit: true, PerChatRate: 1, PerChatBurst: 1})
	e.snapshot(t, notify.Notification{Key: "run:1", Heading: "started"})
	e.drain()
	var deliveries []string
	for i := 0; i < 30; i++ {
		deliveries = append(deliveries, e.snapshot(t, progress(i)))
		e.drain()
		if i < 29 {
			e.now = e.now.Add(33 * time.Millisecond)
		}
	}
	if pending, _, _ := e.store.OutboxCounts(); pending != 1 || len(e.m.NotificationEdits) != 0 {
		t.Fatal("burst was not held as one snapshot")
	}
	e.now = e.now.Add(2*time.Second - time.Millisecond)
	e.drain()
	if len(e.m.NotificationEdits) != 0 {
		t.Fatal("edit happened before the quiet window ended")
	}
	e.now = e.now.Add(time.Millisecond)
	e.drain()
	if len(e.m.NotificationEdits) != 1 || len(e.m.SentList()) != 1 {
		t.Fatalf("sends=%d edits=%d", len(e.m.SentList()), len(e.m.NotificationEdits))
	}
	last := e.m.NotificationEdits[0].N
	if last.Heading != "progress-29" || len(last.State) != 30 {
		t.Fatalf("lost snapshot/state: %+v", last)
	}
	for _, id := range deliveries {
		if e.status(t, id) != storage.DeliveryDelivered {
			t.Errorf("coalesced delivery %s not completed", id)
		}
	}
}

func TestContinuousUpdatesCannotPostponeBeyondMaximum(t *testing.T) {
	e := newEnv(t, messenger.Caps{Edit: true})
	e.snapshot(t, notify.Notification{Key: "run:1"})
	e.drain()
	first := e.now
	for i := 0; i <= 10; i++ {
		e.now = first.Add(time.Duration(i) * time.Second)
		e.snapshot(t, progress(i))
		e.drain()
		if i < 10 && len(e.m.NotificationEdits) != 0 {
			t.Fatal("continuous stream should remain in quiet window")
		}
	}
	if len(e.m.NotificationEdits) != 1 || e.m.NotificationEdits[0].N.Heading != "progress-10" {
		t.Fatal("maximum delay was extended by later updates")
	}
}

func TestFinalSnapshotBypassesQuietWindow(t *testing.T) {
	e := newEnv(t, messenger.Caps{Edit: true})
	e.snapshot(t, notify.Notification{Key: "run:1"})
	e.drain()
	e.snapshot(t, progress(1))
	e.drain()
	e.now = e.now.Add(time.Second)
	final := progress(2)
	final.Final = true
	final.Heading = "finished"
	id := e.snapshot(t, final)
	e.drain()
	if len(e.m.NotificationEdits) != 1 || e.m.NotificationEdits[0].N.Heading != "finished" || e.status(t, id) != storage.DeliveryDelivered {
		t.Fatal("final status waited for debounce")
	}
}

func TestFirstSnapshotIsImmediateAndMergesBeforeSend(t *testing.T) {
	e := newEnv(t, messenger.Caps{Edit: true})
	for i := 0; i < 30; i++ {
		e.snapshot(t, progress(i))
	}
	e.drain()
	if len(e.m.SentList()) != 1 || len(e.m.NotificationEdits) != 0 || len(e.m.SentList()[0].N.State) != 30 {
		t.Fatal("initial snapshot was delayed or sent more than once")
	}
}

func TestInFlightSnapshotIsImmutableAndGetsOneSuccessor(t *testing.T) {
	e := newEnv(t, messenger.Caps{Edit: true})
	first := e.snapshot(t, progress(0))
	inflight, err := e.store.ClaimNext("telegram", e.now, nil)
	if err != nil || inflight == nil {
		t.Fatalf("claim: %+v %v", inflight, err)
	}
	for i := 1; i <= 30; i++ {
		e.snapshot(t, progress(i))
	}
	e.now = e.now.Add(2 * time.Second)
	e.drain()
	if len(e.m.NotificationEdits) != 0 || len(e.m.SentList()) != 0 {
		t.Fatal("successor overtook its in-flight predecessor")
	}
	var original Payload
	if err := json.Unmarshal(inflight.Payload, &original); err != nil || original.N.Heading != "progress-0" {
		t.Fatal("in-flight payload was overwritten")
	}
	if err := e.store.MarkDoneWithMessage(inflight.ID, &storage.Message{DestinationID: e.a.ID, Key: "run:1", MessageID: "remote-first", ChatID: e.a.ChatID, Format: "classic", State: []byte(`{"job-0":{"status":"done"}}`), CreatedAt: e.now, UpdatedAt: e.now}); err != nil {
		t.Fatal(err)
	}
	e.drain()
	if len(e.m.NotificationEdits) != 1 || e.m.NotificationEdits[0].Ref.ID != "remote-first" || len(e.m.NotificationEdits[0].N.State) != 31 || e.status(t, first) != storage.DeliveryDelivered {
		t.Fatal("successor lost state or remote reference")
	}
}

func TestFailedInFlightEditMergesItsSuccessor(t *testing.T) {
	e := newEnv(t, messenger.Caps{Edit: true})
	e.snapshot(t, notify.Notification{Key: "run:1"})
	e.drain()
	older := e.snapshot(t, progress(1))
	e.now = e.now.Add(2 * time.Second)
	inflight, err := e.store.ClaimNext("telegram", e.now, nil)
	if err != nil || inflight == nil {
		t.Fatalf("claim: %v", err)
	}
	latest := e.snapshot(t, progress(2))
	e.o.retry("telegram", inflight, errors.New("request failed"))
	if pending, _, _ := e.store.OutboxCounts(); pending != 1 {
		t.Fatalf("retry and successor left %d pending rows", pending)
	}
	e.now = e.now.Add(Delay(1))
	e.drain()
	if len(e.m.NotificationEdits) != 1 || e.m.NotificationEdits[0].N.Heading != "progress-2" || len(e.m.NotificationEdits[0].N.State) != 2 {
		t.Fatal("retry sent an obsolete snapshot")
	}
	for _, id := range []string{older, latest} {
		if e.status(t, id) != storage.DeliveryDelivered {
			t.Error("merged retry did not complete every linked delivery")
		}
	}
}

func TestFinalUpdateCannotShortenRetryAfter(t *testing.T) {
	e := newEnv(t, messenger.Caps{Edit: true})
	e.snapshot(t, notify.Notification{Key: "run:1"})
	e.drain()
	e.snapshot(t, progress(1))
	e.now = e.now.Add(2 * time.Second)
	e.m.NotificationEditErr = &messenger.RateLimited{RetryAfter: time.Minute}
	e.drain()
	floor := e.now.Add(time.Minute)
	final := progress(2)
	final.Final = true
	e.snapshot(t, final)
	e.m.NotificationEditErr = nil
	e.now = floor.Add(-time.Millisecond)
	e.drain()
	if len(e.m.NotificationEdits) != 1 {
		t.Fatal("new final update bypassed retry_after")
	}
	e.now = floor
	e.drain()
	if len(e.m.NotificationEdits) != 2 || e.m.NotificationEdits[1].N.Heading != "progress-2" {
		t.Fatal("latest final snapshot did not resume at retry deadline")
	}
}

func TestDebounceDoesNotBlockAnotherDestination(t *testing.T) {
	e := newEnv(t, messenger.Caps{Edit: true})
	e.snapshot(t, notify.Notification{Key: "run:1"})
	e.drain()
	e.snapshot(t, progress(1))
	e.snapshot(t, notify.Notification{Heading: "unkeyed"}, e.b)
	e.drain()
	if len(e.m.SentList()) != 2 || e.m.SentList()[1].Target.ChatID != e.b.ChatID || len(e.m.NotificationEdits) != 0 {
		t.Fatal("debounced destination blocked unrelated messages")
	}
}

func TestConcurrentSnapshotsKeepEveryStateEntry(t *testing.T) {
	e := newEnv(t, messenger.Caps{Edit: true})
	e.snapshot(t, notify.Notification{Key: "run:1"})
	e.drain()
	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			payload, err := json.Marshal(Payload{N: progress(i), Look: "classic"})
			if err != nil {
				t.Error(err)
				return
			}
			_, err = e.o.EnqueueDelivery(storage.Delivery{DeliveryID: fmt.Sprintf("concurrent-%d", i), Platform: "GitHub", ReceivedAt: e.now}, []storage.OutboxItem{{DestinationID: e.a.ID, Payload: payload, NextAttemptAt: e.now}})
			if err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	e.now = e.now.Add(2 * time.Second)
	e.drain()
	if len(e.m.NotificationEdits) != 1 || len(e.m.NotificationEdits[0].N.State) != 30 {
		t.Fatal("concurrent transaction lost an update")
	}
}

func TestPendingDebounceSurvivesDatabaseReopen(t *testing.T) {
	e := newEnv(t, messenger.Caps{Edit: true})
	e.snapshot(t, notify.Notification{Key: "run:1"})
	e.drain()
	first := e.now
	one := e.snapshot(t, progress(1))
	e.now = e.now.Add(time.Second)
	two := e.snapshot(t, progress(2))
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
	e.now = first.Add(3*time.Second - time.Millisecond)
	e.drain()
	if len(e.m.NotificationEdits) != 0 {
		t.Fatal("restart discarded the pending quiet window")
	}
	e.now = e.now.Add(time.Millisecond)
	e.drain()
	if len(e.m.NotificationEdits) != 1 || len(e.m.NotificationEdits[0].N.State) != 2 {
		t.Fatal("restart lost the latest pending snapshot")
	}
	for _, id := range []string{one, two} {
		if e.status(t, id) != storage.DeliveryDelivered {
			t.Fatal("restart lost delivery associations")
		}
	}
}

func TestUneditableAndUnkeyedUpdatesAreNotCoalesced(t *testing.T) {
	for _, scenario := range []string{"no capability", "disabled edits", "unkeyed"} {
		t.Run(scenario, func(t *testing.T) {
			e := newEnv(t, messenger.Caps{Edit: scenario != "no capability"})
			if scenario == "disabled edits" {
				e.o.SetEditMaxAge(0)
			}
			for i := 0; i < 3; i++ {
				n := progress(i)
				if scenario == "unkeyed" {
					n.Key = ""
				}
				e.snapshot(t, n)
			}
			e.drain()
			if len(e.m.SentList()) != 3 || len(e.m.NotificationEdits) != 0 {
				t.Fatal("ordinary sends were combined")
			}
		})
	}
}

func TestZeroDebounceStillMergesPendingEdits(t *testing.T) {
	e := newEnv(t, messenger.Caps{Edit: true})
	e.o.SetEditDebounce(0, 0)
	e.snapshot(t, notify.Notification{Key: "run:1"})
	e.drain()
	for i := 0; i < 3; i++ {
		e.snapshot(t, progress(i))
	}
	e.drain()
	if len(e.m.NotificationEdits) != 1 || len(e.m.NotificationEdits[0].N.State) != 3 {
		t.Fatal("zero debounce should merge without waiting")
	}
}

func TestDifferentMembershipScopesAreNotMerged(t *testing.T) {
	e := newEnv(t, messenger.Caps{Edit: true})
	e.snapshot(t, notify.Notification{Key: "run:1"})
	e.drain()
	for i := 0; i < 2; i++ {
		p := Payload{N: progress(i), Member: &MemberCheck{RepoID: 1, UserID: fmt.Sprint(i)}}
		payload, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		_, err = e.o.EnqueueDelivery(storage.Delivery{DeliveryID: fmt.Sprintf("private-%d", i), Platform: "GitHub", ReceivedAt: e.now}, []storage.OutboxItem{{DestinationID: e.a.ID, Payload: payload, NextAttemptAt: e.now}})
		if err != nil {
			t.Fatal(err)
		}
	}
	if pending, _, _ := e.store.OutboxCounts(); pending != 2 {
		t.Fatal("different private membership checks were combined")
	}
}
