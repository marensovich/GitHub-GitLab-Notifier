// Package livepr reduces pull and merge request events to the state of one
// request and renders it as a card that is edited in place.
package livepr

import (
	"encoding/json"
	"strings"
	"time"

	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/notify"
)

// StateKey names the card state in notify.Notification.State.
const StateKey = "pr"

// Status is where a request is in its life; a draft is Open with PR.Draft.
type Status string

const (
	Open   Status = "open"
	Closed Status = "closed"
	Merged Status = "merged"
)

// PR is what a card shows about the request itself.
type PR struct {
	Repo, RepoURL string
	Ref           string // "#12" or "!3"
	Title         string
	URL, FilesURL string
	// MR is true for a GitLab merge request.
	MR             bool
	Source, Target string
	// Author is empty while no event has named them.
	Author, AuthorURL string
	Status            Status
	Draft             bool
	// HasStats is false for events that carry no change counts.
	HasStats                             bool
	Additions, Deletions, Files, Commits int
	// StatsAt is when the counts were current: events without counts inherit
	// them with their time. Zero means Updated.
	StatsAt time.Time `json:",omitzero"`
	Updated time.Time
}

// Decision is what a reviewer said last.
type Decision string

const (
	Approved         Decision = "approved"
	ChangesRequested Decision = "changes_requested"
	// Withdrawn is a dismissed review or a revoked approval. It is stored,
	// not shown, so a late older event cannot bring the review back.
	Withdrawn Decision = "withdrawn"
	// Dismissed is a review dismissed on GitHub. Its time is that of the review,
	// so it hides that review alone and not a newer one by the same person.
	Dismissed Decision = "dismissed"
)

type Review struct {
	Login, URL string
	Decision   Decision
	At         time.Time
}

// State is everything known about a request. Reviews are keyed by the
// lower-case login of the reviewer.
type State struct {
	PR      PR
	Reviews map[string]Review
	// Reset marks an event that withdraws every approval given until now:
	// GitLab drops them after a push. Requested changes stay.
	Reset bool `json:",omitempty"`
}

func Has(n notify.Notification) bool { return len(n.State[StateKey]) != 0 }

func Read(n notify.Notification) (State, error) {
	var s State
	err := json.Unmarshal(n.State[StateKey], &s)
	return s, err
}

// Merge applies an event to the stored state. Webhooks may arrive out of
// order: the newer event wins, and nothing follows a merge.
func Merge(stored, incoming State) State {
	pr, other := incoming.PR, stored.PR
	if storedWins(stored.PR, incoming.PR) {
		pr, other = other, pr
	}
	fillMissing(&pr, other)

	reviews := make(map[string]Review, len(stored.Reviews)+len(incoming.Reviews))
	for _, set := range []map[string]Review{stored.Reviews, incoming.Reviews} {
		for login, r := range set {
			login = strings.ToLower(login)
			if old, ok := reviews[login]; !ok || newerReview(old, r) {
				reviews[login] = r
			}
		}
	}
	if incoming.Reset {
		for login, r := range reviews {
			if r.Decision == Approved && !r.At.After(incoming.PR.Updated) {
				r.Decision, r.At = Withdrawn, incoming.PR.Updated
				reviews[login] = r
			}
		}
	}
	return State{PR: pr, Reviews: reviews, Reset: incoming.Reset}
}

func (pr PR) statsTime() time.Time {
	if pr.StatsAt.IsZero() {
		return pr.Updated
	}
	return pr.StatsAt
}

// newerReview reports whether r replaces old. The later arrival wins at equal
// times, except that nothing revives a dismissed review.
func newerReview(old, r Review) bool {
	if r.At.Equal(old.At) && old.Decision == Dismissed {
		return false
	}
	return !r.At.Before(old.At)
}

func storedWins(stored, incoming PR) bool {
	if (stored.Status == Merged) != (incoming.Status == Merged) {
		return stored.Status == Merged
	}
	return incoming.Updated.Before(stored.Updated)
}

// fillMissing takes from other what the event behind pr did not carry.
func fillMissing(pr *PR, other PR) {
	for _, f := range []struct {
		to   *string
		from string
	}{
		{&pr.Repo, other.Repo}, {&pr.RepoURL, other.RepoURL}, {&pr.Ref, other.Ref}, {&pr.Title, other.Title},
		{&pr.URL, other.URL}, {&pr.FilesURL, other.FilesURL}, {&pr.Source, other.Source}, {&pr.Target, other.Target},
	} {
		if *f.to == "" {
			*f.to = f.from
		}
	}
	if pr.Author == "" {
		pr.Author, pr.AuthorURL = other.Author, other.AuthorURL
	}
	if other.HasStats && (!pr.HasStats || other.statsTime().After(pr.statsTime())) {
		pr.HasStats, pr.StatsAt = true, other.statsTime()
		pr.Additions, pr.Deletions, pr.Files, pr.Commits = other.Additions, other.Deletions, other.Files, other.Commits
	}
}

// MergeNotification merges the states of two cards and renders the result
// for the current delivery: its language, notes and urgency.
func MergeNotification(old, current notify.Notification, lang i18n.Lang) (notify.Notification, error) {
	a, err := Read(old)
	if err != nil {
		return current, err
	}
	b, err := Read(current)
	if err != nil {
		return current, err
	}
	n := Render(lang, current.Key, Merge(a, b))
	n.Notes, n.Final = current.Notes, current.Final
	return n, nil
}
