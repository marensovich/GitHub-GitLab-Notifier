// Package liveci reduces GitHub Actions and GitLab pipeline events before
// rendering a snapshot.
package liveci

import (
	"encoding/json"
	"sort"
	"time"

	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/notify"
)

const StateKey = "github-ci"

type Run struct {
	Repo, RepoURL, Name, URL, Branch, SHA, Commit, Actor, ActorURL string
	Number                                                         int
	Status, Conclusion                                             string
	Started, Updated                                               time.Time

	// CommitURL and Duration (seconds) are set when the platform names them.
	CommitURL string `json:",omitempty"`
	Duration  int    `json:",omitempty"`
	// Stages is the order in which jobs are listed.
	Stages []string `json:",omitempty"`
}

type Job struct {
	ID                            int64
	Name, URL, Status, Conclusion string
	Created, Started, Completed   time.Time

	Stage string `json:",omitempty"`
	// AllowFailure means a failure of the job does not fail the run.
	AllowFailure bool `json:",omitempty"`
	// Seen is the time of the event that told about the job.
	Seen time.Time `json:",omitzero"`
}

// Result is how a run ended.
type Result struct {
	Conclusion string
	Updated    time.Time
}

type State struct {
	Run  Run
	Jobs map[string]Job
	// Restarts marks runs that can run again under the same key: a GitLab
	// pipeline does when one of its jobs is retried. Times are then in whole
	// seconds and decide between events; see mergeRestarts.
	Restarts bool `json:",omitempty"`
	// Last is the latest result, passed or failed, before Run's.
	Last Result `json:",omitzero"`
}

func Has(n notify.Notification) bool { return len(n.State[StateKey]) != 0 }

// Restarts reports whether n is a snapshot of a run that can run again.
func Restarts(n notify.Notification) bool {
	if !Has(n) {
		return false
	}
	s, err := Read(n)
	return err == nil && s.Restarts
}

// Partial reports whether n knows only jobs of a run that can run again: no
// event of the run itself has arrived.
func Partial(n notify.Notification) bool {
	if !Has(n) {
		return false
	}
	s, err := Read(n)
	return err == nil && s.Restarts && s.Run.Status == ""
}

func Read(n notify.Notification) (State, error) {
	var s State
	err := json.Unmarshal(n.State[StateKey], &s)
	return s, err
}

// Merge never regresses a run or job from completed to running/queued. Stage
// wins over timestamp because GitHub may deliver old events after completion.
// Equal-stage events use source timestamps, then a deterministic tie breaker.
func Merge(a, b State) State {
	restarts := a.Restarts || b.Restarts
	if restarts && newer(a.Run, b.Run) || !restarts && prefer(a.Run.Status, a.Run.Updated, a.Run, b.Run.Status, b.Run.Updated, b.Run) {
		a.Run, b.Run = b.Run, a.Run
	}
	r := b.Run
	fill := func(to *string, fallback string) {
		if *to == "" {
			*to = fallback
		}
	}
	fill(&r.Repo, a.Run.Repo)
	fill(&r.RepoURL, a.Run.RepoURL)
	fill(&r.Name, a.Run.Name)
	fill(&r.URL, a.Run.URL)
	fill(&r.Branch, a.Run.Branch)
	fill(&r.SHA, a.Run.SHA)
	fill(&r.Commit, a.Run.Commit)
	fill(&r.Actor, a.Run.Actor)
	fill(&r.ActorURL, a.Run.ActorURL)
	if r.Number == 0 {
		r.Number = a.Run.Number
	}
	r.Started = earliest(r.Started, a.Run.Started)
	fill(&r.CommitURL, a.Run.CommitURL)
	if len(r.Stages) == 0 {
		r.Stages = a.Run.Stages
	}
	jobs := make(map[string]Job, len(a.Jobs)+len(b.Jobs))
	for id, j := range a.Jobs {
		jobs[id] = j
	}
	for id, j := range b.Jobs {
		if old, ok := jobs[id]; ok {
			if restarts && newerJob(old, j) || !restarts && prefer(old.Status, jobTime(old), old, j.Status, jobTime(j), j) {
				old, j = j, old
			}
			fill(&j.Name, old.Name)
			fill(&j.URL, old.URL)
			j.Created = earliest(j.Created, old.Created)
			j.Started = earliest(j.Started, old.Started)
		}
		jobs[id] = j
	}
	merged := State{Run: r, Jobs: jobs}
	if restarts {
		merged.mergeRestarts(a, b)
	}
	return merged
}

func stage(status string) int {
	switch status {
	case "completed":
		return 3
	case "in_progress":
		return 2
	case "queued", "requested", "waiting", "pending", "manual":
		return 1
	}
	return 0
}

// prefer reports whether a wins over b; JSON struct encoding is stable.
func prefer(as string, at time.Time, a any, bs string, bt time.Time, b any) bool {
	if stage(as) != stage(bs) {
		return stage(as) > stage(bs)
	}
	if !at.Equal(bt) {
		return at.After(bt)
	}
	aj, _ := json.Marshal(a)
	bj, _ := json.Marshal(b)
	return string(aj) > string(bj)
}

func earliest(a, b time.Time) time.Time {
	if a.IsZero() || (!b.IsZero() && b.Before(a)) {
		return b
	}
	return a
}

func jobTime(j Job) time.Time {
	if !j.Completed.IsZero() {
		return j.Completed
	}
	if !j.Started.IsZero() {
		return j.Started
	}
	return j.Created
}

// MergeNotification retains current delivery context (language, routing notes).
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
	n.Notes = current.Notes
	return n, nil
}

func sortedJobs(s State) []Job {
	stages := make(map[string]int, len(s.Run.Stages))
	for i, name := range s.Run.Stages {
		stages[name] = i
	}
	jobs := make([]Job, 0, len(s.Jobs))
	for _, j := range s.Jobs {
		jobs = append(jobs, j)
	}
	sort.Slice(jobs, func(i, j int) bool {
		if a, b := stages[jobs[i].Stage], stages[jobs[j].Stage]; a != b {
			return a < b
		}
		if jobs[i].Name != jobs[j].Name {
			return jobs[i].Name < jobs[j].Name
		}
		return jobs[i].ID < jobs[j].ID
	})
	return jobs
}
