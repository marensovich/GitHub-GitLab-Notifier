package storage

import (
	"database/sql"
	"errors"
	"time"
)

// stateFor returns the stored state of an event, nil when there is none.
func stateFor(tx *sql.Tx, destinationID int64, key, scope string) ([]byte, error) {
	var payload string
	err := tx.QueryRow(`SELECT payload FROM notification_states WHERE destination_id=? AND message_key=? AND scope=?`,
		destinationID, key, scope).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return []byte(payload), err
}

// aggregateItem reduces an incoming event against durable domain state before
// enqueueing it, and returns the state before it (nil for none). It also works
// when editing/coalescing is disabled.
func aggregateItem(tx *sql.Tx, it OutboxItem, now time.Time, schedule EditSchedule) (OutboxItem, []byte, error) {
	if it.Aggregate == nil {
		return it, nil, nil
	}
	if schedule.Merge == nil {
		return it, nil, errors.New("aggregate requires a payload merger")
	}
	reduce := schedule.Reduce
	if reduce == nil {
		reduce = schedule.Merge
	}
	key := it.Aggregate
	previous, err := stateFor(tx, it.DestinationID, key.Key, key.Scope)
	if err == nil && previous != nil {
		it.Payload, err = reduce(previous, it.Payload)
	}
	if err != nil {
		return it, previous, err
	}
	if it.Update != nil && schedule.IsFinal != nil {
		// Do not mutate metadata owned by the caller inside the transaction.
		update := *it.Update
		update.Final, err = schedule.IsFinal(it.Payload)
		if err != nil {
			return it, previous, err
		}
		it.Update = &update
	}
	keepUntil := int64(0)
	if key.Keep > 0 {
		keepUntil = now.Add(key.Keep).UnixMilli()
	}
	_, err = tx.Exec(`INSERT INTO notification_states(destination_id,message_key,scope,payload,updated_at,keep_until) VALUES(?,?,?,?,?,?)
		ON CONFLICT(destination_id,message_key,scope) DO UPDATE SET payload=excluded.payload,updated_at=excluded.updated_at,
		keep_until=excluded.keep_until`, it.DestinationID, key.Key, key.Scope, string(it.Payload), now.UnixMilli(), keepUntil)
	return it, previous, err
}
