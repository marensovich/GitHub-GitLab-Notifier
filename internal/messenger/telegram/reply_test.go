package telegram

import (
	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/messenger"
	"GitHub-GitLab-Notifier/internal/notify"
	"context"
	"testing"
)

func compact() notify.Notification {
	return notify.Notification{
		Compact: true, Heading: "🟣 Pull request merged",
		Item:  notify.Link{Text: "#12", URL: "https://github.com/octo/hello/pull/12"},
		Actor: notify.Link{Text: "@anna", URL: "https://github.com/anna"}, Quote: "a <b>",
	}
}

func TestSendCompactReply(t *testing.T) {
	bot, fake := newSendBot(t, true, nil)
	attempts, err := bot.Send(context.Background(), messenger.Target{ChatID: "1", ThreadID: "7", ReplyTo: "42"}, "rich", i18n.EN, compact())
	if err != nil || len(attempts) != 1 || attempts[0].MessageID != "1" {
		t.Fatalf("%+v %v", attempts, err)
	}
	if len(fake.calls) != 1 || fake.calls[0].method != "sendMessage" {
		t.Fatalf("calls %+v", fake.calls)
	}
	body := fake.calls[0].body
	want := `🟣 Pull request merged · <a href="https://github.com/octo/hello/pull/12">#12</a> — <a href="https://github.com/anna">@anna</a>` +
		"\n<blockquote expandable>a &lt;b&gt;</blockquote>"
	if body["text"] != want {
		t.Errorf("text %q\nwant %q", body["text"], want)
	}
	reply, _ := body["reply_parameters"].(map[string]any)
	if reply["message_id"] != 42.0 || reply["allow_sending_without_reply"] != true || body["message_thread_id"] != 7.0 {
		t.Errorf("body %+v", body)
	}
}

func TestCompactWithoutActor(t *testing.T) {
	n := compact()
	n.Actor, n.Quote = notify.Link{}, ""
	if text, _ := RenderClassic(i18n.EN, n); text != `🟣 Pull request merged · <a href="https://github.com/octo/hello/pull/12">#12</a>` {
		t.Errorf("text %q", text)
	}
}
