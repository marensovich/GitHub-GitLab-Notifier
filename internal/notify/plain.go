package notify

import (
	"strings"
	"time"

	"GitHub-GitLab-Notifier/internal/i18n"
)

// PlainText renders a notification without messenger markup. Source text is
// kept literally; callers embedding it in HTML must escape it as ordinary text.
// Links keep their URLs, and all section items are included without the
// messenger-specific ClassicMax limit.
func PlainText(lang i18n.Lang, n Notification) string {
	var lines []string
	add := func(text string) {
		if text = strings.TrimSpace(text); text != "" {
			lines = append(lines, text)
		}
	}
	add(n.Emoji + " " + n.Heading)
	add(plainLink(n.Repo))
	add(plainLink(n.Item))
	for _, field := range n.Fields {
		var value strings.Builder
		for _, part := range field.Value {
			value.WriteString(plainLink(Link{Text: part.Text, URL: part.URL}))
		}
		if text := strings.TrimSpace(value.String()); text != "" {
			if label := strings.TrimSpace(field.Label); label != "" {
				text = label + ": " + text
			}
			add(text)
		}
	}
	for _, note := range n.Notes {
		add(note)
	}
	if actor := plainLink(n.Actor); actor != "" {
		add("👤 " + actor)
	}
	if !n.Time.IsZero() {
		add(n.Time.UTC().Format(time.RFC3339))
	}
	if strings.TrimSpace(n.Quote) != "" {
		lines = append(lines, "", strings.TrimSpace(n.Quote))
	}
	for _, section := range n.Sections {
		if len(section.Items) == 0 && section.More <= 0 {
			continue
		}
		lines = append(lines, "")
		add(section.Summary)
		for _, item := range section.Items {
			var text strings.Builder
			for _, part := range item {
				text.WriteString(plainLink(Link{Text: part.Text, URL: part.URL}))
			}
			if value := strings.TrimSpace(text.String()); value != "" {
				add("• " + value)
			}
		}
		if section.More > 0 {
			add(i18n.Tf(lang, i18n.MsgSectionMore, section.More))
		}
	}
	for _, button := range n.Buttons {
		add(plainLink(Link{Text: button.Label, URL: button.URL}))
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func plainLink(link Link) string {
	if link.URL == "" || link.URL == link.Text {
		return link.Text
	}
	if link.Text == "" {
		return link.URL
	}
	return link.Text + " (" + link.URL + ")"
}
