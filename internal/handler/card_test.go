package handler

import (
	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/livepr"
	"GitHub-GitLab-Notifier/internal/messenger/telegram"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func cardOf(t *testing.T, h CardHandler, payload string) (*Card, livepr.State) {
	t.Helper()
	c, err := h.Card(i18n.EN, []byte(payload))
	if err != nil {
		t.Fatal(err)
	}
	if c == nil {
		return nil, livepr.State{}
	}
	s, err := livepr.Read(c.Notification)
	if err != nil {
		t.Fatal(err)
	}
	return c, s
}

const (
	ghPR = `"pull_request":{"number":12,"title":"Dark mode","html_url":"https://github.com/octo/hello/pull/12",` +
		`"updated_at":"2026-12-24T10:00:00Z","user":{"login":"author","html_url":"https://github.com/author"}%s},` +
		`"repository":{"full_name":"octo/hello","html_url":"https://github.com/octo/hello"},` +
		`"sender":{"login":"actor","html_url":"https://github.com/actor"}`
	ghReview = `{"action":%q,"review":{"state":%q,"body":"text","html_url":"https://github.com/octo/hello/pull/12#r1",` +
		`"submitted_at":"2026-12-24T09:59:00Z","user":{"login":"Anna","html_url":"https://github.com/Anna"}},` + ghPR + `}`
	glMR = `{"user":{"username":"actor"},"project":{"path_with_namespace":"group/app","web_url":"https://gitlab.example.com/group/app"},` +
		`"object_attributes":{"iid":3,"title":"Viewer","url":"https://gitlab.example.com/group/app/-/merge_requests/3",` +
		`"updated_at":"2026-12-24 10:00:00 UTC","action":%q,"state":%q}}`
)

func TestCardActions(t *testing.T) {
	pull := func(action, extra string) string { return fmt.Sprintf(`{"action":%q,`+ghPR+`}`, action, extra) }
	review := func(action, state string) string { return fmt.Sprintf(ghReview, action, state, "") }
	mr := func(action, state string) string { return fmt.Sprintf(glMR, action, state) }
	gh, rv, gl := &GitHubPullRequestHandler{}, &GitHubPullRequestReviewHandler{}, &GitLabMergeRequestHandler{}

	for _, tc := range []struct {
		name       string
		h          CardHandler
		payload    string
		none       bool
		updateOnly bool
		heading    string
		reply      string
	}{
		{"opened", gh, pull("opened", `,"state":"open"`), false, false, "🟢 Open", ""},
		{"opened draft", gh, pull("opened", `,"state":"open","draft":true`), false, false, "📝 Draft", ""},
		{"closed", gh, pull("closed", `,"state":"closed"`), false, false, "🚫 Closed", i18n.MsgPRClosed},
		{"merged", gh, pull("closed", `,"state":"closed","merged":true`), false, false, "🟣 Merged", i18n.MsgPRMerged},
		{"merged_at", gh, pull("closed", `,"merged_at":"2026-12-24T10:00:00Z"`), false, false, "🟣 Merged", i18n.MsgPRMerged},
		{"reopened", gh, pull("reopened", `,"state":"open"`), false, false, "🟢 Open", i18n.MsgPRReopened},
		{"ready", gh, pull("ready_for_review", `,"state":"open"`), false, false, "🟢 Open", i18n.MsgPRReady},
		{"synchronize", gh, pull("synchronize", `,"state":"open"`), false, true, "🟢 Open", ""},
		{"edited", gh, pull("edited", `,"state":"closed"`), false, true, "🚫 Closed", ""},
		{"to draft", gh, pull("converted_to_draft", `,"state":"open","draft":true`), false, true, "📝 Draft", ""},
		{"labeled", gh, pull("labeled", ""), true, false, "", ""},
		{"review_requested", gh, pull("review_requested", ""), true, false, "", ""},
		{"approved", rv, review("submitted", "approved"), false, false, "🟢 Open", i18n.MsgReviewApproved},
		{"changes", rv, review("submitted", "changes_requested"), false, false, "🟢 Open", i18n.MsgReviewChangesRequested},
		{"commented", rv, review("submitted", "commented"), true, false, "", ""},
		{"dismissed", rv, review("dismissed", "dismissed"), false, true, "🟢 Open", ""},
		{"review edited", rv, review("edited", "approved"), true, false, "", ""},
		{"mr open", gl, mr("open", "opened"), false, false, "🟢 Open", ""},
		{"mr close", gl, mr("close", ""), false, false, "🚫 Closed", i18n.MsgMRClosed},
		{"mr merge", gl, mr("merge", ""), false, false, "🟣 Merged", i18n.MsgMRMerged},
		{"mr reopen", gl, mr("reopen", "opened"), false, false, "🟢 Open", i18n.MsgMRReopened},
		{"mr approved", gl, mr("approved", "opened"), false, false, "🟢 Open", i18n.MsgMRApproved},
		{"mr approval", gl, mr("approval", "opened"), false, true, "🟢 Open", ""},
		{"mr unapproved", gl, mr("unapproved", "merged"), false, true, "🟣 Merged", ""},
		{"mr unapproval", gl, mr("unapproval", "opened"), false, true, "🟢 Open", ""},
		{"mr update", gl, mr("update", "locked"), false, true, "🟢 Open", ""},
		{"mr other", gl, mr("something", "opened"), true, false, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := cardOf(t, tc.h, tc.payload)
			if (c == nil) != tc.none {
				t.Fatalf("card = %+v, want none = %v", c, tc.none)
			}
			if c == nil {
				return
			}
			if c.UpdateOnly != tc.updateOnly || c.Notification.Final == tc.updateOnly {
				t.Errorf("update only %v, final %v", c.UpdateOnly, c.Notification.Final)
			}
			if c.Notification.Heading != tc.heading || c.Notification.Key == "" {
				t.Errorf("heading %q, key %q", c.Notification.Heading, c.Notification.Key)
			}
			if (c.Reply != nil) != (tc.reply != "") {
				t.Fatalf("reply = %+v", c.Reply)
			}
			if c.Reply != nil && (c.Reply.Heading != i18n.T(i18n.EN, tc.reply) || !c.Reply.Compact || c.Reply.Key != "") {
				t.Errorf("reply %+v", c.Reply)
			}
		})
	}
}

