package outbox

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"GitHub-GitLab-Notifier/internal/config"
	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/messenger"
	"GitHub-GitLab-Notifier/internal/messenger/telegram"
	"GitHub-GitLab-Notifier/internal/notify"
)

// This models a 20-job burst at the real Telegram HTTP boundary. The local
// API rejects edits less than one second apart; no live bot is contacted.
func TestTwentyJobBurstThroughTelegramDoesNotHitRateLimit(t *testing.T) {
	if err := i18n.Load("../../locales"); err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, messenger.Caps{Edit: true})
	var now, lastEdit atomic.Int64
	var edits, sends, limited atomic.Int32
	now.Store(e.now.UnixNano())
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			fmt.Fprint(w, `{"ok":true,"result":{"id":42,"is_bot":true,"first_name":"Test","username":"test_bot"}}`)
			return
		case strings.HasSuffix(r.URL.Path, "/editMessageText"):
			at := now.Load()
			if previous := lastEdit.Load(); previous != 0 && at-previous < int64(time.Second) {
				limited.Add(1)
				w.WriteHeader(429)
				fmt.Fprint(w, `{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":1}}`)
				return
			}
			lastEdit.Store(at)
			edits.Add(1)
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if !strings.Contains(fmt.Sprint(body["text"]), "progress-19") {
				t.Error("remote API did not receive the latest job snapshot")
			}
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			sends.Add(1)
		default:
			t.Errorf("unexpected API request %s", r.URL.Path)
		}
		fmt.Fprint(w, `{"ok":true,"result":{"message_id":1,"date":0,"chat":{"id":-1,"type":"supergroup"}}}`)
	}))
	t.Cleanup(api.Close)
	rich := false
	adapter, err := telegram.New(config.Telegram{Token: "123456:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", APIURL: api.URL, RichMessages: &rich}, i18n.EN, "test")
	if err != nil {
		t.Fatal(err)
	}
	e.o = New(e.store, map[string]messenger.Messenger{"telegram": adapter}, e.metrics, func() time.Time { return time.Unix(0, now.Load()) })
	e.snapshot(t, notify.Notification{Key: "run:1", Heading: "started"})
	e.drain()
	for i := 0; i < 20; i++ {
		e.snapshot(t, progress(i))
		e.drain()
		if i < 19 {
			e.now = e.now.Add(50 * time.Millisecond)
			now.Store(e.now.UnixNano())
		}
	}
	e.now = e.now.Add(2 * time.Second)
	now.Store(e.now.UnixNano())
	e.drain()
	// A terminal update skips the quiet window but must respect the last
	// edit's chat-rate deadline, even though the normal send bucket has burst.
	previousEdit := e.now
	e.now = e.now.Add(100 * time.Millisecond)
	now.Store(e.now.UnixNano())
	final := progress(19)
	final.Final = true
	e.snapshot(t, final)
	e.drain()
	if edits.Load() != 1 {
		t.Fatal("terminal snapshot burst past the edit rate")
	}
	e.now = previousEdit.Add(time.Second)
	now.Store(e.now.UnixNano())
	e.drain()
	if sends.Load() != 1 || edits.Load() != 2 || limited.Load() != 0 {
		t.Fatalf("sends=%d edits=%d 429s=%d", sends.Load(), edits.Load(), limited.Load())
	}
}
