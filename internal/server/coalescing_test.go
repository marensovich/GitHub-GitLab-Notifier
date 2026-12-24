package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/messenger"
	"GitHub-GitLab-Notifier/internal/messenger/fake"
	"GitHub-GitLab-Notifier/internal/outbox"
	"GitHub-GitLab-Notifier/internal/platform"
	"GitHub-GitLab-Notifier/storage"
)

func TestSharedWebhookRedeliveryRetriesLatestSnapshot(t *testing.T) {
	e := newEnv(t, Config{})
	e.m = fake.New("telegram", messenger.Caps{Edit: true})
	e.o = outbox.New(e.store, map[string]messenger.Messenger{"telegram": e.m}, nil, time.Now)
	e.srv.queue = e.o
	e.connect(t, e.chat(t, 200, "en"), "https://github.com/octo/hello", "secret")
	raw, err := os.ReadFile("../handler/testdata/github/workflow_run/success.json")
	must(t, err)
	var payload map[string]any
	must(t, json.Unmarshal(raw, &payload))
	run := payload["workflow_run"].(map[string]any)
	run["id"] = 42
	var firstBody string
	post := func(id, body string) int {
		headers := ghHeaders("workflow_run")
		headers["X-GitHub-Delivery"] = id
		headers["X-Hub-Signature-256"] = sign("secret", body)
		return e.postOnly(t, headers, body).Code
	}
	for i := 0; i < 3; i++ {
		if i == 2 {
			run["conclusion"] = "cancelled" // a failure would also queue a reply
			run["updated_at"] = "2026-10-30T10:03:00Z"
		}
		body, err := json.Marshal(payload)
		must(t, err)
		if i == 0 {
			firstBody = string(body)
		}
		if code := post(fmt.Sprintf("shared-%d", i), string(body)); code != 202 {
			t.Fatalf("webhook status %d", code)
		}
	}
	if pending, _, _ := e.store.OutboxCounts(); pending != 1 {
		t.Fatalf("pending=%d, want one shared snapshot", pending)
	}
	if code := post("shared-0", firstBody); code != 200 {
		t.Fatal("queued duplicate was not suppressed")
	}
	e.m.Fail(func(int, messenger.Target) error { return messenger.ErrRejected })
	e.o.Drain(context.Background())
	for i := 0; i < 3; i++ {
		if status, _, _ := e.store.DeliveryState(string(platform.GitHub), fmt.Sprintf("shared-%d", i)); status != storage.DeliveryFailed {
			t.Fatalf("shared-%d status=%q, want failed", i, status)
		}
	}
	e.m.Fail(nil)
	if code := post("shared-0", firstBody); code != 202 {
		t.Fatal("redelivery did not requeue the shared snapshot")
	}
	e.o.Drain(context.Background())
	if sent := e.m.SentList(); len(sent) != 1 || sent[0].N.Heading != i18n.T(i18n.EN, i18n.MsgCICancelled) {
		t.Fatalf("redelivery replayed obsolete content: %+v", sent)
	}
	for i := 0; i < 3; i++ {
		if status, _, _ := e.store.DeliveryState(string(platform.GitHub), fmt.Sprintf("shared-%d", i)); status != storage.DeliveryDelivered {
			t.Fatalf("shared-%d status=%q after retry, want delivered", i, status)
		}
	}
}
