package outbox

import (
	"encoding/json"
	"time"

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
		if o.editMaxAge <= 0 {
			continue
		}
		var p Payload
		if err := json.Unmarshal(it.Payload, &p); err != nil {
			return 0, err
		}
		if p.N.Key == "" {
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
		scope, err := json.Marshal(p.Member)
		if err != nil {
			return 0, err
		}
		it.Update = &storage.PendingUpdate{Key: p.N.Key, Scope: string(scope), Final: p.N.Final}
	}
	return o.store.EnqueueDeliveryWithEdits(d, prepared, o.editSchedule())
}

func (o *Outbox) editSchedule() storage.EditSchedule {
	return storage.EditSchedule{
		Now:      o.clock,
		Debounce: o.editDebounce, MaxDelay: o.editMaxDelay, MaxAge: o.editMaxAge, Merge: mergePayloads,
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
	if old.N.State != nil {
		for key, value := range latest.N.State {
			old.N.State[key] = value
		}
		latest.N.State = old.N.State
	}
	return json.Marshal(latest)
}