func TestReviewCard(t *testing.T) {
	c, s := cardOf(t, &GitHubPullRequestReviewHandler{},
		fmt.Sprintf(ghReview, "submitted", "changes_requested", `,"state":"closed","merged_at":"2026-12-24T10:00:00Z"`))
	if s.PR.HasStats || s.PR.Status != livepr.Merged || s.PR.Author != "author" {
		t.Errorf("state %+v", s.PR)
	}
	r := s.Reviews["anna"]
	if r.Decision != livepr.ChangesRequested || r.Login != "Anna" || r.At.Minute() != 59 {
		t.Errorf("review %+v", r)
	}
	if c.Reply.Quote != "text" || c.Reply.Actor.Text != "@Anna" || c.Reply.Item.Text != "#12" ||
		c.Reply.Item.URL != "https://github.com/octo/hello/pull/12#r1" {
		t.Errorf("reply %+v", c.Reply)
	}

	_, s = cardOf(t, &GitHubPullRequestReviewHandler{}, fmt.Sprintf(ghReview, "dismissed", "dismissed", ""))
	if r := s.Reviews["anna"]; r.Decision != livepr.Dismissed || r.At.Minute() != 59 {
		t.Errorf("dismissed review %+v", r)
	}
}

func TestGitLabAuthorOnlyFromOpen(t *testing.T) {
	h := &GitLabMergeRequestHandler{}
	if _, s := cardOf(t, h, fmt.Sprintf(glMR, "open", "opened")); s.PR.Author != "actor" || !s.PR.MR {
		t.Errorf("open: %+v", s.PR)
	}
	c, s := cardOf(t, h, fmt.Sprintf(glMR, "merge", "merged"))
	if s.PR.Author != "" || c.Reply.Actor.Text != "@actor" {
		t.Errorf("merge: author %q, reply %+v", s.PR.Author, c.Reply)
	}
}

func TestCardNeedsKey(t *testing.T) {
	if c, _ := cardOf(t, &GitHubPullRequestHandler{}, `{"action":"opened","pull_request":{"number":1}}`); c != nil {
		t.Errorf("card without a repository: %+v", c)
	}
}

