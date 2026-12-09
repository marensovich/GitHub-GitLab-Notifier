package storage

import (
	"database/sql"
	"errors"
	"time"
)

// aggregateItem reduces an incoming event against durable domain state before
// enqueueing it. It also works when editing/coalescing is disabled.
func aggregateItem(tx *sql.Tx, it OutboxItem, now time.Time, schedule EditSchedule) (OutboxItem, error) {
	if it.Aggregate == nil {
		return it, nil
	}
	if schedule.Merge == nil {
		return it, errors.New("aggregate requires a payload merger")
	}
	var previous string
	key := it.Aggregate
	err := tx.QueryRow(`SELECT payload FROM notification_states WHERE destination_id=? AND message_key=? AND scope=?`, it.DestinationID, key.Key, key.Scope).Scan(&previous)
	if err == nil {
		it.Payload, err = schedule.Merge([]byte(previous), it.Payload)
	} else if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if err != nil {
		return it, err
	}
	if it.Update != nil && schedule.IsFinal != nil {
		// Do not mutate metadata owned by the caller inside the transaction.
		update := *it.Update
		update.Final, err = schedule.IsFinal(it.Payload)
		if err != nil {
			return it, err
		}
		it.Update = &update
	}
	_, err = tx.Exec(`INSERT INTO notification_states(destination_id,message_key,scope,payload,updated_at) VALUES(?,?,?,?,?)
		ON CONFLICT(destination_id,message_key,scope) DO UPDATE SET payload=excluded.payload,updated_at=excluded.updated_at`, it.DestinationID, key.Key, key.Scope, string(it.Payload), now.UnixMilli())
	return it, err
}
