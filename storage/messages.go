package storage

import (
	"database/sql"
	"errors"
	"time"
)

// Message is the latest sent notification of an event in one destination.
// CreatedAt is the age of the remote message, not the age of its last edit.
type Message struct {
	DestinationID                            int64
	Key, MessageID, ChatID, ThreadID, Format string
	State                                    []byte
	CreatedAt, UpdatedAt                     time.Time
}

// MessageFor returns nil when the event has not been sent to this destination.
func (s *Store) MessageFor(destID int64, key string) (*Message, error) {
	var m Message
	var state string
	var created, updated int64
	err := s.db.QueryRow(`SELECT destination_id, message_key, message_id, chat_id, thread_id, format,
		state_json, created_at, updated_at FROM messages WHERE destination_id = ? AND message_key = ?`, destID, key).
		Scan(&m.DestinationID, &m.Key, &m.MessageID, &m.ChatID, &m.ThreadID, &m.Format, &state, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	m.State = []byte(state)
	m.CreatedAt, m.UpdatedAt = time.UnixMilli(created).UTC(), time.UnixMilli(updated).UTC()
	return &m, nil
}

func saveMessage(tx *sql.Tx, m *Message) error {
	state := m.State
	if len(state) == 0 {
		state = []byte("{}")
	}
	_, err := tx.Exec(`INSERT INTO messages
		(destination_id, message_key, message_id, chat_id, thread_id, format, state_json, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(destination_id, message_key) DO UPDATE SET
		message_id=excluded.message_id, chat_id=excluded.chat_id, thread_id=excluded.thread_id,
		format=excluded.format, state_json=excluded.state_json, created_at=excluded.created_at, updated_at=excluded.updated_at`,
		m.DestinationID, m.Key, m.MessageID, m.ChatID, m.ThreadID, m.Format, string(state), m.CreatedAt.UnixMilli(), m.UpdatedAt.UnixMilli())
	return err
}

// MarkDoneWithMessage commits the reference and the queue/delivery status in
// one transaction. A database error must not leave the item marked delivered
// without the reference needed by its next update.
func (s *Store) MarkDoneWithMessage(id int64, m *Message) error {
	return s.finishWithMessage(id, OutboxDone, "", m)
}

// PruneMessages removes references whose event has not changed since before,
// and event states of the same age unless they are kept longer than now.
func (s *Store) PruneMessages(before, now time.Time) (int64, error) {
	// Pending/in-flight snapshots keep their canonical state until delivered.
	if _, err := s.db.Exec(`DELETE FROM notification_states WHERE updated_at < ? AND keep_until < ? AND NOT EXISTS
		(SELECT 1 FROM outbox o WHERE o.destination_id=notification_states.destination_id
		AND o.state IN ('pending','sending'))`, before.UnixMilli(), now.UnixMilli()); err != nil {
		return 0, err
	}
	res, err := s.db.Exec("DELETE FROM messages WHERE updated_at < ?", before.UnixMilli())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// LatestMessageUpdate is the latest successful keyed send/edit in a chat.
// It lets edit rate limits survive a process restart and apply across keys.
func (s *Store) LatestMessageUpdate(destID int64) (time.Time, error) {
	var updated sql.NullInt64
	err := s.db.QueryRow("SELECT MAX(updated_at) FROM messages WHERE destination_id=?", destID).Scan(&updated)
	if err != nil || !updated.Valid {
		return time.Time{}, err
	}
	return time.UnixMilli(updated.Int64), nil
}
