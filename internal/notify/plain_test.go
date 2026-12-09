package notify

import (
	"os"
	"strings"
	"testing"
	"time"

	"GitHub-GitLab-Notifier/internal/i18n"
)

func TestMain(m *testing.M) {
	if err := i18n.Load("../../locales"); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

func TestPlainText(t *testing.T) {
	n := Notification{
		Emoji: "🚀", Heading: "New push",
		Repo: Link{Text: "acme/api", URL: "https://github.com/acme/api"},
		Item: Link{Text: "main"},
		Fields: []Field{
			{Label: "Changes", Value: []Part{B("bold"), T(" & "), C("<code>"), T(" "), L("commit", "https://example.com/commit")}},
			{Label: "Empty", Value: []Part{T("  ")}},
		},
		Notes: []string{"A note"}, Actor: Link{Text: "octo"},
		Time:     time.Date(2026, 12, 9, 15, 0, 0, 0, time.FixedZone("MSK", 3*60*60)),
		Quote:    "Literal <script> & text\nsecond line",
		Sections: []Section{{Summary: "Files", Items: [][]Part{{C("a.go")}, {T("b.go")}}, More: 2, ClassicMax: 1}},
		Buttons:  []Button{{Label: "Open", URL: "https://example.com"}},
	}
	want := "🚀 New push\nacme/api (https://github.com/acme/api)\nmain\n" +
		"Changes: bold & <code> commit (https://example.com/commit)\nA note\n👤 octo\n2026-12-09T12:00:00Z\n\n" +
		"Literal <script> & text\nsecond line\n\nFiles\n• a.go\n• b.go\n" +
		i18n.Tf(i18n.EN, i18n.MsgSectionMore, 2) + "\nOpen (https://example.com)"
	if got := PlainText(i18n.EN, n); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	ru := PlainText(i18n.RU, n)
	if !strings.Contains(ru, i18n.Tf(i18n.RU, i18n.MsgSectionMore, 2)) {
		t.Error("omitted items are not localized")
	}
}

func TestPlainTextEmptyAndBareLinks(t *testing.T) {
	if got := PlainText(i18n.EN, Notification{}); got != "" {
		t.Errorf("empty notification = %q", got)
	}
	n := Notification{
		Repo:     Link{URL: "https://example.com/repo"},
		Item:     Link{Text: "https://example.com/item", URL: "https://example.com/item"},
		Sections: []Section{{Summary: "Empty"}},
	}
	if got := PlainText(i18n.EN, n); got != "https://example.com/repo\nhttps://example.com/item" {
		t.Errorf("bare links = %q", got)
	}
}
