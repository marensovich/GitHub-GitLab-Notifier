package storage

import (
	"database/sql"
	"errors"
	"time"
)

// Outbox row states.
const (
	OutboxPending = "pending"
	OutboxSending = "sending"
	OutboxDone    = "done"
	OutboxDead    = "dead"
)

// How long finished rows are kept.
const (
	keepDone = 7 * 24 * time.Hour
	keepDead = 30 * 24 * time.Hour
)

// OutboxItem is one message waiting to be sent to one destination.
type OutboxItem struct {
	ID, DeliveryID, DestinationID int64
	ThreadID, EventType           string
	Payload                       []byte
	Attempts                      int
	NextAttemptAt                 time.Time
	LastError, State              string
	// Update is supplied only for keyed notifications an adapter can edit.
	Update *PendingUpdate
	// Aggregate requests durable domain reduction independently of editing.
	Aggregate *PendingUpdate
	// If decides whether the row is queued at all, from the payloads of the
	// latest aggregate queued before it for the destination in this delivery:
	// its stored state before the event (nil for none) and after it.
	If func(before, after []byte) (bool, error)
}

const outboxColumns = "id, COALESCE(delivery_id, 0), destination_id, thread_id, event_type, payload, attempts, next_attempt_at, last_error, state"

func scanOutbox(row interface{ Scan(...any) error }) (*OutboxItem, error) {
	var it OutboxItem
	var payload string
	var next int64
	err := row.Scan(&it.ID, &it.DeliveryID, &it.DestinationID, &it.ThreadID, &it.EventType, &payload,
		&it.Attempts, &next, &it.LastError, &it.State)
	if err != nil {
		return nil, err
	}
	it.Payload = []byte(payload)
	it.NextAttemptAt = time.UnixMilli(next).UTC()
	return &it, nil
}

// EnqueueDelivery logs a webhook as queued and stores its messages, in one
// transaction. It returns the row ID of the delivery.
func (s *Store) EnqueueDelivery(d Delivery, items []OutboxItem) (int64, error) {
	return s.EnqueueDeliveryWithEdits(d, items, EditSchedule{})
}

// EnqueueDeliveryWithEdits atomically logs the delivery and coalesces eligible
// pending snapshots. Rows already claimed by a worker are never changed.
func (s *Store) EnqueueDeliveryWithEdits(d Delivery, items []OutboxItem, schedule EditSchedule) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	now := d.ReceivedAt
	if schedule.Now != nil {
		now = schedule.Now()
	}
	res, err := tx.Exec(`INSERT INTO deliveries (delivery_id, platform, event, repo_url, received_at, status, http_status, error, duration_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.DeliveryID, d.Platform, d.Event, d.RepoURL, d.ReceivedAt.UnixMilli(), DeliveryQueued, d.HTTPStatus, d.Error, d.Duration.Milliseconds())
	if err != nil {
		return 0, err
	}
	rowID, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	type change struct{ before, after []byte }
	changes := map[int64]change{} // by destination
	for _, it := range items {
		if it.If != nil {
			c, ok := changes[it.DestinationID]
			if !ok {
				return 0, errors.New("conditional row without an aggregate before it")
			}
			if ok, err := it.If(c.before, c.after); err != nil {
				return 0, err
			} else if !ok {
				continue
			}
		}
		var before []byte
		it, before, err = aggregateItem(tx, it, now, schedule)
		if err != nil {
			return 0, err
		}
		if it.Aggregate != nil {
			changes[it.DestinationID] = change{before, it.Payload}
		}
		id, err := enqueueItem(tx, rowID, now, it, schedule)
		if err != nil {
			return 0, err
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO outbox_deliveries(outbox_id, delivery_id) VALUES (?, ?)`, id, rowID); err != nil {
			return 0, err
		}
	}
	return rowID, tx.Commit()
}

