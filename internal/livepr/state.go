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
	Updated                              time.Time
}

// Decision is what a reviewer said last.
type Decision string

const (
	Approved         Decision = "approved"
	ChangesRequested Decision = "changes_requested"
	// Withdrawn is a dismissed review or a revoked approval. It is stored,
	// not shown, so a late older event cannot bring the review back.
	Withdrawn Decision = "withdrawn"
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
	// Reset marks an event that withdraws every review given until now, such
	// as GitLab dropping approvals after a push.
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
			if old, ok := reviews[login]; !ok || !r.At.Before(old.At) {
				reviews[login] = r
			}
		}
	}
	if incoming.Reset {
		for login, r := range reviews {
			if !r.At.After(incoming.PR.Updated) {
				r.Decision, r.At = Withdrawn, incoming.PR.Updated
				reviews[login] = r
			}
		}
	}
	return State{PR: pr, Reviews: reviews, Reset: incoming.Reset}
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
	if !pr.HasStats && other.HasStats {
		pr.HasStats = true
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
