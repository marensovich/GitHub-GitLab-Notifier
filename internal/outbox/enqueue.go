package outbox

import (
	"encoding/json"
	"time"

	"GitHub-GitLab-Notifier/internal/liveci"
	"GitHub-GitLab-Notifier/internal/messenger"
	"GitHub-GitLab-Notifier/storage"
)

// SetEditDebounce configures the quiet window and maximum postponement of
// pending edits. Call before Run. A zero window disables waiting, not merging.
func (o *Outbox) SetEditDebounce(window, maxDelay time.Duration) {
	o.editDebounce, o.editMaxDelay = window, maxDelay
}

// EnqueueDelivery annotates editable notifications before storage coalesces
// them atomically with the webhook journal entry. First sends are immediate.
func (o *Outbox) EnqueueDelivery(d storage.Delivery, items []storage.OutboxItem) (int64, error) {
	prepared := append([]storage.OutboxItem(nil), items...)
	for i := range prepared {
		it := &prepared[i]
		it.Update = nil
		it.Aggregate = nil
		var p Payload
		if err := json.Unmarshal(it.Payload, &p); err != nil {
			return 0, err
		}
		if p.N.Key == "" {
			continue
		}
		scope, err := json.Marshal(p.Member)
		if err != nil {
			return 0, err
		}
		if liveci.Has(p.N) {
			it.Aggregate = &storage.PendingUpdate{Key: p.N.Key, Scope: string(scope)}
		}
		if o.editMaxAge <= 0 {
			continue
		}
		dest, err := o.store.DestinationByID(it.DestinationID)
		if err != nil {
			return 0, err
		}
		if dest == nil {
			continue
		}
		m := o.ms[dest.Messenger]
		if m == nil || !m.Caps().Edit {
			continue
		}
		if _, ok := m.(messenger.NotificationEditor); !ok {
			continue
		}
		it.Update = &storage.PendingUpdate{Key: p.N.Key, Scope: string(scope), Final: p.N.Final}
	}
	return o.store.EnqueueDeliveryWithEdits(d, prepared, o.editSchedule())
}

func (o *Outbox) editSchedule() storage.EditSchedule {
	return storage.EditSchedule{
		Now:      o.clock,
		Debounce: o.editDebounce, MaxDelay: o.editMaxDelay, MaxAge: o.editMaxAge, Merge: mergePayloads,
		IsFinal: func(payload []byte) (bool, error) {
			var p Payload
			err := json.Unmarshal(payload, &p)
			return p.N.Final, err
		},
	}
}

func mergePayloads(previous, current []byte) ([]byte, error) {
	var old, latest Payload
	if err := json.Unmarshal(previous, &old); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(current, &latest); err != nil {
		return nil, err
	}
	if liveci.Has(old.N) && liveci.Has(latest.N) {
		n, err := liveci.MergeNotification(old.N, latest.N, latest.Lang)
		if err != nil {
			return nil, err
		}
		latest.N = n
		return json.Marshal(latest)
	}
	if old.N.State != nil {
		for key, value := range latest.N.State {
			old.N.State[key] = value
		}
		latest.N.State = old.N.State
	}
	return json.Marshal(latest)
}
