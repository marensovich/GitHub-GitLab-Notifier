package livepr

import (
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/notify"
)

var (
	t0 = time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	t1 = t0.Add(time.Minute)
	t2 = t0.Add(2 * time.Minute)
)

func TestMain(m *testing.M) {
	if err := i18n.Load("../../locales"); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

func pr(status Status, at time.Time) State { return State{PR: PR{Status: status, Updated: at}} }

func review(login string, d Decision, at time.Time) State {
	s := pr(Open, at)
	s.Reviews = map[string]Review{login: {Login: login, Decision: d, At: at}}
	return s
}

func reduce(states ...State) State {
	var s State
	for _, next := range states {
		s = Merge(s, next)
	}
	return s
}

func TestMergeNewerWins(t *testing.T) {
	open, closed := pr(Open, t1), pr(Closed, t2)
	for _, order := range [][]State{{open, closed}, {closed, open}} {
		if got := reduce(order...).PR.Status; got != Closed {
			t.Errorf("status %q, want closed", got)
		}
	}
}

func TestMergeMergedIsTerminal(t *testing.T) {
	for _, order := range [][]State{
		{pr(Merged, t1), pr(Open, t2)},
		{pr(Merged, t1), pr(Closed, t1)},
		{pr(Closed, t1), pr(Merged, t1)},
	} {
		if got := reduce(order...).PR.Status; got != Merged {
			t.Errorf("status %q, want merged", got)
		}
	}
}

func TestMergeEqualTimesTakesArrival(t *testing.T) {
	if got := reduce(pr(Closed, t1), pr(Open, t1)).PR.Status; got != Open {
		t.Errorf("status %q, want open", got)
	}
}

func TestMergeKeepsMissingFacts(t *testing.T) {
	full := State{PR: PR{Status: Open, Updated: t1, Title: "Dark mode", Author: "dev", AuthorURL: "https://x/dev",
		HasStats: true, Additions: 120, Deletions: 8, Files: 5, Commits: 3}}
	bare := State{PR: PR{Status: Closed, Updated: t2}}
	for _, order := range [][]State{{full, bare}, {bare, full}} {
		got := reduce(order...).PR
		if got.Status != Closed || got.Title != "Dark mode" || got.Author != "dev" || got.AuthorURL != "https://x/dev" ||
			!got.HasStats || got.Additions != 120 || got.Deletions != 8 || got.Files != 5 || got.Commits != 3 {
			t.Errorf("lost facts: %+v", got)
		}
	}
}

func TestMergeReviews(t *testing.T) {
	yes, no := review("anna", Approved, t1), review("anna", ChangesRequested, t2)
	for _, order := range [][]State{{yes, no}, {no, yes}} {
		if got := reduce(order...).Reviews["anna"].Decision; got != ChangesRequested {
			t.Errorf("decision %q", got)
		}
	}
	if got := reduce(review("Anna", Approved, t1), no).Reviews; len(got) != 1 || got["anna"].Decision != ChangesRequested {
		t.Errorf("login case made two reviewers: %+v", got)
	}
	if got := reduce(review("anna", Withdrawn, t2), yes).Reviews["anna"].Decision; got != Withdrawn {
		t.Errorf("late approval revived a withdrawn review: %q", got)
	}
}

func sample() State {
	return State{
		PR: PR{Repo: "octo/hello", RepoURL: "https://github.com/octo/hello", Ref: "#12", Title: "Add dark mode",
			URL: "https://github.com/octo/hello/pull/12", FilesURL: "https://github.com/octo/hello/pull/12/files",
			Source: "feature", Target: "main", Author: "dev", AuthorURL: "https://github.com/dev", Status: Merged,
			HasStats: true, Additions: 120, Deletions: 30, Files: 5, Commits: 3, Updated: t2},
		Reviews: map[string]Review{
			"oleg": {Login: "oleg", URL: "https://r/2", Decision: ChangesRequested, At: t1},
			"anna": {Login: "anna", URL: "https://r/1", Decision: Approved, At: t1},
		},
	}
}

func text(ps []notify.Part) string {
	s := ""
	for _, p := range ps {
		s += p.Text
	}
	return s
}

func fieldOf(n notify.Notification, label string) *notify.Field {
	for i := range n.Fields {
		if n.Fields[i].Label == label {
			return &n.Fields[i]
		}
	}
	return nil
}

func TestRenderCard(t *testing.T) {
	n := Render(i18n.EN, "k", sample())
	if n.Key != "k" || n.Heading != "🟣 Merged" || n.Item.Text != "#12 Add dark mode" || n.Quote != "" ||
		n.Actor != (notify.Link{Text: "@dev", URL: "https://github.com/dev"}) {
		t.Fatalf("card %+v", n)
	}
	var labels []string
	for _, f := range n.Fields {
		labels = append(labels, f.Label)
	}
	if !reflect.DeepEqual(labels, []string{"Branches", "Changes", "Reviews"}) {
		t.Errorf("fields %v", labels)
	}
	reviews := fieldOf(n, "Reviews").Value
	if text(reviews) != "✅ @anna · ❌ @oleg" {
		t.Errorf("reviews %q", text(reviews))
	}
	var links []string
	for _, p := range reviews {
		if p.Kind == notify.KindLink {
			links = append(links, p.URL)
		}
	}
	if !reflect.DeepEqual(links, []string{"https://r/1", "https://r/2"}) {
		t.Errorf("review links %v", links)
	}
	if len(n.Buttons) != 2 || n.Buttons[0].Label != "Open PR" || n.Buttons[1].Label != "Files changed" {
		t.Errorf("buttons %+v", n.Buttons)
	}
	if got, err := Read(n); err != nil || !Has(n) || !reflect.DeepEqual(got, sample()) {
		t.Errorf("state %+v %v", got, err)
	}
}

func TestRenderMergeRequestButton(t *testing.T) {
	s := sample()
	s.PR.MR = true
	if n := Render(i18n.EN, "k", s); n.Buttons[0].Label != "Open MR" {
		t.Errorf("button %q", n.Buttons[0].Label)
	}
}

func TestRenderDraft(t *testing.T) {
	for status, want := range map[Status]string{Open: "📝 Draft", Closed: "🚫 Closed", Merged: "🟣 Merged"} {
		s := sample()
		s.PR.Status, s.PR.Draft = status, true
		if n := Render(i18n.EN, "k", s); n.Heading != want {
			t.Errorf("%s: %q, want %q", status, n.Heading, want)
		}
	}
	s := sample()
	s.PR.Status = Open
	if n := Render(i18n.RU, "k", s); n.Heading != "🟢 Открыт" {
		t.Errorf("open heading %q", n.Heading)
	}
}

func TestRenderHidesWithdrawn(t *testing.T) {
	s := sample()
	s.Reviews = map[string]Review{"anna": {Login: "anna", Decision: Withdrawn}}
	if f := fieldOf(Render(i18n.EN, "k", s), "Reviews"); f != nil {
		t.Errorf("reviews shown: %+v", f)
	}
}

func TestRenderCapsReviewers(t *testing.T) {
	s := sample()
	s.Reviews = map[string]Review{}
	for i := range 12 {
		login := fmt.Sprintf("user%02d", i)
		s.Reviews[login] = Review{Login: login, URL: "https://r", Decision: Approved}
	}
	value := fieldOf(Render(i18n.EN, "k", s), "Reviews").Value
	links := 0
	for _, p := range value {
		if p.Kind == notify.KindLink {
			links++
		}
	}
	if last := value[len(value)-1].Text; links != 10 || last != " · +2" {
		t.Errorf("%d links, ends with %q", links, last)
	}
}

func TestMergeNotificationKeepsDeliveryContext(t *testing.T) {
	old := Render(i18n.EN, "k", sample())
	old.Final = true
	current := Render(i18n.EN, "k", pr(Open, t0))
	current.Notes = []string{"note"}
	n, err := MergeNotification(old, current, i18n.RU)
	if err != nil || n.Heading != "🟣 Слит" || n.Final || len(n.Notes) != 1 || n.Key != "k" {
		t.Errorf("merged %+v %v", n, err)
	}
}

func TestMergeResetWithdrawsEarlierReviews(t *testing.T) {
	reset := pr(Open, t2)
	reset.Reset = true
	stored := reduce(review("anna", Approved, t1), review("oleg", Approved, t2))
	got := reduce(stored, reset)
	if got.Reviews["anna"].Decision != Withdrawn || got.Reviews["oleg"].Decision != Withdrawn {
		t.Errorf("reviews kept after a reset: %+v", got.Reviews)
	}
	if got = reduce(got, review("anna", Approved, t2)); got.Reviews["anna"].Decision != Approved || got.Reset {
		t.Errorf("approval after the reset is lost: %+v", got)
	}
}

// A review event inherits the counts, but it does not make them newer.
func TestMergeLateCountsReplaceInheritedOnes(t *testing.T) {
	counts := func(additions int, at time.Time) State {
		return State{PR: PR{Status: Open, Updated: at, HasStats: true, Additions: additions}}
	}
	late := reduce(counts(10, t0), review("anna", Approved, t2), counts(120, t1))
	if late.PR.Additions != 120 || !late.PR.Updated.Equal(t2) {
		t.Errorf("late counts lost: %+v", late.PR)
	}
	if got := reduce(late, counts(50, t0)).PR.Additions; got != 120 {
		t.Errorf("older counts won: %d", got)
	}
}

func TestMergeDismissalIsAboutOneReview(t *testing.T) {
	first, second := review("anna", ChangesRequested, t1), review("anna", Approved, t2)
	for _, order := range [][]State{
		{first, second, review("anna", Dismissed, t1)},
		{first, review("anna", Dismissed, t1), second},
	} {
		if got := reduce(order...).Reviews["anna"].Decision; got != Approved {
			t.Errorf("dismissing the old review left %q", got)
		}
	}
	for _, order := range [][]State{{second, review("anna", Dismissed, t2)}, {review("anna", Dismissed, t2), second}} {
		if got := reduce(order...).Reviews["anna"].Decision; got != Dismissed {
			t.Errorf("dismissed review is %q", got)
		}
	}
}

// Discord allows 1024 characters in a field, links included.
func TestRenderLongReviewLinksKeepTheCount(t *testing.T) {
	s := sample()
	s.Reviews = map[string]Review{}
	for i := range 12 {
		login := fmt.Sprintf("developer%02d", i)
		s.Reviews[login] = Review{Login: login, Decision: Approved,
			URL: "https://github.com/some-organization/a-rather-long-repository-name/pull/1234#pullrequestreview-1234567890"}
	}
	value := fieldOf(Render(i18n.EN, "k", s), "Reviews").Value
	size, links := 0, 0
	for _, p := range value {
		size += len(p.Text)
		if p.Kind == notify.KindLink {
			links++
			size += len(p.URL) + len("[]()")
		}
	}
	if last := value[len(value)-1].Text; size > 1024 || links == 0 || last != fmt.Sprintf(" · +%d", 12-links) {
		t.Errorf("%d characters, %d links, ends with %q", size, links, last)
	}
}

// GitLab drops approvals after a push, but requested changes stay.
func TestMergeResetKeepsRequestedChanges(t *testing.T) {
	reset := pr(Open, t2)
	reset.Reset = true
	if got := reduce(review("anna", ChangesRequested, t1), reset).Reviews["anna"].Decision; got != ChangesRequested {
		t.Errorf("decision %q", got)
	}
}
