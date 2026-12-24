package liveci

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// newer reports whether run a is more recent than b, for runs that restart.
// The later event wins; the finished one does at equal times.
func newer(a, b Run) bool {
	if !a.Updated.Equal(b.Updated) {
		return a.Updated.After(b.Updated)
	}
	if stage(a.Status) != stage(b.Status) {
		return stage(a.Status) > stage(b.Status)
	}
	if (a.Status == "manual") != (b.Status == "manual") {
		return a.Status == "manual"
	}
	return larger(a, b)
}

// newerJob does the same for two events of one job. A job runs once, so its
// progress never goes back, but a skipped job may still be run by a retry.
func newerJob(a, b Job) bool {
	rank := func(j Job) int {
		if j.Conclusion == "skipped" {
			return stage("queued")
		}
		return stage(j.Status)
	}
	if rank(a) != rank(b) {
		return rank(a) > rank(b)
	}
	if !a.Seen.Equal(b.Seen) {
		return a.Seen.After(b.Seen)
	}
	if (a.Status == "manual") != (b.Status == "manual") {
		return a.Status == "manual" // it was reported as queued before
	}
	return larger(a, b)
}

// larger is an arbitrary but stable choice between equally recent values.
func larger(a, b any) bool {
	aj, _ := json.Marshal(a)
	bj, _ := json.Marshal(b)
	return string(aj) > string(bj)
}

// mergeRestarts finishes merging a and b into s: it keeps the newest of the
// jobs that repeat each other, runs a finished run again when a job started
// after it, and remembers the result before the current one.
func (s *State) mergeRestarts(a, b State) {
	s.Restarts = true
	type place struct{ stage, name string }
	newest := map[place]int64{}
	for _, j := range s.Jobs {
		if p := (place{j.Stage, j.Name}); j.ID > newest[p] {
			newest[p] = j.ID
		}
	}
	for id, j := range s.Jobs {
		if j.ID < newest[place{j.Stage, j.Name}] {
			delete(s.Jobs, id)
		}
	}

	results := []Result{a.Last, b.Last}
	for _, r := range []Run{a.Run, b.Run} {
		if r.Status == "completed" {
			results = append(results, Result{r.Conclusion, r.Updated})
		}
	}
	if s.Run.Status == "completed" {
		if restarted := s.restartedAt(); !restarted.IsZero() {
			s.Run.Status, s.Run.Conclusion, s.Run.Updated, s.Run.Duration = "in_progress", "", restarted, 0
		}
	}
	for _, r := range results {
		if (r.Conclusion == "success" || failed(r.Conclusion)) && r.Updated.Before(s.Run.Updated) && r.Updated.After(s.Last.Updated) {
			s.Last = r
		}
	}
}

// restartedAt is when the first job after the end of the run started or was
// queued, zero when none did. When a job finished says nothing: clocks of the
// servers that finish the job and the run differ.
func (s *State) restartedAt() time.Time {
	var first time.Time
	for _, j := range s.Jobs {
		t := j.Started
		switch {
		case j.Status == "queued":
			t = j.Created
		case j.Status == "manual", j.Conclusion == "skipped", j.Conclusion == "canceled":
			continue
		}
		if t.After(s.Run.Updated) {
			first = earliest(first, t)
		}
	}
	return first
}

// NewResult reports whether an event that turned before (nil for none) into
// after gave the run a result worth telling: it failed, or it passed after a
// failure.
func NewResult(before *State, after State) bool {
	r := after.Run
	if r.Status != "completed" {
		return false
	}
	if before != nil && before.Run.Status == "completed" && before.Run.Conclusion == r.Conclusion && before.Run.Updated.Equal(r.Updated) {
		return false
	}
	return failed(r.Conclusion) || r.Conclusion == "success" && failed(after.Last.Conclusion)
}

// FailedJobs names the jobs that failed the run, in the order they are listed.
func FailedJobs(s State) []string {
	var names []string
	for _, j := range sortedJobs(s) {
		if failed(j.Conclusion) && !j.AllowFailure {
			names = append(names, j.Name)
		}
	}
	return names
}

// maxFailedJobs is how many failed jobs a reply names.
const maxFailedJobs = 5

// FailedJobsText is the list of failed jobs for a reply, "" for none.
func FailedJobsText(s State) string {
	names := FailedJobs(s)
	if more := len(names) - maxFailedJobs; more > 0 {
		names = append(names[:maxFailedJobs], fmt.Sprintf("+%d", more))
	}
	return strings.Join(names, ", ")
}
