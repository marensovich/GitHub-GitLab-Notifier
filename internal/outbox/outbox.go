// Package outbox sends queued notifications with retries. The webhook
// server stores one row per message and returns; a worker per messenger
// sends the rows in order for each chat, within the messenger's rate
// limits, and retries what failed.
package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"sync"
	"time"

	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/liveci"
	"GitHub-GitLab-Notifier/internal/messenger"
	"GitHub-GitLab-Notifier/internal/metrics"
	"GitHub-GitLab-Notifier/internal/notify"
	"GitHub-GitLab-Notifier/storage"
)

// maxAttempts is how many failed sends make a row dead.
const maxAttempts = 10

// schedule is the delay before each retry; the last one repeats.
var schedule = []time.Duration{
	5 * time.Second, 15 * time.Second, time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour,
}

// Delay returns how long to wait after the given failed attempt (1-based).
func Delay(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	if attempt > len(schedule) {
		return schedule[len(schedule)-1]
	}
	return schedule[attempt-1]
}

// Payload is what a row carries: the message and how to show it.
type Payload struct {
	Lang i18n.Lang
	Look string
	N    notify.Notification
	// Topic is the event category (platform.Topic); "" is general.
	Topic string
	// Member is set on a DM about a private repository: it is sent only
	// while the person is in a chat subscribed to the repository.
	Member *MemberCheck `json:",omitempty"`
	// UpdateOnly rows edit their keyed message but never post one.
	UpdateOnly bool `json:",omitempty"`
	// ReplyKey makes the row a reply to the chat's message with that key.
	// It is not sent when that message was posted with the event on it.
	ReplyKey string `json:",omitempty"`
	// OnNewResult queues the reply only when the event gave the pipeline of
	// the message a new result; it must follow the message's row.
	OnNewResult bool `json:",omitempty"`
	// QueuedAt is when the event was queued, in whole milliseconds; set by
	// EnqueueDelivery on the rows that take part in replies.
	QueuedAt time.Time `json:",omitzero"`
}

// MemberCheck names the repository and the messenger user of a DM.
type MemberCheck struct {
	RepoID int64
	UserID string
}

// Outbox sends the queued rows.
type Outbox struct {
	store    *storage.Store
	ms       map[string]messenger.Messenger
	metrics  *metrics.Metrics
	clock    func() time.Time
	wake     map[string]chan struct{}
	limiters map[string]*limiter
	// sendTimeout bounds one send, so a hung request cannot stop the
	// messenger's worker.
	sendTimeout                time.Duration
	editMaxAge                 time.Duration
	editDebounce, editMaxDelay time.Duration
	makeThread                 ThreadMaker

	// queueMu orders the queue times of events; see EnqueueDelivery.
	queueMu sync.Mutex

	mu      sync.Mutex
	members map[memberKey]memberAnswer
}

// memberTTL is how long an answer of IsMember is used.
const memberTTL = 10 * time.Minute

type memberKey struct{ messenger, chatID, userID string }

type memberAnswer struct {
	ok bool
	at time.Time
}

// ThreadMaker returns the thread for an event category (topic) of a
// destination, creating it unless a thread other than failed (the one the
// message could not reach, "" when it had none) is already stored.
type ThreadMaker func(ctx context.Context, destID int64, topic, failed string) (threadID string, err error)

// SetThreadMaker sets what creates a missing thread in a chat that takes
// messages only in threads; call it before Run.
func (o *Outbox) SetThreadMaker(f ThreadMaker) { o.makeThread = f }

// sendTimeout is how long one send may take before it counts as failed.
const sendTimeout = 30 * time.Second

// New returns an outbox for the given adapters, keyed by messenger name.
// The outbox gauges of m are read from the store.
func New(store *storage.Store, ms map[string]messenger.Messenger, m *metrics.Metrics, clock func() time.Time) *Outbox {
	if m == nil {
		m = metrics.New("")
	}
	m.SetOutboxCounts(store.OutboxCounts)
	o := &Outbox{store: store, ms: ms, metrics: m, clock: clock,
		wake: map[string]chan struct{}{}, limiters: map[string]*limiter{}, sendTimeout: sendTimeout,
		editMaxAge:   7 * 24 * time.Hour,
		editDebounce: 2 * time.Second, editMaxDelay: 10 * time.Second,
		members: map[memberKey]memberAnswer{}}
	for name, msg := range ms {
		o.wake[name] = make(chan struct{}, 1)
		o.limiters[name] = newLimiter(msg.Caps())
	}
	return o
}

