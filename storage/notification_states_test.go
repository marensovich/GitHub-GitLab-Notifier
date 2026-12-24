package storage

import (
	"testing"
	"time"
)

func TestV8UpgradeKeepsMessageQueueAndCreatesAggregateStore(t *testing.T) {
	path := openAtVersion(t, 8)
	db := rawDB(t, path)
	_, err := db.Exec(`INSERT INTO destinations(id,messenger,chat_id) VALUES(1,'telegram','-1');
		INSERT INTO deliveries(id,delivery_id,platform,received_at,status,http_status) VALUES(1,'v8','GitHub',0,'queued',202);
		INSERT INTO outbox(delivery_id,destination_id,payload,next_attempt_at,created_at) VALUES(1,1,'{}',0,0);
		INSERT INTO outbox_deliveries(outbox_id,delivery_id) VALUES(1,1);
		INSERT INTO messages(destination_id,message_key,message_id,chat_id,thread_id,format,state_json,created_at,updated_at)
		VALUES(1,'ci:1','42','-1','','classic','{}',0,0)`)
	if err != nil {
		t.Fatal(err)
	}
	s := mustOpen(t, path)
	if ref, err := s.MessageFor(1, "ci:1"); err != nil || ref == nil || ref.MessageID != "42" {
		t.Fatalf("lost v8 reference: %+v %v", ref, err)
	}
	it := claim(t, s, nil)
	if it == nil {
		t.Fatal("lost v8 queue")
	}
	if err := s.MarkDone(it.ID); err != nil {
		t.Fatal(err)
	}
	if deliveryStatus(t, s, "v8") != DeliveryDelivered {
		t.Fatal("lost v8 delivery link")
	}
	if _, err := s.db.Exec(`INSERT INTO notification_states VALUES(1,'ci:1','null','{}',0,0)`); err != nil {
		t.Fatal(err)
	}
}

func TestAggregatePruningRetainsPendingAndCascadesDestination(t *testing.T) {
	s, a, b := outboxStore(t)
	for _, dest := range []Destination{a, b} {
		if _, err := s.db.Exec(`INSERT INTO notification_states VALUES(?,'ci:1','null','{}',0,0)`, dest.ID); err != nil {
			t.Fatal(err)
		}
	}
	enqueue(t, s, "pending", a)
	if _, err := s.PruneMessages(t0, t0); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM notification_states").Scan(&count); err != nil || count != 1 {
		t.Fatalf("pruning count=%d %v", count, err)
	}
	if _, err := s.db.Exec("DELETE FROM destinations WHERE id=?", a.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("SELECT COUNT(*) FROM notification_states").Scan(&count); err != nil || count != 0 {
		t.Fatal("aggregate left after destination removal")
	}
}

func aggregated(keep time.Duration) OutboxItem {
	return OutboxItem{Payload: []byte(`new`), NextAttemptAt: t0, Aggregate: &PendingUpdate{Key: "pr:1", Scope: "null", Keep: keep}}
}

func enqueueState(t *testing.T, s *Store, id string, dest int64, it OutboxItem, schedule EditSchedule) {
	t.Helper()
	it.DestinationID = dest
	if _, err := s.EnqueueDeliveryWithEdits(Delivery{DeliveryID: id, Platform: "GitHub", ReceivedAt: t0, HTTPStatus: 202}, []OutboxItem{it}, schedule); err != nil {
		t.Fatal(err)
	}
}

func TestReduceIsUsedForState(t *testing.T) {
	s, a, _ := outboxStore(t)
	schedule := EditSchedule{
		Now:    func() time.Time { return t0 },
		Merge:  func(_, _ []byte) ([]byte, error) { return []byte("merged"), nil },
		Reduce: func(_, _ []byte) ([]byte, error) { return []byte("reduced"), nil },
	}
	enqueueState(t, s, "1", a.ID, aggregated(0), schedule)
	enqueueState(t, s, "2", a.ID, aggregated(0), schedule)
	var state string
	if err := s.db.QueryRow("SELECT payload FROM notification_states").Scan(&state); err != nil || state != "reduced" {
		t.Errorf("state %q %v", state, err)
	}
}

func TestKeepOutlivesPrune(t *testing.T) {
	s, a, b := outboxStore(t)
	schedule := EditSchedule{Now: func() time.Time { return t0 }, Merge: func(_, current []byte) ([]byte, error) { return current, nil }}
	const day = 24 * time.Hour
	enqueueState(t, s, "1", a.ID, aggregated(90*day), schedule)
	enqueueState(t, s, "2", b.ID, aggregated(0), schedule)
	if _, err := s.db.Exec("UPDATE outbox SET state='done'"); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		days time.Duration
		want int
	}{{6, 2}, {8, 1}, {89, 1}, {91, 0}} {
		now := t0.Add(step.days * day)
		if _, err := s.PruneMessages(now.Add(-7*day), now); err != nil {
			t.Fatal(err)
		}
		var count int
		if err := s.db.QueryRow("SELECT COUNT(*) FROM notification_states").Scan(&count); err != nil || count != step.want {
			t.Errorf("day %d: %d states %v, want %d", step.days, count, err, step.want)
		}
	}
}

// A conditional row sees the change made by the aggregate before it and
// leaves no trace when it is refused.
func TestConditionalRow(t *testing.T) {
	s, a, _ := outboxStore(t)
	schedule := EditSchedule{
		Now:   func() time.Time { return t0 },
		Merge: func(old, latest []byte) ([]byte, error) { return []byte(string(old) + "+" + string(latest)), nil },
	}
	var seen []string
	queue := func(id string, ok bool) int {
		t.Helper()
		state := aggregated(0)
		state.DestinationID = a.ID
		reply := OutboxItem{DestinationID: a.ID, Payload: []byte("reply"), NextAttemptAt: t0, If: func(before, after []byte) (bool, error) {
			seen = append(seen, string(before)+">"+string(after))
			return ok, nil
		}}
		if _, err := s.EnqueueDeliveryWithEdits(Delivery{DeliveryID: id, Platform: "GitLab", ReceivedAt: t0}, []OutboxItem{state, reply}, schedule); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := s.db.QueryRow("SELECT COUNT(*) FROM outbox WHERE payload = 'reply'").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := queue("1", false); n != 0 {
		t.Errorf("refused row queued %d times", n)
	}
	if n := queue("2", true); n != 1 {
		t.Errorf("accepted row queued %d times", n)
	}
	if len(seen) != 2 || seen[0] != ">new" || seen[1] != "new>new+new" {
		t.Errorf("conditions saw %q", seen)
	}
	alone := OutboxItem{DestinationID: a.ID, Payload: []byte("x"), NextAttemptAt: t0, If: func(_, _ []byte) (bool, error) { return true, nil }}
	if _, err := s.EnqueueDelivery(Delivery{DeliveryID: "3", Platform: "GitLab", ReceivedAt: t0}, []OutboxItem{alone}); err == nil {
		t.Error("condition without an aggregate accepted")
	}
}
