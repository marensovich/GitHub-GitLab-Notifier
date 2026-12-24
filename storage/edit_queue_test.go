package storage

import (
	"sync"
	"testing"
	"time"
)

var testEditSchedule = EditSchedule{Debounce: 2 * time.Second, MaxDelay: 10 * time.Second, MaxAge: 7 * 24 * time.Hour,
	Merge: func(_, current []byte) ([]byte, error) { return current, nil },
}

func coalesced(t *testing.T, s *Store, id string, at time.Time, payload string, dests ...Destination) int64 {
	t.Helper()
	var items []OutboxItem
	for _, d := range dests {
		items = append(items, OutboxItem{DestinationID: d.ID, Payload: []byte(payload), NextAttemptAt: at, Update: &PendingUpdate{Key: "run:1"}})
	}
	row, err := s.EnqueueDeliveryWithEdits(Delivery{DeliveryID: id, Platform: "GitHub", ReceivedAt: at}, items, testEditSchedule)
	if err != nil {
		t.Fatal(err)
	}
	return row
}

func TestSharedDeliveriesCompleteFailAndRequeueTogether(t *testing.T) {
	s, a, b := outboxStore(t)
	coalesced(t, s, "first", t0, `{"n":1}`, a, b)
	second := coalesced(t, s, "second", t0, `{"n":2}`, a, b)
	one := claim(t, s, nil)
	two := claim(t, s, nil)
	if one == nil || two == nil || string(one.Payload) != `{"n":2}` {
		t.Fatal("snapshots did not merge per destination")
	}
	if err := s.MarkDone(one.ID); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"first", "second"} {
		if deliveryStatus(t, s, id) != DeliveryQueued {
			t.Fatal("delivery finished before all destinations")
		}
	}
	if err := s.MarkDead(two.ID, "refused"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"first", "second"} {
		if deliveryStatus(t, s, id) != DeliveryFailed {
			t.Fatal("shared failure missing from journal")
		}
	}
	if n, err := s.RequeueDead(second, time.Now(), nil); err != nil || n != 1 {
		t.Fatalf("requeue %d %v", n, err)
	}
	for _, id := range []string{"first", "second"} {
		if deliveryStatus(t, s, id) != DeliveryQueued {
			t.Fatal("shared retry missing from journal")
		}
	}
	it, err := s.ClaimNext("telegram", time.Now().Add(time.Second), nil)
	if err != nil || it == nil {
		t.Fatalf("retry claim %+v %v", it, err)
	}
	if err := s.MarkDone(it.ID); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"first", "second"} {
		if deliveryStatus(t, s, id) != DeliveryDelivered {
			t.Fatal("shared completion missing from journal")
		}
	}
}

func TestPruningOriginalDeliveryKeepsOtherLinks(t *testing.T) {
	s, a, _ := outboxStore(t)
	coalesced(t, s, "old", t0, `{"n":1}`, a)
	coalesced(t, s, "new", t0.Add(time.Second), `{"n":2}`, a)
	if n, err := s.PruneDeliveries(t0.Add(500 * time.Millisecond)); err != nil || n != 1 {
		t.Fatalf("prune %d %v", n, err)
	}
	it, err := s.ClaimNext("telegram", t0.Add(2*time.Second), nil)
	if err != nil || it == nil || it.DeliveryID != 0 {
		t.Fatalf("original delivery was not detached: %+v %v", it, err)
	}
	if err := s.MarkDone(it.ID); err != nil {
		t.Fatal(err)
	}
	if deliveryStatus(t, s, "new") != DeliveryDelivered {
		t.Fatal("pruning owner lost a newer delivery")
	}
}

func TestCoalescingAndJournalRollBackTogether(t *testing.T) {
	s, a, _ := outboxStore(t)
	coalesced(t, s, "old", t0, `{"n":1}`, a)
	_, err := s.EnqueueDeliveryWithEdits(Delivery{DeliveryID: "broken", Platform: "GitHub", ReceivedAt: t0}, []OutboxItem{
		{DestinationID: a.ID, Payload: []byte(`{"n":2}`), NextAttemptAt: t0, Update: &PendingUpdate{Key: "run:1"}},
		{DestinationID: 99999, Payload: []byte(`{}`), NextAttemptAt: t0},
	}, testEditSchedule)
	if err == nil {
		t.Fatal("invalid destination should fail transaction")
	}
	it := claim(t, s, nil)
	if it == nil || string(it.Payload) != `{"n":1}` {
		t.Fatal("failed transaction replaced an existing payload")
	}
	if list, err := s.RecentDeliveries(10); err != nil || len(list) != 1 {
		t.Fatalf("failed transaction left a journal entry: %+v %v", list, err)
	}
	var links int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM outbox_deliveries").Scan(&links); err != nil || links != 1 {
		t.Fatal("failed transaction left a shared delivery link")
	}
}

func TestMigrationFromV7PreservesQueueAndDeliveryLinks(t *testing.T) {
	path := openAtVersion(t, 7)
	db := rawDB(t, path)
	_, err := db.Exec(`INSERT INTO destinations(id,messenger,chat_id) VALUES(1,'telegram','-1');
		INSERT INTO deliveries(id,delivery_id,platform,received_at,status,http_status) VALUES(1,'legacy','GitHub',0,'queued',202);
		INSERT INTO outbox(delivery_id,destination_id,payload,next_attempt_at,created_at,last_error)
		VALUES(1,1,'{}',123,0,'rate limited')`)
	if err != nil {
		t.Fatal(err)
	}
	s := mustOpen(t, path)
	it := claim(t, s, nil)
	if it == nil || it.DeliveryID != 1 {
		t.Fatalf("legacy queue lost: %+v", it)
	}
	if err := s.MarkDone(it.ID); err != nil {
		t.Fatal(err)
	}
	if deliveryStatus(t, s, "legacy") != DeliveryDelivered {
		t.Fatal("legacy journal link was not migrated")
	}
}

func TestConcurrentWorkersClaimOnlyOneRowPerDestination(t *testing.T) {
	s, a, _ := outboxStore(t)
	enqueue(t, s, "one", a)
	enqueue(t, s, "two", a)
	var wg sync.WaitGroup
	claimed := make(chan *OutboxItem, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			it, err := s.ClaimNext("telegram", t0, nil)
			if err != nil {
				t.Error(err)
			}
			if it != nil {
				claimed <- it
			}
		}()
	}
	wg.Wait()
	close(claimed)
	if len(claimed) != 1 {
		t.Fatalf("claimed %d simultaneous rows for one destination", len(claimed))
	}
}