// Notify wakes the workers: new rows were queued.
func (o *Outbox) Notify() {
	for _, ch := range o.wake {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Run sends rows until ctx is done: rows left sending by a stopped process
// are sent again, then one worker per messenger wakes on Notify or every
// second. Finished rows are pruned every hour.
func (o *Outbox) Run(ctx context.Context) {
	if n, err := o.store.ResetSending(); err != nil {
		log.Printf("❌ outbox: %v", err)
	} else if n > 0 {
		log.Printf("🔁 outbox: %d unfinished messages will be sent again", n)
	}
	done := make(chan struct{}, len(o.ms))
	for name := range o.ms {
		go func() {
			o.worker(ctx, name)
			done <- struct{}{}
		}()
	}
	pruned := make(chan struct{})
	go func() { o.prune(ctx); close(pruned) }()
	for range o.ms {
		<-done
	}
	<-pruned
}

func (o *Outbox) worker(ctx context.Context, name string) {
	for {
		wait := o.drain(ctx, name)
		if wait <= 0 || wait > time.Second {
			wait = time.Second
		}
		if due, err := o.store.NextOutboxDue(name); err != nil {
			log.Printf("❌ outbox: next due: %v", err)
		} else if until := due.Sub(o.clock()); !due.IsZero() && until > 0 && until < wait {
			wait = until
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-o.wake[name]:
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (o *Outbox) prune(ctx context.Context) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		if _, err := o.store.PruneOutbox(o.clock()); err != nil {
			log.Printf("❌ outbox: prune: %v", err)
		}
		retention := o.editMaxAge
		if retention <= 0 {
			retention = 7 * 24 * time.Hour
		}
		now := o.clock()
		if _, err := o.store.PruneMessages(now.Add(-retention), now); err != nil {
			log.Printf("❌ outbox: prune messages: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Drain sends every row that is due now, messenger by messenger.
func (o *Outbox) Drain(ctx context.Context) {
	names := make([]string, 0, len(o.ms))
	for name := range o.ms {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		o.drain(ctx, name)
	}
}

// drain sends the due rows of one messenger. It returns how long to wait
// when the messenger's global rate stops it, else 0.
func (o *Outbox) drain(ctx context.Context, name string) time.Duration {
	m, lim := o.ms[name], o.limiters[name]
	for ctx.Err() == nil {
		now := o.clock()
		if wait := lim.globalWait(now); wait > 0 {
			return wait
		}
		it, err := o.store.ClaimNext(name, now, lim.throttled(now))
		if err != nil {
			log.Printf("❌ outbox: %s: %v", name, err)
			return 0
		}
		if it == nil {
			return 0
		}
		o.send(ctx, name, m, it)
	}
	return 0
}

// send sends one row and records what happened.
func (o *Outbox) send(ctx context.Context, name string, m messenger.Messenger, it *storage.OutboxItem) {
	d, err := o.store.DestinationByID(it.DestinationID)
	if err != nil {
		o.retry(name, it, err)
		return
	}
	if d == nil {
		o.dead(it, "destination deleted")
		return
	}
	var p Payload
	if err := json.Unmarshal(it.Payload, &p); err != nil {
		o.dead(it, "bad payload: "+err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(ctx, o.sendTimeout)
	defer cancel()
	if mc, ok := m.(messenger.MemberChecker); ok && p.Member != nil {
		member, err := o.isMember(ctx, name, mc, p.Member)
		if messenger.Classify(err) == messenger.ClassRateLimited {
			// Not a failed attempt: come back when the messenger says.
			wait := messenger.RetryAfter(err)
			if wait <= 0 {
				wait = Delay(1)
			}
			if err := o.store.MarkRetryWithEdits(it.ID, it.Attempts, o.clock().Add(wait), "checking membership: "+err.Error(), o.editSchedule()); err != nil {
				log.Printf("❌ outbox: %v", err)
			}
			return
		}
		if err != nil {
			o.retry(name, it, fmt.Errorf("checking membership: %w", err))
			return
		}
		if !member {
			log.Printf("🔒 %s: user %s is in no chat of repository %d, DM not sent", name, p.Member.UserID, p.Member.RepoID)
			o.skip(it)
			return
		}
	}
	to := messenger.Target{ChatID: d.ChatID, ThreadID: it.ThreadID}
	previous, err := o.previousMessage(d.ID, &p)
	if err != nil {
		o.retry(name, it, err)
		return
	}
	if liveci.Partial(p.N) {
		o.skip(it) // nothing but jobs is known: not enough for a message
		return
	}
	if p.ReplyKey != "" {
		card, err := o.store.MessageFor(d.ID, p.ReplyKey)
		if err != nil {
			o.retry(name, it, err)
			return
		}
		if card != nil && !card.CreatedAt.Before(p.QueuedAt) {
			o.skip(it) // the card is new and already tells about the event
			return
		}
		if card != nil && card.ChatID == to.ChatID {
			to.ThreadID, to.ReplyTo = card.ThreadID, card.MessageID
		}
		if card != nil && p.OnNewResult && p.N.Quote == "" {
			p.N.Quote = failedJobs(card.State)
		}
	}
	// at is where the message is after delivery. A message with replies is edited
	// where it was posted, whatever thread the chat uses for such events now.
	at := to
	editAt := func(to messenger.Target) messenger.Target {
		if aggregated(p.N) && previous != nil {
			to.ThreadID = previous.ThreadID
		}
		return to
	}
	_, editable := o.editorFor(m, editAt(to), previous)
	if p.UpdateOnly && !editable {
		o.skip(it)
		return
	}
	if editable && m.Caps().PerChatRate > 0 {
		updated, err := o.store.LatestMessageUpdate(d.ID)
		if err != nil {
			o.retry(name, it, err)
			return
		}
		interval := time.Duration(float64(time.Second) / m.Caps().PerChatRate)
		if due := updated.Add(interval); !updated.IsZero() && due.After(o.clock()) {
			// Final snapshots bypass debounce, but edits do not burst past
			// the chat rate. This is a local wait, not a failed API attempt.
			if err := o.store.MarkRetryWithEdits(it.ID, it.Attempts, due, "", o.editSchedule()); err != nil {
				log.Printf("❌ outbox: %v", err)
			}
			return
		}
	}
	edited, skipped := false, false
	deliver := func(to messenger.Target) ([]notify.Attempt, error) {
		edited, at = false, to
		if editor, ok := o.editorFor(m, editAt(to), previous); ok {
			edited, at = true, editAt(to)
			atts, err := editor.EditNotification(ctx, at, messenger.MessageRef{ID: previous.MessageID, Format: previous.Format}, p.Lang, p.N)
			if aggregated(p.N) && messenger.Classify(err) == messenger.ClassThreadNotFound {
				err = messenger.ErrMessageNotFound // the card went with its thread
			}
			if !errors.Is(err, messenger.ErrMessageNotFound) {
				return atts, err
			}
			edited, at, previous = false, to, nil
			if p.UpdateOnly {
				skipped = true
				return atts, nil
			}
			sent, sendErr := m.Send(ctx, to, p.Look, p.Lang, p.N)
			return append(atts, sent...), sendErr
		}
		if p.UpdateOnly {
			skipped = true
			return nil, nil
		}
		return m.Send(ctx, to, p.Look, p.Lang, p.N)
	}
	// Waiting for an edit slot or checking membership is not a message send.
	// Consume the logical-send token only when an adapter is actually called.
	o.limiters[name].take(it.DestinationID, o.clock())
	attempts, err := deliver(to)
	o.count(name, attempts)
	if to.ThreadID != "" && messenger.Classify(err) == messenger.ClassThreadNotFound {
		// The thread was deleted or closed: use the main chat from now on.
		log.Printf("⚠️ %s: thread %s of chat %s is gone, sending to the main chat: %v", name, to.ThreadID, d.ChatID, err)
		if err := o.store.ClearOutboxThread(it.ID); err != nil {
			log.Printf("❌ outbox: %v", err)
		}
		to.ThreadID, to.ReplyTo = "", ""
		attempts, err = deliver(to)
		o.count(name, attempts)
	}

	if messenger.Classify(err) == messenger.ClassNeedsThread && o.makeThread != nil {
		id, makeErr := o.makeThread(ctx, d.ID, p.Topic, it.ThreadID)
		switch c := messenger.Classify(makeErr); {
		case makeErr == nil:
		case c == messenger.ClassRejected || c == messenger.ClassChatGone:
			// The chat refuses new threads for good (e.g. its forum
			// requires tags): retrying would fail the same way.
			err = fmt.Errorf("creating a thread: %w", makeErr)
		default:
			err = fmt.Errorf("%w (creating a thread: %v)", err, makeErr)
		}
		if makeErr == nil {
			if err := o.store.SetOutboxThread(it.ID, id); err != nil {
				log.Printf("❌ outbox: %v", err)
			}
			to.ThreadID, to.ReplyTo = id, ""
			attempts, err = deliver(to)
			o.count(name, attempts)
		}
	}

	switch messenger.Classify(err) {
	case messenger.ClassOK:
		if skipped {
			o.skip(it)
			return
		}
		if err := o.completeMessage(it, at, p, previous, edited, attempts); err != nil {
			o.retry(name, it, err)
			return
		}
		if d.Inactive {
			// The chat accepts messages again (e.g. a requeued delivery).
			o.store.SetDestinationInactive(d.ID, false)
		}
	case messenger.ClassRateLimited:
		// The messenger said when to come back; this is not a failed attempt.
		wait := messenger.RetryAfter(err)
		if wait <= 0 {
			wait = Delay(1)
		}
		o.metrics.SendRetried(name)
		if err := o.store.MarkRetryWithEdits(it.ID, it.Attempts, o.clock().Add(wait), err.Error(), o.editSchedule()); err != nil {
			log.Printf("❌ outbox: %v", err)
		}
	case messenger.ClassChatMoved:
		to := messenger.MovedTo(err)
		if moveErr := o.store.MoveDestination(d.ID, to); moveErr != nil {
			log.Printf("⚠️ %s: chat %s moved to %s, which cannot take its place, no more messages go there: %v", name, d.ChatID, to, moveErr)
			o.dead(it, err.Error())
			if err := o.store.SetDestinationInactive(d.ID, true); err != nil {
				log.Printf("❌ outbox: %v", err)
			}
			break
		}
		log.Printf("🔁 %s: chat %s is now %s", name, d.ChatID, to)
		if err := o.store.MarkRetryWithEdits(it.ID, it.Attempts, o.clock(), err.Error(), o.editSchedule()); err != nil {
			log.Printf("❌ outbox: %v", err)
		}
	case messenger.ClassChatGone:
		log.Printf("⚠️ %s: chat %s is gone, no more messages go there: %v", name, d.ChatID, err)
		o.dead(it, err.Error())
		if err := o.store.SetDestinationInactive(d.ID, true); err != nil {
			log.Printf("❌ outbox: %v", err)
		}
	case messenger.ClassRejected:
		// The same message would be refused again.
		log.Printf("❌ %s: chat %s refused a message, giving up on it: %v", name, d.ChatID, err)
		o.dead(it, err.Error())
	default:
		o.retry(name, it, err)
	}
}

// skip finishes a row that has nothing to send.
func (o *Outbox) skip(it *storage.OutboxItem) {
	if err := o.store.MarkDone(it.ID); err != nil {
		log.Printf("❌ outbox: %v", err)
	}
}

// isMember reports whether the user is a member of a chat of the
// messenger subscribed to the repository. Answers are kept for memberTTL.
// A chat that refuses the check for good (gone, rejected) counts as "not
// a member there"; a temporary error is returned only when no other chat
// said yes.
func (o *Outbox) isMember(ctx context.Context, name string, mc messenger.MemberChecker, c *MemberCheck) (bool, error) {
	chats, err := o.store.SubscribersIn(c.RepoID, name)
	if err != nil {
		return false, err
	}
	now := o.clock()
	var temporary error
	for _, d := range chats {
		key := memberKey{name, d.ChatID, c.UserID}
		o.mu.Lock()
		a, ok := o.members[key]
		o.mu.Unlock()
		if !ok || now.Sub(a.at) >= memberTTL {
			member, err := mc.IsMember(ctx, d.ChatID, c.UserID)
			switch messenger.Classify(err) {
			case messenger.ClassOK:
			case messenger.ClassChatGone, messenger.ClassRejected, messenger.ClassThreadNotFound:
				log.Printf("⚠️ %s: cannot check members of chat %s: %v", name, d.ChatID, err)
			default:
				if temporary == nil {
					temporary = err
				}
				continue
			}
			a = memberAnswer{ok: member, at: now}
			o.mu.Lock()
			o.members[key] = a
			o.mu.Unlock()
		}
		if a.ok {
			return true, nil
		}
	}
	return false, temporary
}

// retry schedules a failed row again, or gives up after maxAttempts.
func (o *Outbox) retry(name string, it *storage.OutboxItem, err error) {
	n := it.Attempts + 1
	if n >= maxAttempts {
		log.Printf("❌ %s: giving up on a message after %d attempts: %v", name, n, err)
		o.dead(it, err.Error())
		return
	}
	o.metrics.SendRetried(name)
	if err := o.store.MarkRetryWithEdits(it.ID, n, o.clock().Add(Delay(n)), err.Error(), o.editSchedule()); err != nil {
		log.Printf("❌ outbox: %v", err)
	}
}

func (o *Outbox) dead(it *storage.OutboxItem, reason string) {
	if err := o.store.MarkDead(it.ID, reason); err != nil {
		log.Printf("❌ outbox: %v", err)
	}
}

// count records every attempt of one send by format: an attempt that a
// later one replaced counts as "retried", so "error" counts only messages
// that were not delivered.
func (o *Outbox) count(name string, attempts []notify.Attempt) {
	for i, a := range attempts {
		if a.Err != nil && i < len(attempts)-1 {
			o.metrics.MessageRetried(name, a.Format)
		} else {
			o.metrics.MessageSent(name, a.Format, a.Err)
		}
		if i > 0 && a.Format == notify.FormatClassic && attempts[i-1].Format == notify.FormatRich {
			o.metrics.RichFallback()
		}
	}
}

// RequeueDead sends the dead rows of a delivery again, cards with what is
// known about the request by now.
func (o *Outbox) RequeueDead(deliveryRowID int64) (int, error) {
	o.queueMu.Lock()
	defer o.queueMu.Unlock()
	return o.store.RequeueDead(deliveryRowID, o.clock(), o.refreshPayload)
}
