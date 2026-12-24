package livepr

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/notify"
)

// A card lists reviewers by name up to these limits and counts the rest.
// maxReviewSize keeps the field with its links within Discord's 1024
// characters.
const (
	maxReviewers  = 10
	maxReviewSize = 900
)

func heading(pr PR) string {
	switch {
	case pr.Status == Merged:
		return i18n.MsgPRStatusMerged
	case pr.Status == Closed:
		return i18n.MsgPRStatusClosed
	case pr.Draft:
		return i18n.MsgPRStatusDraft
	}
	return i18n.MsgPRStatusOpen
}

// Render builds the card of a request.
func Render(lang i18n.Lang, key string, s State) notify.Notification {
	pr := s.PR
	encoded, _ := json.Marshal(s)
	n := notify.Notification{
		Key: key, State: map[string]json.RawMessage{StateKey: encoded},
		Heading: i18n.T(lang, heading(pr)),
		Repo:    notify.Link{Text: pr.Repo, URL: pr.RepoURL},
		Item:    notify.Link{Text: strings.TrimSpace(pr.Ref + " " + pr.Title), URL: pr.URL},
		Time:    pr.Updated,
	}
	if pr.Author != "" {
		n.Actor = notify.Link{Text: "@" + pr.Author, URL: pr.AuthorURL}
	}
	field := func(label string, value ...notify.Part) {
		n.Fields = append(n.Fields, notify.Field{Label: i18n.T(lang, label), Value: value})
	}
	if pr.Source != "" && pr.Target != "" {
		field(i18n.MsgFieldBranches, notify.C(pr.Source), notify.T(" → "), notify.C(pr.Target))
	}
	if pr.HasStats {
		field(i18n.MsgFieldChanges, notify.B(fmt.Sprintf("+%d", pr.Additions)), notify.T(" / "),
			notify.B(fmt.Sprintf("−%d", pr.Deletions)), notify.T(i18n.Tf(lang, i18n.MsgChangesTail, pr.Files, pr.Commits)))
	}
	if value := reviewParts(s.Reviews); len(value) > 0 {
		field(i18n.MsgFieldReviews, value...)
	}

	open := i18n.MsgBtnOpenPR
	if pr.MR {
		open = i18n.MsgBtnOpenMR
	}
	n.Buttons = []notify.Button{{Label: i18n.T(lang, open), URL: pr.URL, Style: notify.StylePrimary}}
	if pr.FilesURL != "" {
		n.Buttons = append(n.Buttons, notify.Button{Label: i18n.T(lang, i18n.MsgBtnFiles), URL: pr.FilesURL})
	}
	return n
}

func reviewParts(reviews map[string]Review) []notify.Part {
	var shown []Review
	for _, r := range reviews {
		if r.Decision == Approved || r.Decision == ChangesRequested {
			shown = append(shown, r)
		}
	}
	sort.Slice(shown, func(i, j int) bool { return strings.ToLower(shown[i].Login) < strings.ToLower(shown[j].Login) })
	more, size := 0, 0
	for i, r := range shown {
		size += utf8.RuneCountInString(r.Login) + utf8.RuneCountInString(r.URL) + len(" · ✅ [@]()")
		if i == maxReviewers || size > maxReviewSize {
			more = len(shown) - i
			shown = shown[:i]
			break
		}
	}
	var parts []notify.Part
	for i, r := range shown {
		mark := "✅ "
		if r.Decision == ChangesRequested {
			mark = "❌ "
		}
		if i > 0 {
			mark = " · " + mark
		}
		parts = append(parts, notify.T(mark), notify.L("@"+r.Login, r.URL))
	}
	if more > 0 {
		parts = append(parts, notify.T(fmt.Sprintf(" · +%d", more)))
	}
	return parts
}