// TestCardGolden compares the card of every fixture that has one with
// <case>.card.golden; -update rewrites the files.
func TestCardGolden(t *testing.T) {
	seen := 0
	for _, h := range All() {
		ch, ok := h.(CardHandler)
		if !ok {
			continue
		}
		fixtures, err := filepath.Glob(filepath.Join(eventDir(h.GetEventType()), "*.json"))
		if err != nil {
			t.Fatal(err)
		}
		for _, fixture := range fixtures {
			payload, err := os.ReadFile(fixture)
			if err != nil {
				t.Fatal(err)
			}
			got := renderCardGolden(t, ch, payload)
			if got == nil {
				continue
			}
			seen++
			path := strings.TrimSuffix(fixture, ".json") + ".card.golden"
			if *update {
				if err := os.WriteFile(path, got, 0o644); err != nil {
					t.Fatal(err)
				}
				continue
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Errorf("%v (run: go test ./internal/handler -run TestCardGolden -update)", err)
				continue
			}
			if want = bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n")); !bytes.Equal(got, want) {
				t.Errorf("card differs from %s\n--- got ---\n%s\n--- want ---\n%s", path, got, want)
			}
		}
	}
	if seen == 0 {
		t.Error("no fixture has a card")
	}
}

func renderCardGolden(t *testing.T, h CardHandler, payload []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	for _, lang := range i18n.Supported {
		c, err := h.Card(lang, payload)
		if err != nil {
			t.Fatal(err)
		}
		if c == nil {
			return nil
		}
		rich := telegram.RenderRich(lang, c.Notification)
		if err := telegram.CheckRichHTML(rich); err != nil {
			t.Errorf("%s: invalid rich html: %v\n%s", lang, err, rich)
		}
		fmt.Fprintf(&b, "--- %s rich ---\n%s\n\n--- %s classic ---\n%s\n\n", lang, rich, lang, renderClassic(t, lang, c.Notification))
		if c.Reply != nil {
			fmt.Fprintf(&b, "--- %s reply ---\n%s\n\n", lang, renderClassic(t, lang, *c.Reply))
		}
	}
	return b.Bytes()
}

func TestGitLabPushResetsApprovals(t *testing.T) {
	payload := strings.Replace(fmt.Sprintf(glMR, "unapproved", "opened"), `"iid":3`,
		`"iid":3,"system":true,"system_action":"approvals_reset_on_push"`, 1)
	c, s := cardOf(t, &GitLabMergeRequestHandler{}, payload)
	if !s.Reset || !c.UpdateOnly || c.Reply != nil {
		t.Errorf("card %+v, state %+v", c, s)
	}
}

// GitLab 19.3 and later report a submitted review as an update of reviewers.
func TestGitLabReviewerStates(t *testing.T) {
	const anna = `[{"id":6,"username":"Anna","state":%q}]`
	for _, tc := range []struct {
		name, actor, was, now string
		want                  livepr.Decision
		reply                 bool
	}{
		{"requests changes", "Anna", "review_started", "requested_changes", livepr.ChangesRequested, true},
		{"was not a reviewer", "Anna", "", "requested_changes", livepr.ChangesRequested, true},
		{"added back by another person", "dev", "", "requested_changes", "", false},
		{"nothing new", "Anna", "requested_changes", "requested_changes", "", false},
		{"asked to review again", "dev", "requested_changes", "unreviewed", livepr.Withdrawn, false},
		{"approves after all", "Anna", "requested_changes", "approved", livepr.Approved, false},
		{"only comments", "Anna", "review_started", "reviewed", "", false},
	} {
		previous := "[]"
		if tc.was != "" {
			previous = fmt.Sprintf(anna, tc.was)
		}
		payload := strings.Replace(fmt.Sprintf(glMR, "update", "opened"), `{"user":{"username":"actor"}`,
			fmt.Sprintf(`{"user":{"username":%q},"changes":{"reviewers":{"previous":%s,"current":%s}}`,
				tc.actor, previous, fmt.Sprintf(anna, tc.now)), 1)
		c, s := cardOf(t, &GitLabMergeRequestHandler{}, payload)
		if got := s.Reviews["anna"].Decision; got != tc.want {
			t.Errorf("%s: decision %q, want %q", tc.name, got, tc.want)
		}
		if (c.Reply != nil) != tc.reply || c.UpdateOnly == tc.reply {
			t.Errorf("%s: reply %+v, update only %v", tc.name, c.Reply, c.UpdateOnly)
			continue
		}
		if tc.reply && (c.Reply.Heading != i18n.T(i18n.EN, i18n.MsgReviewChangesRequested) || c.Reply.Actor.Text != "@Anna") {
			t.Errorf("%s: reply %+v", tc.name, c.Reply)
		}
	}
}
