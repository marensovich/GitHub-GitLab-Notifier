package telegram

import (
	"context"
	"errors"
	"testing"

	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/messenger"
	"GitHub-GitLab-Notifier/internal/notify"
)

func TestNotificationSendReturnsIDAndActualFormat(t *testing.T) {
	b, _ := newSendBot(t, true, map[string][]string{"sendRichMessage": {apiError(400, "Bad Request: can't parse entities")}})
	attempts, err := b.Send(context.Background(), messenger.Target{ChatID: "-100"}, "rich", i18n.EN, sample())
	if err != nil || len(attempts) != 2 || attempts[1].MessageID != "1" || attempts[1].Format != notify.FormatClassic {
		t.Fatalf("fallback reference: %+v %v", attempts, err)
	}
}

func TestEditNotificationFormatsAndErrors(t *testing.T) {
	for _, tc := range []struct {
		name, format string
		replies      []string
		want         messenger.Class
		attempts     int
	}{
		{"classic", "classic", nil, messenger.ClassOK, 1},
		{"rich", "rich", nil, messenger.ClassOK, 1},
		{"not modified", "classic", []string{apiError(400, "Bad Request: message is not modified")}, messenger.ClassOK, 1},
		{"deleted", "rich", []string{apiError(400, "Bad Request: message to edit not found")}, messenger.ClassMessageNotFound, 1},
		{"forbidden", "classic", []string{apiError(403, "Forbidden: bot was kicked from the group chat")}, messenger.ClassChatGone, 1},
		{"rate limited", "classic", []string{`{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":3}}`}, messenger.ClassRateLimited, 1},
		{"rich fallback", "rich", []string{apiError(400, "Bad Request: can't parse entities"), okMessage}, messenger.ClassOK, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, api := newSendBot(t, true, map[string][]string{"editMessageText": tc.replies})
			atts, err := b.EditNotification(context.Background(), messenger.Target{ChatID: "-100", ThreadID: "5"}, messenger.MessageRef{ID: "42", Format: tc.format}, i18n.EN, sample())
			if messenger.Classify(err) != tc.want || len(atts) != tc.attempts {
				t.Fatalf("attempts=%+v err=%v", atts, err)
			}
			for _, call := range api.calls {
				if call.method != "editMessageText" || call.body["message_id"] != float64(42) || call.body["chat_id"] != float64(-100) {
					t.Errorf("edit request %+v", call)
				}
			}
			if tc.name == "rich" && api.calls[0].body["rich_message"] == nil {
				t.Error("rich content was not edited")
			}
			if tc.want == messenger.ClassOK && atts[len(atts)-1].MessageID != "42" {
				t.Error("successful edit lost message ID")
			}
			if tc.name == "deleted" && !errors.Is(err, messenger.ErrMessageNotFound) {
				t.Error("deleted rich message tried a content fallback")
			}
		})
	}
}
