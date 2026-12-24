package outbox

import (
	"encoding/json"
	"time"

	"GitHub-GitLab-Notifier/internal/liveci"
	"GitHub-GitLab-Notifier/internal/livepr"
	"GitHub-GitLab-Notifier/internal/messenger"
	"GitHub-GitLab-Notifier/internal/notify"
	"GitHub-GitLab-Notifier/storage"
)

// prStateKeep is how long the state of a pull request is stored after its
// last event; reviews and change counts are lost with it.
const prStateKeep = 90 * 24 * time.Hour

// aggregated reports whether n is a snapshot of a state that is reduced
// event by event in the store.
func aggregated(n notify.Notification) bool { return liveci.Has(n) || livepr.Has(n) }

// repliedTo reports whether n is a message that later events reply to: a pull
// request card or a GitLab pipeline.
func repliedTo(n notify.Notification) bool { return livepr.Has(n) || liveci.Restarts(n) }

// newResult is the condition of a row with OnNewResult.
func newResult(before, after []byte) (bool, error) {
	var old *liveci.State
	if before != nil {
		s, err := pipelineState(before)
		if err != nil {
			return false, err
		}
		old = &s
	}
	s, err := pipelineState(after)
	return err == nil && liveci.NewResult(old, s), err
}

func pipelineState(payload []byte) (liveci.State, error) {
	var p Payload
	if err := json.Unmarshal(payload, &p); err != nil {
		return liveci.State{}, err
	}
	return liveci.Read(p.N)
}

// SetEditDebounce configures the quiet window and maximum postponement of
// pending edits. Call before Run. A zero window disables waiting, not merging.
func (o *Outbox) SetEditDebounce(window, maxDelay time.Duration) {
	o.editDebounce, o.editMaxDelay = window, maxDelay
}

// EnqueueDelivery annotates editable notifications before storage coalesces
// them atomically with the webhook journal entry. First sends are immediate.
func (o *Outbox) EnqueueDelivery(d storage.Delivery, items []storage.OutboxItem) (int64, error) {
	// Queue times must follow the order in which events are stored: replies
	// are compared with them.
	o.queueMu.Lock()
	defer o.queueMu.Unlock()
	prepared := append([]storage.OutboxItem(nil), items...)
	queuedAt := o.clock().UTC().Truncate(time.Millisecond)
	for i := range prepared {
		it := &prepared[i]
		it.Update = nil
		it.Aggregate = nil
		var p Payload
		if err := json.Unmarshal(it.Payload, &p); err != nil {
			return 0, err
		}
		it.If = nil
		if p.OnNewResult {
			it.If = newResult
		}
		canEdit, err := o.canEdit(it.DestinationID)
		if err != nil {
			return 0, err
		}
		if repliedTo(p.N) || p.ReplyKey != "" {
			p.QueuedAt = queuedAt
			if liveci.Restarts(p.N) && !p.N.Final && !canEdit {
				p.UpdateOnly = true // progress is shown only by editing
			}
			payload, err := json.Marshal(p)
			if err != nil {
				return 0, err
			}
			it.Payload = payload
		}
		if p.N.Key == "" {
			continue
		}
		scope, err := json.Marshal(p.Member)
		if err != nil {
			return 0, err
		}
		if aggregated(p.N) {
			it.Aggregate = &storage.PendingUpdate{Key: p.N.Key, Scope: string(scope)}
			if livepr.Has(p.N) {
				it.Aggregate.Keep = prStateKeep
			}
		}
		if !canEdit {
			continue
		}
		it.Update = &storage.PendingUpdate{Key: p.N.Key, Scope: string(scope), Final: p.N.Final}
	}
	return o.store.EnqueueDeliveryWithEdits(d, prepared, o.editSchedule())
}

// canEdit reports whether messages of the destination can be edited.
func (o *Outbox) canEdit(destID int64) (bool, error) {
	if o.editMaxAge <= 0 {
		return false, nil
	}
	dest, err := o.store.DestinationByID(destID)
	if err != nil || dest == nil {
		return false, err
	}
	m := o.ms[dest.Messenger]
	if m == nil || !m.Caps().Edit {
		return false, nil
	}
	_, ok := m.(messenger.NotificationEditor)
	return ok, nil
}

func (o *Outbox) editSchedule() storage.EditSchedule {
	return storage.EditSchedule{
		Now:      o.clock,
		Debounce: o.editDebounce, MaxDelay: o.editMaxDelay, MaxAge: o.editMaxAge, Merge: mergePayloads,
		Reduce: reducePayloads,
		IsFinal: func(payload []byte) (bool, error) {
			var p Payload
			err := json.Unmarshal(payload, &p)
			return p.N.Final, err
		},
	}
}

// mergePayloads joins two rows of which neither was sent.
func mergePayloads(previous, current []byte) ([]byte, error) {
	return joinPayloads(previous, current, func(old, latest bool) bool { return old && latest })
}

// reducePayloads applies an event to its stored state. Whether an earlier
// event was allowed to post says nothing about this one.
func reducePayloads(state, event []byte) ([]byte, error) {
	return joinPayloads(state, event, func(_, latest bool) bool { return latest })
}

func joinPayloads(previous, current []byte, updateOnly func(old, latest bool) bool) ([]byte, error) {
	var old, latest Payload
	if err := json.Unmarshal(previous, &old); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(current, &latest); err != nil {
		return nil, err
	}
	latest.UpdateOnly = updateOnly(old.UpdateOnly, latest.UpdateOnly)
	if livepr.Has(old.N) && livepr.Has(latest.N) {
		n, err := livepr.MergeNotification(old.N, latest.N, latest.Lang)
		if err != nil {
			return nil, err
		}
		latest.N = n
		return json.Marshal(latest)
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

// refreshPayload prepares a requeued row. The stored state already includes
// the row's event, so a card shows that state and never goes back in time.
// The row counts as queued now: what it posts is as new as any message.
func (o *Outbox) refreshPayload(payload []byte, state func(key, scope string) ([]byte, error)) ([]byte, error) {
	var p Payload
	if err := json.Unmarshal(payload, &p); err != nil {
		return payload, nil // send gives up on it with a reason
	}
	card := aggregated(p.N)
	if !card && p.ReplyKey == "" {
		return payload, nil
	}
	if !card || repliedTo(p.N) {
		p.QueuedAt = o.clock().UTC().Truncate(time.Millisecond)
	}
	if card {
		scope, err := json.Marshal(p.Member)
		if err != nil {
			return nil, err
		}
		raw, err := state(p.N.Key, string(scope))
		if err != nil {
			return nil, err
		}
		if raw != nil {
			var stored Payload
			if err := json.Unmarshal(raw, &stored); err != nil {
				return nil, err
			}
			if p.N, err = currentCard(p, stored.N); err != nil {
				return nil, err
			}
		}
	}
	return json.Marshal(p)
}

// currentCard renders the stored state for the row p.
func currentCard(p Payload, stored notify.Notification) (notify.Notification, error) {
	if liveci.Has(p.N) {
		return liveci.MergeNotification(stored, p.N, p.Lang)
	}
	state, err := livepr.Read(stored)
	if err != nil {
		return p.N, err
	}
	n := livepr.Render(p.Lang, p.N.Key, state)
	n.Notes, n.Final = p.N.Notes, p.N.Final
	return n, nil
}
