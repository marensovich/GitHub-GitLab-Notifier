package storage

import (
	"testing"
	"time"
)

func TestMessageCompletionIsAtomic(t *testing.T) {
	s, a, _ := outboxStore(t)
	enqueue(t, s, "d1", a)
	it := claim(t, s, nil)
	m := &Message{DestinationID: a.ID, Key: "run:1", MessageID: "42", ChatID: a.ChatID, State: []byte(`{"job":1}`), CreatedAt: t0, UpdatedAt: t0}
	// A failure after the reference insert must roll it back with the queue.
	_, err := s.db.Exec(`CREATE TRIGGER fail_completion BEFORE UPDATE ON outbox BEGIN SELECT RAISE(FAIL, 'test failure'); END`)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.MarkDoneWithMessage(it.ID, m); err == nil {
		t.Fatal("completion should fail")
	}
	if ref, err := s.MessageFor(a.ID, m.Key); err != nil || ref != nil {
		t.Fatalf("reference escaped failed transaction: %+v %v", ref, err)
	}
	if pending, _, _ := s.OutboxCounts(); pending != 1 {
		t.Fatal("failed transaction marked queue item done")
	}
	if _, err := s.db.Exec("DROP TRIGGER fail_completion"); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkDoneWithMessage(it.ID, m); err != nil {
		t.Fatal(err)
	}
	ref, err := s.MessageFor(a.ID, m.Key)
	if err != nil || ref == nil || ref.MessageID != "42" || string(ref.State) != `{"job":1}` {
		t.Fatalf("stored reference: %+v %v", ref, err)
	}
	if pending, _, _ := s.OutboxCounts(); pending != 0 {
		t.Fatal("completed message left pending")
	}
	if _, err := s.db.Exec("DELETE FROM destinations WHERE id = ?", a.ID); err != nil {
		t.Fatal(err)
	}
	if ref, err := s.MessageFor(a.ID, m.Key); err != nil || ref != nil {
		t.Fatal("destination deletion left a message reference")
	}
}

func TestMessageReferencesArePrunedByLastUpdate(t *testing.T) {
	s, a, _ := outboxStore(t)
	for i, updated := range []time.Time{t0, t0.Add(24 * time.Hour)} {
		enqueue(t, s, string(rune('a'+i)), a)
		it := claim(t, s, nil)
		if err := s.MarkDoneWithMessage(it.ID, &Message{DestinationID: a.ID, Key: string(rune('a' + i)), MessageID: "42", ChatID: a.ChatID, CreatedAt: t0, UpdatedAt: updated}); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := s.PruneMessages(t0.Add(time.Hour), t0.Add(time.Hour)); err != nil || n != 1 {
		t.Fatalf("pruned %d: %v", n, err)
	}
	if m, _ := s.MessageFor(a.ID, "b"); m == nil {
		t.Error("recently updated reference removed")
	}
}

func TestMigrationFromV6PreservesPendingOutbox(t *testing.T) {
	path := openAtVersion(t, 6)
	db := rawDB(t, path)
	if _, err := db.Exec(`INSERT INTO destinations(id,messenger,chat_id) VALUES(1,'telegram','-1');
		INSERT INTO outbox(destination_id,payload,next_attempt_at,created_at)
		VALUES(1,'{"Lang":"en","N":{"Heading":"queued before upgrade"}}',0,0)`); err != nil {
		t.Fatal(err)
	}
	s := mustOpen(t, path)
	if version, err := s.SchemaVersion(); err != nil || version < 7 {
		t.Fatalf("version=%d err=%v", version, err)
	}
	it := claim(t, s, nil)
	if it == nil || string(it.Payload) != `{"Lang":"en","N":{"Heading":"queued before upgrade"}}` {
		t.Fatalf("migration lost legacy queue: %+v", it)
	}
	if m, err := s.MessageFor(1, "run:1"); err != nil || m != nil {
		t.Fatalf("new messages table: %+v %v", m, err)
	}
}
