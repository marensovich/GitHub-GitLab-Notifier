package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"GitHub-GitLab-Notifier/internal/config"
	"GitHub-GitLab-Notifier/internal/dispatcher"
	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/messenger"
	"GitHub-GitLab-Notifier/internal/messenger/telegram"
	"GitHub-GitLab-Notifier/internal/outbox"
	"GitHub-GitLab-Notifier/storage"
)

// TestKeyedWebhookLifecycle uses the production Telegram adapter to verify
// handler keys, remote IDs and durable references across the whole pipeline.
func TestKeyedWebhookLifecycle(t *testing.T) {
	var mu sync.Mutex
	sends, edits := 0, []int{}
	deleted := false
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/getMe") {
			fmt.Fprint(w, `{"ok":true,"result":{"id":42,"is_bot":true,"first_name":"Bot","username":"test_bot"}}`)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		mu.Lock()
		defer mu.Unlock()
		id := 0
		switch {
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			sends++
			id = 99 + sends
		case strings.HasSuffix(r.URL.Path, "/editMessageText"):
			id = int(body["message_id"].(float64))
			edits = append(edits, id)
			if deleted {
				w.WriteHeader(400)
				fmt.Fprint(w, `{"ok":false,"error_code":400,"description":"Bad Request: message to edit not found"}`)
				return
			}
		default:
			t.Errorf("unexpected API request %s", r.URL.Path)
		}
		fmt.Fprintf(w, `{"ok":true,"result":{"message_id":%d,"date":0,"chat":{"id":-100,"type":"supergroup"}}}`, id)
	}))
	t.Cleanup(api.Close)
	rich := false
	adapter, err := telegram.New(config.Telegram{Token: "123456:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", APIURL: api.URL, RichMessages: &rich}, i18n.EN, "test")
	must(t, err)
	path := filepath.Join(t.TempDir(), "notifier.db")
	store, err := storage.Open(path)
	must(t, err)
	t.Cleanup(func() { store.Close() })
	d, err := store.EnsureDestination("telegram", "-100", storage.Destination{Language: "en", Format: "classic"})
	must(t, err)
	e := &env{store: store}
	e.connect(t, d, "https://github.com/octo/hello", "secret")
	clock := time.Now()
	wire := func() {
		e.store = store
		e.o = outbox.New(store, map[string]messenger.Messenger{"telegram": adapter}, nil, func() time.Time { return clock })
		e.srv = New(Config{DefaultLang: i18n.EN}, dispatcher.NewDispatcher(i18n.EN, false), store, e.o)
	}
	wire()
	raw, err := os.ReadFile("../handler/testdata/github/workflow_run/success.json")
	must(t, err)
	var payload map[string]any
	must(t, json.Unmarshal(raw, &payload))
	run := payload["workflow_run"].(map[string]any)
	run["id"], run["run_attempt"] = 42, 1
	post := func(delivery string) {
		t.Helper()
		clock = clock.Add(time.Second)
		body, err := json.Marshal(payload)
		must(t, err)
		headers := ghHeaders("workflow_run")
		headers["X-GitHub-Delivery"] = delivery
		headers["X-Hub-Signature-256"] = sign("secret", string(body))
		if rec := e.post(t, headers, string(body)); rec.Code != 202 {
			t.Fatalf("webhook %d: %s", rec.Code, rec.Body)
		}
	}
	post("first")
	run["conclusion"] = "failure"
	post("updated")
	mu.Lock()
	deleted = true
	mu.Unlock()
	post("deleted")
	mu.Lock()
	deleted = false
	mu.Unlock()
	must(t, store.Close())
	store, err = storage.Open(path)
	must(t, err)
	wire()
	run["conclusion"] = "success"
	post("restarted")
	run["run_attempt"] = 2
	post("rerun")
	mu.Lock()
	defer mu.Unlock()
	if sends != 3 || fmt.Sprint(edits) != "[100 100 101]" {
		t.Fatalf("sends=%d edits=%v", sends, edits)
	}
	for key, id := range map[string]string{"github:github.com/octo/hello:run:42:1": "101", "github:github.com/octo/hello:run:42:2": "102"} {
		ref, err := store.MessageFor(d.ID, key)
		if err != nil || ref == nil || ref.MessageID != id {
			t.Errorf("key %s: %+v %v", key, ref, err)
		}
	}
}
