package discord

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/messenger"
	"GitHub-GitLab-Notifier/internal/notify"
)

func TestNotificationSendAndEditReference(t *testing.T) {
	var paths []string
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body["embeds"] == nil || body["allowed_mentions"] == nil {
			t.Error("notification lost embeds or mention control")
		}
		_, _ = io.WriteString(w, `{"id":"42"}`)
	})
	d := newWithClient(c, "app", nil, i18n.EN)
	to := messenger.Target{ChatID: "20", ThreadID: "21"}
	atts, err := d.Send(context.Background(), to, "", i18n.EN, sample())
	if err != nil || atts[0].MessageID != "42" {
		t.Fatalf("send %+v %v", atts, err)
	}
	atts, err = d.EditNotification(context.Background(), to, messenger.MessageRef{ID: "42", Format: FormatEmbed}, i18n.EN, sample())
	if err != nil || atts[0].MessageID != "42" || len(paths) != 2 || paths[1] != "PATCH /channels/21/messages/42" {
		t.Fatalf("edit %v %+v %v", paths, atts, err)
	}
}

func TestEditNotificationClearsOldButtons(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if components, ok := body["components"].([]any); !ok || len(components) != 0 {
			t.Errorf("old buttons retained: %+v", body)
		}
		if content, exists := body["content"]; !exists || content != "" {
			t.Error("old content was not cleared")
		}
		_, _ = io.WriteString(w, `{"id":"42"}`)
	})
	d := newWithClient(c, "app", nil, i18n.EN)
	_, err := d.EditNotification(context.Background(), messenger.Target{ChatID: "20"}, messenger.MessageRef{ID: "42"}, i18n.EN, notify.Notification{Heading: "updated"})
	if err != nil {
		t.Fatal(err)
	}
}

func TestEditNotificationErrorClasses(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		want   messenger.Class
	}{
		{404, `{"code":10008,"message":"Unknown Message"}`, messenger.ClassMessageNotFound},
		{403, `{"code":50013,"message":"Missing Permissions"}`, messenger.ClassChatGone},
		{429, `{"retry_after":2}`, messenger.ClassRateLimited},
		{500, `{}`, messenger.ClassTemporary},
	} {
		d := failing(t, tc.status, tc.body)
		_, err := d.EditNotification(context.Background(), messenger.Target{ChatID: "20"}, messenger.MessageRef{ID: "42"}, i18n.EN, sample())
		if got := messenger.Classify(err); got != tc.want {
			t.Errorf("%d: %v, want %v (%v)", tc.status, got, tc.want, err)
		}
	}
}
