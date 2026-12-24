package outbox

import (
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/liveci"
	"GitHub-GitLab-Notifier/internal/messenger"
	"GitHub-GitLab-Notifier/internal/notify"
	"GitHub-GitLab-Notifier/storage"
)

func ciNotice(id string, status string, jobs map[string]liveci.Job) notify.Notification {
	return liveci.Render(i18n.EN, id, liveci.State{Run: liveci.Run{Repo: "a/b", RepoURL: "https://github.com/a/b", Name: "CI", Status: status}, Jobs: jobs})
}

func TestCIStateSurvivesFailedFirstSendRestartAndDisabledEditing(t *testing.T) {
	e := newEnv(t, messenger.Caps{Edit: true})
	e.o.SetEditMaxAge(0)
	e.m.Fail(func(int, messenger.Target) error { return messenger.ErrRejected })
	e.snapshot(t, ciNotice("ci:1", "completed", map[string]liveci.Job{"1": {ID: 1, Name: "test", Status: "completed", Conclusion: "failure"}}))
	e.drain() // No message reference exists after this permanent failure.
	if m, _ := e.store.MessageFor(e.a.ID, "ci:1"); m != nil {
		t.Fatal("unexpected remote reference")
	}
	if err := e.store.Close(); err != nil {
		t.Fatal(err)
	}
	var err error
	e.store, err = storage.Open(e.path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.store.Close() })
	e.o = New(e.store, map[string]messenger.Messenger{"telegram": e.m}, nil, func() time.Time { return e.now })
	e.o.SetEditMaxAge(0)
	e.m.Fail(nil)
	// This late queued event must retain the terminal run and both job results.
	e.snapshot(t, ciNotice("ci:1", "requested", map[string]liveci.Job{"2": {ID: 2, Name: "deploy", Status: "completed", Conclusion: "skipped"}}))
	e.drain()
	sent := e.m.SentList()
	if len(sent) != 1 {
		t.Fatalf("sends=%d", len(sent))
	}
	s, err := liveci.Read(sent[0].N)
	if err != nil || !sent[0].N.Final || len(s.Jobs) != 2 || s.Jobs["1"].Conclusion != "failure" {
		t.Fatalf("lost durable state: %+v %v", s, err)
	}
	// Attempt 2 is a separate aggregate and a separate remote message.
	e.snapshot(t, ciNotice("ci:2", "requested", nil))
	e.drain()
	sent = e.m.SentList()
	s, err = liveci.Read(sent[1].N)
	if err != nil || sent[1].N.Final || len(s.Jobs) != 0 {
		t.Fatal("rerun inherited attempt 1")
	}
}

func TestCIStateRollsBackWithQueueAndJournal(t *testing.T) {
	e := newEnv(t, messenger.Caps{Edit: true})
	n := ciNotice("ci:1", "requested", map[string]liveci.Job{"1": {ID: 1, Status: "completed"}})
	payload, _ := json.Marshal(Payload{Lang: i18n.EN, N: n})
	_, err := e.o.EnqueueDelivery(storage.Delivery{DeliveryID: "rollback", Platform: "GitHub", ReceivedAt: e.now}, []storage.OutboxItem{
		{DestinationID: e.a.ID, Payload: payload, NextAttemptAt: e.now},
		{DestinationID: -123, Payload: payload, NextAttemptAt: e.now},
	})
	if err == nil {
		t.Fatal("invalid destination should roll back")
	}
	e.snapshot(t, ciNotice("ci:1", "in_progress", map[string]liveci.Job{"2": {ID: 2, Status: "in_progress"}}))
	e.drain()
	s, err := liveci.Read(e.m.SentList()[0].N)
	if err != nil || len(s.Jobs) != 1 || s.Jobs["2"].ID != 2 {
		t.Fatalf("uncommitted job leaked: %+v %v", s, err)
	}
}

