package max

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"testing"

	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/messenger"
	"GitHub-GitLab-Notifier/internal/notify"
)

func compact() notify.Notification {
	return notify.Notification{
		Compact: true, Heading: "🟣 Pull request merged",
		Item:  notify.Link{Text: "#12", URL: "https://github.com/octo/hello/pull/12"},
		Actor: notify.Link{Text: "@anna"}, Quote: "a <b>",
	}
}

func TestSendCompactReply(t *testing.T) {
	m, f := newFake(t)
	f.answer("POST /messages", `{"message":{"body":{"mid":"m1"}}}`)
	if _, err := m.Send(context.Background(), messenger.Target{ChatID: "1", ReplyTo: "42"}, "", i18n.EN, compact()); err != nil {
		t.Fatal(err)
	}
	body := f.last(t).Body
	want := `🟣 Pull request merged · <a href="https://github.com/octo/hello/pull/12">#12</a> — @anna` +
		"\n<blockquote>a &lt;b&gt;</blockquote>"
	if body["text"] != want {
		t.Errorf("text %q", body["text"])
	}
	if !reflect.DeepEqual(body["link"], map[string]any{"type": "reply", "mid": "42"}) {
		t.Errorf("link %+v", body["link"])
	}
}

func TestReplyToMissingMessage(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusNotFound} {
		testReplyToMissingMessage(t, status)
	}
}

func testReplyToMissingMessage(t *testing.T, status int) {
	m, f := newFake(t)
	f.answers["POST /messages"] = func(w http.ResponseWriter, r *http.Request) {
		if f.calls[len(f.calls)-1].Body["link"] != nil {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]string{"code": "proto.payload", "message": "no such message"})
			return
		}
		_, _ = io.WriteString(w, `{"message":{"body":{"mid":"m2"}}}`)
	}
	attempts, err := m.Send(context.Background(), messenger.Target{ChatID: "1", ReplyTo: "42"}, "", i18n.EN, compact())
	if err != nil || len(attempts) != 2 || attempts[1].MessageID != "m2" || len(f.all()) != 2 {
		t.Errorf("%d: %+v %v, %d calls", status, attempts, err, len(f.all()))
	}
}

func TestCompactWithoutActor(t *testing.T) {
	n := compact()
	n.Actor, n.Quote = notify.Link{}, ""
	if got := Render(i18n.EN, n).Text; got != `🟣 Pull request merged · <a href="https://github.com/octo/hello/pull/12">#12</a>` {
		t.Errorf("text %q", got)
	}
}
