package discord

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/messenger"
	"GitHub-GitLab-Notifier/internal/notify"
)

func compact() notify.Notification {
	return notify.Notification{
		Compact: true, Heading: "🟣 Pull request merged",
		Item:  notify.Link{Text: "#12", URL: "https://github.com/octo/hello/pull/12"},
		Actor: notify.Link{Text: "@anna", URL: "https://github.com/anna"}, Quote: "a\n# b",
	}
}

func TestSendCompactReply(t *testing.T) {
	e := newEnv(t)
	if _, err := e.d.Send(context.Background(), messenger.Target{ChatID: "10", ReplyTo: "42"}, "", i18n.EN, compact()); err != nil {
		t.Fatal(err)
	}
	body := e.api.one(t, "POST", "/channels/10/messages").Body
	want := "🟣 Pull request merged · [#12](https://github.com/octo/hello/pull/12) — [@anna](https://github.com/anna)\n> a\n> \\# b"
	if body["content"] != want || body["embeds"] != nil {
		t.Errorf("body %+v", body)
	}
	if ref := body["message_reference"]; !reflect.DeepEqual(ref, map[string]any{"message_id": "42", "fail_if_not_exists": false}) {
		t.Errorf("reference %+v", ref)
	}
	if body["allowed_mentions"] == nil {
		t.Error("allowed_mentions missing")
	}
	// Links in the content would otherwise unfurl into a preview.
	if body["flags"] != 4.0 {
		t.Errorf("flags %v", body["flags"])
	}
}

func TestCompactFitsContent(t *testing.T) {
	n := compact()
	n.Actor, n.Quote = notify.Link{}, strings.Repeat("*", 5000)
	m := Render(i18n.EN, n)
	if err := CheckLimits(m); err != nil {
		t.Error(err)
	}
	if line, _, _ := strings.Cut(m.Content, "\n"); line != "🟣 Pull request merged · [#12](https://github.com/octo/hello/pull/12)" {
		t.Errorf("line %q", line)
	}
}