func TestCIStateIsolatedByDestinationAndPrivateScope(t *testing.T) {
	e := newEnv(t, messenger.Caps{Edit: true})
	for i, member := range []*MemberCheck{nil, {RepoID: 123, UserID: "9"}} {
		n := ciNotice("ci:1", "requested", map[string]liveci.Job{string(rune('1' + i)): {ID: int64(i + 1), Name: "test", Status: "queued"}})
		payload, _ := json.Marshal(Payload{Lang: i18n.EN, N: n, Member: member})
		_, err := e.o.EnqueueDelivery(storage.Delivery{DeliveryID: string(rune('a' + i)), Platform: "GitHub", ReceivedAt: e.now}, []storage.OutboxItem{{DestinationID: e.a.ID, Payload: payload, NextAttemptAt: e.now}})
		if err != nil {
			t.Fatal(err)
		}
	}
	// Claim directly to inspect scopes without invoking private membership checks.
	for i := 0; i < 2; i++ {
		it, err := e.store.ClaimNext("telegram", e.now, nil)
		if err != nil || it == nil {
			t.Fatalf("claim %v %v", it, err)
		}
		var p Payload
		if err := json.Unmarshal(it.Payload, &p); err != nil {
			t.Fatal(err)
		}
		s, err := liveci.Read(p.N)
		if err != nil || len(s.Jobs) != 1 {
			t.Fatalf("scope mixed jobs: %+v %v", s, err)
		}
		if err := e.store.MarkDone(it.ID); err != nil {
			t.Fatal(err)
		}
	}
	e.snapshot(t, ciNotice("ci:1", "requested", nil), e.b)
	e.drain()
	s, _ := liveci.Read(e.m.SentList()[0].N)
	if len(s.Jobs) != 0 {
		t.Fatal("destination mixed jobs")
	}
}

func TestConcurrentCIJobsAccumulateAtomically(t *testing.T) {
	e := newEnv(t, messenger.Caps{Edit: true})
	var wg sync.WaitGroup
	for i := 1; i <= 30; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			n := ciNotice("ci:1", "", map[string]liveci.Job{fmt.Sprint(i): {ID: int64(i), Name: fmt.Sprint(i), Status: "completed", Conclusion: "success"}})
			payload, err := json.Marshal(Payload{Lang: i18n.EN, N: n})
			if err != nil {
				t.Error(err)
				return
			}
			_, err = e.o.EnqueueDelivery(storage.Delivery{DeliveryID: fmt.Sprint(i), Platform: "GitHub", ReceivedAt: e.now}, []storage.OutboxItem{{DestinationID: e.a.ID, Payload: payload, NextAttemptAt: e.now}})
			if err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	e.drain()
	sent := e.m.SentList()
	if len(sent) != 1 {
		t.Fatalf("sends=%d", len(sent))
	}
	s, err := liveci.Read(sent[0].N)
	if err != nil || len(s.Jobs) != 30 || sent[0].N.Final {
		t.Fatalf("lost jobs or prematurely finalized: jobs=%d final=%v err=%v", len(s.Jobs), sent[0].N.Final, err)
	}
}

func TestRedeliveredCIShowsCurrentState(t *testing.T) {
	e := newEnv(t, editCaps)
	e.m.Fail(func(call int, _ messenger.Target) error {
		if call == 1 {
			return messenger.ErrRejected
		}
		return nil
	})
	first := e.snapshot(t, ciNotice("1", "in_progress", nil), e.a)
	e.drain()
	e.pass(time.Minute)
	e.snapshot(t, ciNotice("1", "completed", nil), e.a)
	e.drain()
	e.counts(t, 1, 0)
	e.pass(time.Minute)
	e.redeliver(t, first)
	e.counts(t, 1, 1)
	if s, err := liveci.Read(e.m.NotificationEdits[0].N); err != nil || s.Run.Status != "completed" {
		t.Errorf("edited back to %+v %v", s.Run, err)
	}
}
