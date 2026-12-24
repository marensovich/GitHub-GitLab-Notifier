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
	reduce := schedule.Reduce
	if reduce == nil {
		reduce = schedule.Merge
	}
	var previous string
	key := it.Aggregate
	err := tx.QueryRow(`SELECT payload FROM notification_states WHERE destination_id=? AND message_key=? AND scope=?`, it.DestinationID, key.Key, key.Scope).Scan(&previous)
	if err == nil {
		it.Payload, err = reduce([]byte(previous), it.Payload)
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
	keepUntil := int64(0)
	if key.Keep > 0 {
		keepUntil = now.Add(key.Keep).UnixMilli()
	}
	_, err = tx.Exec(`INSERT INTO notification_states(destination_id,message_key,scope,payload,updated_at,keep_until) VALUES(?,?,?,?,?,?)
		ON CONFLICT(destination_id,message_key,scope) DO UPDATE SET payload=excluded.payload,updated_at=excluded.updated_at,
		keep_until=excluded.keep_until`, it.DestinationID, key.Key, key.Scope, string(it.Payload), now.UnixMilli(), keepUntil)
	return it, err
}