// ClaimNext marks the next row of a messenger as sending and returns it, or
// nil when nothing is due. It keeps each destination in order: only the
// oldest pending row of a destination may go, and only while no other row
// of it is being sent. Destinations in busy are skipped.
func (s *Store) ClaimNext(messenger string, now time.Time, busy map[int64]bool) (*OutboxItem, error) {
	rows, err := s.db.Query(`SELECT o.id, o.destination_id FROM outbox o
		JOIN destinations d ON d.id = o.destination_id
		WHERE o.state = 'pending' AND d.messenger = ? AND o.next_attempt_at <= ?
		AND NOT EXISTS (SELECT 1 FROM outbox x WHERE x.destination_id = o.destination_id
			AND (x.state = 'sending' OR (x.state = 'pending' AND x.id < o.id)))
		ORDER BY o.id`, messenger, now.UnixMilli())
	if err != nil {
		return nil, err
	}
	var candidates []int64
	for rows.Next() {
		var id, dest int64
		if err := rows.Scan(&id, &dest); err != nil {
			rows.Close()
			return nil, err
		}
		if !busy[dest] {
			candidates = append(candidates, id)
		}
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for _, id := range candidates {
		// The state check makes the claim safe against another worker.
		it, err := scanOutbox(s.db.QueryRow(`UPDATE outbox SET state = 'sending'
			WHERE id = ? AND state = 'pending' AND next_attempt_at <= ?
			AND NOT EXISTS (SELECT 1 FROM outbox x WHERE x.destination_id = outbox.destination_id
				AND (x.state = 'sending' OR (x.state = 'pending' AND x.id < outbox.id)))
			RETURNING `+outboxColumns, id, now.UnixMilli()))
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		return it, err
	}
	return nil, nil
}

// MarkDone records a sent row.
func (s *Store) MarkDone(id int64) error {
	return s.finish(id, OutboxDone, "")
}

// MarkDead gives up on a row.
func (s *Store) MarkDead(id int64, errText string) error {
	return s.finish(id, OutboxDead, errText)
}

func (s *Store) finish(id int64, state, errText string) error {
	return s.finishWithMessage(id, state, errText, nil)
}

func (s *Store) finishWithMessage(id int64, state, errText string, message *Message) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if message != nil {
		if err := saveMessage(tx, message); err != nil {
			return err
		}
	}
	var finished int64
	err = tx.QueryRow(`UPDATE outbox SET state = ?, last_error = CASE WHEN ? != '' THEN ? ELSE last_error END, finished_at = ?
		WHERE id = ? RETURNING id`, state, errText, errText, time.Now().UnixMilli(), id).Scan(&finished)
	if err != nil {
		return err
	}
	if err := refreshLinkedDeliveries(tx, id); err != nil {
		return err
	}
	return tx.Commit()
}

// refreshDelivery sets the status of a queued delivery from its rows:
// delivered when all are done, failed when some are dead and none waits.
func refreshDelivery(tx *sql.Tx, deliveryRowID int64) error {
	var waiting, dead int
	var lastErr string
	err := tx.QueryRow(`SELECT
		COALESCE(SUM(state IN ('pending', 'sending')), 0),
		COALESCE(SUM(state = 'dead'), 0),
		COALESCE((SELECT o.last_error FROM outbox o JOIN outbox_deliveries l ON l.outbox_id = o.id
			WHERE l.delivery_id = ? AND o.state = 'dead' ORDER BY o.id DESC LIMIT 1), '')
		FROM outbox o JOIN outbox_deliveries l ON l.outbox_id = o.id WHERE l.delivery_id = ?`, deliveryRowID, deliveryRowID).Scan(&waiting, &dead, &lastErr)
	if err != nil {
		return err
	}
	status, errText := DeliveryDelivered, ""
	if waiting > 0 {
		status = DeliveryQueued
	} else if dead > 0 {
		status, errText = DeliveryFailed, lastErr
	}
	_, err = tx.Exec("UPDATE deliveries SET status = ?, error = ? WHERE id = ?", status, errText, deliveryRowID)
	return err
}

// MarkRetry puts a row back to wait until next, with its attempt count.
func (s *Store) MarkRetry(id int64, attempts int, next time.Time, errText string) error {
	return s.MarkRetryWithEdits(id, attempts, next, errText, EditSchedule{})
}

