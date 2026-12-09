package max

import (
	"context"
	"net/url"
	"testing"

	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/messenger"
	"GitHub-GitLab-Notifier/internal/notify"
)

func TestNotificationSendAndEditReference(t *testing.T) {
	m, api := newFake(t)
	api.answer("POST /messages", `{"message":{"body":{"mid":"max-42"}}}`)
	to := messenger.Target{ChatID: "-10"}
	atts, err := m.Send(context.Background(), to, "", i18n.EN, notify.Notification{Heading: "first"})
	if err != nil || atts[0].MessageID != "max-42" {
		t.Fatalf("send %+v %v", atts, err)
	}
	atts, err = m.EditNotification(context.Background(), to, messenger.MessageRef{ID: "max-42"}, i18n.EN, notify.Notification{Heading: "second"})
	if err != nil || atts[0].MessageID != "max-42" {
		t.Fatalf("edit %+v %v", atts, err)
	}
	calls := api.all()
	last := calls[len(calls)-1]
	query, _ := url.ParseQuery(last.Query)
	if last.Method != "PUT" || last.Path != "/messages" || query.Get("message_id") != "max-42" {
		t.Errorf("edit target %+v", last)
	}
	if attachments, ok := last.Body["attachments"].([]any); !ok || len(attachments) != 0 {
		t.Errorf("old buttons not cleared: %+v", last.Body)
	}
}

func TestEditNotificationErrorClasses(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		want   messenger.Class
	}{
		{404, `{"code":"not.found"}`, messenger.ClassMessageNotFound},
		{200, `{"success":false,"code":"message.not.found"}`, messenger.ClassMessageNotFound},
		{403, `{"code":"chat.denied"}`, messenger.ClassChatGone},
		{429, `{"message":"rate limit"}`, messenger.ClassRateLimited},
		{500, `{}`, messenger.ClassTemporary},
	} {
		m, api := newFake(t)
		api.status("PUT /messages", tc.status, tc.body)
		_, err := m.EditNotification(context.Background(), messenger.Target{ChatID: "-10"}, messenger.MessageRef{ID: "max-42"}, i18n.EN, notify.Notification{Heading: "updated"})
		if got := messenger.Classify(err); got != tc.want {
			t.Errorf("%d: got %v, want %v (%v)", tc.status, got, tc.want, err)
		}
	}
}
