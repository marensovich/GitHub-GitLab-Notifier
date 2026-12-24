package storage

import (
	"database/sql"
	"errors"
	"time"
)

// PendingUpdate groups snapshots only within the same destination, thread
// and security scope. Scope keeps private-DM membership checks separate.
type PendingUpdate struct {
	Key, Scope string
	Final      bool
	// Keep is how long an aggregate is stored after its latest event, when
	// that is longer than message references are kept.
	Keep time.Duration
}

// EditSchedule configures pending keyed snapshots. Merge combines domain
// payloads without making storage depend on the messenger notification type.
type EditSchedule struct {
	Now                        func() time.Time
	Debounce, MaxDelay, MaxAge time.Duration
	Merge                      func(previous, current []byte) ([]byte, error)
	// Reduce applies an event to its stored state; nil means Merge. They
	// differ in what is not history: Merge joins two snapshots of which
	// neither was sent, Reduce must keep such facts of the event alone.
	Reduce  func(state, event []byte) ([]byte, error)
	IsFinal func(payload []byte) (bool, error)
}

func enqueueItem(tx *sql.Tx, deliveryID int64, now time.Time, it OutboxItem, schedule EditSchedule) (int64, error) {
	update := it.Update
	if update == nil {
		update = &PendingUpdate{}
	}
	started, due := now.UnixMilli(), it.NextAttemptAt.UnixMilli()
	isEdit := false
	if update.Key != "" {
		if schedule.Merge == nil {
			return 0, errors.New("keyed queue update requires a payload merger")
		}
		var id, first, retry, oldDue int64
		var oldPayload string
		var oldFinal bool
		err := tx.QueryRow(`SELECT id, payload, is_edit, is_final, edit_started_at, retry_at, next_attempt_at
			FROM outbox WHERE destination_id = ? AND message_key = ? AND thread_id = ? AND edit_scope = ?
			AND state = 'pending' ORDER BY id DESC LIMIT 1`, it.DestinationID, update.Key, it.ThreadID, update.Scope).
			Scan(&id, &oldPayload, &isEdit, &oldFinal, &first, &retry, &oldDue)
		if err == nil {
			payload, err := schedule.Merge([]byte(oldPayload), it.Payload)
			if err != nil {
				return 0, err
			}
			final := oldFinal || update.Final
			if isEdit {
				due = editDue(now, time.UnixMilli(first), schedule, final).UnixMilli()
			} else {
				due = oldDue
			}
			if retry > due {
				due = retry
			}
			_, err = tx.Exec(`UPDATE outbox SET payload = ?, event_type = ?, is_final = ?, next_attempt_at = ? WHERE id = ?`,
				string(payload), it.EventType, final, due, id)
			return id, err
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return 0, err
		}
		// A successor to an in-flight send is an edit even before the first
		// reference is committed. It gets its own immutable queue row.
		err = tx.QueryRow(`SELECT EXISTS(
			SELECT 1 FROM messages m JOIN destinations d ON d.id = m.destination_id
			WHERE m.destination_id = ? AND m.message_key = ? AND m.chat_id = d.chat_id
			AND m.thread_id = ? AND m.created_at > ?)
			OR EXISTS(SELECT 1 FROM outbox WHERE destination_id = ? AND message_key = ?
			AND thread_id = ? AND edit_scope = ? AND state = 'sending')`,
			it.DestinationID, update.Key, it.ThreadID, now.Add(-schedule.MaxAge).UnixMilli(),
			it.DestinationID, update.Key, it.ThreadID, update.Scope).Scan(&isEdit)
		if err != nil {
			return 0, err
		}
		if isEdit {
			due = editDue(now, now, schedule, update.Final).UnixMilli()
		}
	}
	res, err := tx.Exec(`INSERT INTO outbox(delivery_id,destination_id,thread_id,event_type,payload,
		next_attempt_at,created_at,message_key,edit_scope,is_edit,is_final,edit_started_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, deliveryID, it.DestinationID, it.ThreadID, it.EventType, string(it.Payload),
		due, now.UnixMilli(), update.Key, update.Scope, isEdit, update.Final, started)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func editDue(now, first time.Time, schedule EditSchedule, final bool) time.Time {
	if final || schedule.Debounce == 0 {
		return now
	}
	due, latest := now.Add(schedule.Debounce), first.Add(schedule.MaxDelay)
	if due.After(latest) {
		due = latest
	}
	return due
}

func mergeRetrySuccessors(tx *sql.Tx, id int64, next time.Time, schedule EditSchedule) error {
	var key, scope, thread, payload string
	var dest, first int64
	var isEdit, final bool
	err := tx.QueryRow(`SELECT message_key, edit_scope, thread_id, payload, destination_id,
		edit_started_at, is_edit, is_final FROM outbox WHERE id=?`, id).
		Scan(&key, &scope, &thread, &payload, &dest, &first, &isEdit, &final)
	if err != nil {
		return err
	}
	if key == "" {
		return nil
	}
	rows, err := tx.Query(`SELECT id, payload, event_type, is_final, next_attempt_at, retry_at
		FROM outbox WHERE destination_id=? AND message_key=? AND edit_scope=? AND thread_id=?
		AND id>? AND state='pending' ORDER BY id`, dest, key, scope, thread, id)
	if err != nil {
		return err
	}
	type successor struct {
		id, due, retry int64
		payload, event string
		final          bool
	}
	var pending []successor
	for rows.Next() {
		var p successor
		if err := rows.Scan(&p.id, &p.payload, &p.event, &p.final, &p.due, &p.retry); err != nil {
			rows.Close()
			return err
		}
		pending = append(pending, p)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	floor := next.UnixMilli()
	for _, p := range pending {
		merged, err := schedule.Merge([]byte(payload), []byte(p.payload))
		if err != nil {
			return err
		}
		payload = string(merged)
		final = final || p.final
		if p.retry > floor {
			floor = p.retry
		}
		due := floor
		if isEdit && !final {
			candidate := p.due
			if cap := time.UnixMilli(first).Add(schedule.MaxDelay).UnixMilli(); candidate > cap {
				candidate = cap
			}
			if candidate > due {
				due = candidate
			}
		}
		if _, err := tx.Exec(`UPDATE outbox SET payload=?, event_type=?, is_final=?, next_attempt_at=?, retry_at=? WHERE id=?`,
			payload, p.event, final, due, floor, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO outbox_deliveries(outbox_id,delivery_id)
			SELECT ?,delivery_id FROM outbox_deliveries WHERE outbox_id=?`, id, p.id); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM outbox WHERE id=?", p.id); err != nil {
			return err
		}
	}
	return nil
}

func refreshLinkedDeliveries(tx *sql.Tx, outboxID int64) error {
	rows, err := tx.Query("SELECT delivery_id FROM outbox_deliveries WHERE outbox_id = ?", outboxID)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, id := range ids {
		if err := refreshDelivery(tx, id); err != nil {
			return err
		}
	}
	return nil
}

// NextOutboxDue is the due time of the next unblocked destination head.
// Workers use it to honor debounce deadlines between their normal polls.
func (s *Store) NextOutboxDue(messenger string) (time.Time, error) {
	var next sql.NullInt64
	err := s.db.QueryRow(`SELECT MIN(o.next_attempt_at) FROM outbox o JOIN destinations d ON d.id=o.destination_id
		WHERE o.state='pending' AND d.messenger=? AND NOT EXISTS(SELECT 1 FROM outbox x
		WHERE x.destination_id=o.destination_id AND (x.state='sending' OR (x.state='pending' AND x.id<o.id)))`, messenger).Scan(&next)
	if err != nil || !next.Valid {
		return time.Time{}, err
	}
	return time.UnixMilli(next.Int64), nil
}