// MarkRetryWithEdits combines a failed in-flight snapshot with pending updates
// that arrived while its remote request was running, preserving the retry floor.
func (s *Store) MarkRetryWithEdits(id int64, attempts int, next time.Time, errText string, schedule EditSchedule) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`UPDATE outbox SET state = 'pending', attempts = ?, next_attempt_at = ?, retry_at = ?, last_error = ?
		WHERE id = ?`, attempts, next.UnixMilli(), next.UnixMilli(), errText, id)
	if err != nil {
		return err
	}
	if schedule.Merge != nil {
		if err := mergeRetrySuccessors(tx, id, next, schedule); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ClearOutboxThread makes a row go to the main chat from now on.
func (s *Store) ClearOutboxThread(id int64) error { return s.SetOutboxThread(id, "") }

// SetOutboxThread changes the thread a row goes to.
func (s *Store) SetOutboxThread(id int64, threadID string) error {
	_, err := s.db.Exec("UPDATE outbox SET thread_id = ? WHERE id = ?", threadID, id)
	return err
}

// ResetSending returns rows left sending by a stopped process to pending.
func (s *Store) ResetSending() (int64, error) {
	res, err := s.db.Exec("UPDATE outbox SET state = 'pending' WHERE state = 'sending'")
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// PruneOutbox deletes done rows finished more than 7 days before now and
// dead rows finished more than 30 days before now.
func (s *Store) PruneOutbox(now time.Time) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM outbox WHERE (state = 'done' AND finished_at < ?) OR (state = 'dead' AND finished_at < ?)`,
		now.Add(-keepDone).UnixMilli(), now.Add(-keepDead).UnixMilli())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// OutboxCounts returns how many rows wait to be sent and how many are dead.
func (s *Store) OutboxCounts() (pending, dead int, err error) {
	err = s.db.QueryRow(`SELECT COALESCE(SUM(state IN ('pending', 'sending')), 0), COALESCE(SUM(state = 'dead'), 0)
		FROM outbox`).Scan(&pending, &dead)
	return pending, dead, err
}

// RefreshFunc brings the payload of a requeued row up to date.
type RefreshFunc func(payload []byte, state func(key, scope string) ([]byte, error)) ([]byte, error)

// RequeueDead sends the dead rows of a delivery again from scratch and marks
// the delivery queued. It returns how many rows were requeued.
//
// A dead row holds what was known when it was queued. refresh, when not nil,
// returns the payload to send now; state reads the stored state of an event
// for the row's destination, nil when there is none.
func (s *Store) RequeueDead(deliveryRowID int64, now time.Time, refresh RefreshFunc) (int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT o.id, o.destination_id, o.payload FROM outbox o JOIN outbox_deliveries l ON l.outbox_id=o.id
		WHERE l.delivery_id=? AND o.state='dead'`, deliveryRowID)
	if err != nil {
		return 0, err
	}
	type deadRow struct {
		id, destinationID int64
		payload           string
	}
	var dead []deadRow
	for rows.Next() {
		var r deadRow
		if err := rows.Scan(&r.id, &r.destinationID, &r.payload); err != nil {
			rows.Close()
			return 0, err
		}
		dead = append(dead, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	for _, r := range dead {
		payload := []byte(r.payload)
		if refresh != nil {
			state := func(key, scope string) ([]byte, error) { return stateFor(tx, r.destinationID, key, scope) }
			if payload, err = refresh(payload, state); err != nil {
				return 0, err
			}
		}
		if _, err := tx.Exec(`UPDATE outbox SET state='pending', payload=?, attempts=0, next_attempt_at=?, retry_at=0,
			last_error='', finished_at=0 WHERE id=?`, string(payload), now.UnixMilli(), r.id); err != nil {
			return 0, err
		}
		if err := refreshLinkedDeliveries(tx, r.id); err != nil {
			return 0, err
		}
	}
	return len(dead), tx.Commit()
}

// DeadItems returns the rows given up on, the most recent first.
func (s *Store) DeadItems(limit int) ([]OutboxItem, error) {
	rows, err := s.db.Query("SELECT "+outboxColumns+" FROM outbox WHERE state = ? ORDER BY finished_at DESC, id DESC LIMIT ?", OutboxDead, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []OutboxItem
	for rows.Next() {
		it, err := scanOutbox(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, *it)
	}
	return list, rows.Err()
}
