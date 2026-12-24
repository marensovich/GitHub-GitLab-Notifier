package liveci

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/notify"
)

func failed(conclusion string) bool {
	switch conclusion {
	case "failure", "failed", "timed_out", "startup_failure", "action_required":
		return true
	}
	return false
}

func status(status, conclusion string) (string, notify.Style) {
	if status == "manual" {
		return i18n.MsgCIManual, notify.StyleDefault
	}
	if status != "completed" {
		if status == "in_progress" {
			return i18n.MsgCIRunning, notify.StylePrimary
		}
		return i18n.MsgCIQueued, notify.StyleDefault
	}
	if failed(conclusion) {
		return i18n.MsgCIFailed, notify.StyleDanger
	}
	switch conclusion {
	case "success":
		return i18n.MsgCISuccess, notify.StyleSuccess
	case "cancelled", "canceled":
		return i18n.MsgCICancelled, notify.StyleDefault
	case "skipped":
		return i18n.MsgCISkipped, notify.StyleDefault
	default:
		return i18n.MsgCICompleted, notify.StyleDefault
	}
}

func duration(d time.Duration) string {
	d = d.Round(time.Second)
	h, m, s := int(d/time.Hour), int(d%time.Hour/time.Minute), int(d%time.Minute/time.Second)
	if h > 0 {
		return fmt.Sprintf("%dh %dm %ds", h, m, s)
	}
	if m > 0 {
		return fmt.Sprintf("%dm %ds", m, s)
	}
	return fmt.Sprintf("%ds", s)
}

func Render(lang i18n.Lang, key string, s State) notify.Notification {
	r := s.Run
	jobs := sortedJobs(s)
	viewStatus := r.Status
	if viewStatus != "completed" {
		for _, j := range jobs {
			if j.Status == "in_progress" || stage(j.Status) > 2 && viewStatus != "manual" {
				viewStatus = "in_progress"
				break
			}
		}
	}
	heading, style := status(viewStatus, r.Conclusion)
	encoded, _ := json.Marshal(s)
	n := notify.Notification{Key: key, State: map[string]json.RawMessage{StateKey: encoded}, Final: r.Status == "completed",
		Heading: i18n.T(lang, heading), Repo: notify.Link{Text: r.Repo, URL: r.RepoURL},
		Item: notify.Link{Text: r.Name, URL: r.URL}, Time: r.Updated,
		Buttons: []notify.Button{{Label: i18n.T(lang, i18n.MsgBtnOpenRun), URL: r.URL, Style: style}},
	}
	if r.Number > 0 {
		n.Item.Text = fmt.Sprintf("#%d %s", r.Number, r.Name)
	}
	if r.Actor != "" {
		n.Actor = notify.Link{Text: "@" + r.Actor, URL: r.ActorURL}
	}
	field := func(label string, value ...notify.Part) {
		n.Fields = append(n.Fields, notify.Field{Label: i18n.T(lang, label), Value: value})
	}
	if r.Branch != "" {
		parts := []notify.Part{notify.C(r.Branch)}
		if r.SHA != "" {
			sha := r.SHA
			if len(sha) > 7 {
				sha = sha[:7]
			}
			commitURL := r.CommitURL
			if commitURL == "" {
				commitURL = r.RepoURL + "/commit/" + r.SHA
			}
			parts = append(parts, notify.T(" · "), notify.L(sha, commitURL))
		}
		field(i18n.MsgFieldBranch, parts...)
	}
	if msg := strings.SplitN(r.Commit, "\n", 2)[0]; msg != "" {
		if utf8.RuneCountInString(msg) > 70 {
			msg = string([]rune(msg)[:69]) + "…"
		}
		field(i18n.MsgFieldCommit, notify.T(msg))
	}
	if r.Status == "completed" && r.Duration > 0 {
		field(i18n.MsgFieldDuration, notify.T(duration(time.Duration(r.Duration)*time.Second)))
	} else if r.Status == "completed" && !r.Started.IsZero() && r.Updated.After(r.Started) {
		field(i18n.MsgFieldDuration, notify.T(duration(r.Updated.Sub(r.Started))))
	}
	if len(jobs) > 0 {
		section := notify.Section{Summary: i18n.T(lang, i18n.MsgCIJobs), ClassicMax: 10}
		for _, j := range jobs {
			label, _ := status(j.Status, j.Conclusion)
			parts := []notify.Part{notify.L(j.Name, j.URL), notify.T(" — " + i18n.T(lang, label))}
			if j.Status == "completed" && !j.Started.IsZero() && j.Completed.After(j.Started) {
				parts = append(parts, notify.T(" · "+duration(j.Completed.Sub(j.Started))))
			}
			if failed(j.Conclusion) && j.AllowFailure {
				parts = append(parts, notify.T(i18n.T(lang, i18n.MsgCIAllowedFailure)))
			}
			section.Items = append(section.Items, parts)
			if failed(j.Conclusion) && !j.AllowFailure && len(n.Buttons) == 1 {
				n.Buttons = append(n.Buttons, notify.Button{Label: i18n.T(lang, i18n.MsgBtnFailedJob), URL: j.URL, Style: notify.StyleDanger})
			}
		}
		n.Sections = append(n.Sections, section)
	}
	return n
}
