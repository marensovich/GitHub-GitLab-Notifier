package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"GitHub-GitLab-Notifier/internal/config"
	"GitHub-GitLab-Notifier/internal/dispatcher"
	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/messenger"
	"GitHub-GitLab-Notifier/internal/messenger/discord"
	maxmessenger "GitHub-GitLab-Notifier/internal/messenger/max"
	"GitHub-GitLab-Notifier/internal/messenger/telegram"
	"GitHub-GitLab-Notifier/internal/outbox"
	"GitHub-GitLab-Notifier/storage"
)

// TestRealAdaptersFanOut exercises one signed webhook through the dispatcher,
// persistent outbox and all three production HTTP adapters. Only their remote
// APIs are replaced. This test must stay serial: Discord's fixed API hostname
// is redirected through the process-wide default transport.
func TestRealAdaptersFanOut(t *testing.T) {
	type sent struct {
		path  string
		query url.Values
		body  map[string]any
	}
	var mu sync.Mutex
	var messages []sent
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			_, _ = w.Write([]byte(`{"ok":true,"result":{"id":42,"is_bot":true,"first_name":"Notifier","username":"notifier_bot"}}`))
		case r.URL.Path == "/api/v10/users/@me":
			_, _ = w.Write([]byte(`{"id":"42","username":"notifier_bot"}`))
		case r.URL.Path == "/me":
			_, _ = w.Write([]byte(`{"user_id":42,"is_bot":true,"username":"notifier_bot"}`))
		case strings.HasSuffix(r.URL.Path, "/sendMessage"), r.URL.Path == "/api/v10/channels/21/messages", r.URL.Path == "/messages":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode %s: %v", r.URL.Path, err)
			}
			mu.Lock()
			messages = append(messages, sent{r.URL.Path, r.URL.Query(), body})
			mu.Unlock()
			switch {
			case strings.HasSuffix(r.URL.Path, "/sendMessage"):
				_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":1,"date":0,"chat":{"id":-1001,"type":"supergroup"}}}`))
			case r.URL.Path == "/messages":
				_, _ = w.Write([]byte(`{"message":{"body":{"mid":"max-1"}}}`))
			default:
				_, _ = w.Write([]byte(`{"id":"discord-1"}`))
			}
		default:
			t.Errorf("unexpected API request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(api.Close)
	transport := api.Client().Transport.(*http.Transport).Clone()
	// The certificate is trusted, and its name is verified even when the
	// Discord adapter addresses discord.com rather than the test listener.
	transport.TLSClientConfig.ServerName = api.Certificate().DNSNames[0]
	transport.Proxy = nil
	dialer := &net.Dialer{Timeout: 2 * time.Second}
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != "discord.com:443" && addr != api.Listener.Addr().String() {
			return nil, fmt.Errorf("unexpected external address %s", addr)
		}
		return dialer.DialContext(ctx, network, api.Listener.Addr().String())
	}
	previous := http.DefaultTransport
	http.DefaultTransport = transport
	t.Cleanup(func() {
		http.DefaultTransport = previous
		transport.CloseIdleConnections()
	})

	rich := false
	tg, err := telegram.New(config.Telegram{Token: "123456:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", APIURL: api.URL, RichMessages: &rich}, i18n.EN, "test")
	must(t, err)
	dc, err := discord.New(config.Discord{Token: "discord-test-token", ApplicationID: "42", PublicKey: strings.Repeat("00", 32)}, i18n.EN, "test")
	must(t, err)
	mx, err := maxmessenger.New(config.Max{Token: "max-test-token", APIURL: api.URL}, i18n.EN, "")
	must(t, err)
	ms := map[string]messenger.Messenger{"telegram": tg, "discord": dc, "max": mx}
	e := newEnv(t, Config{})
	for _, target := range []struct {
		name, chat, language string
		thread               int
	}{
		{"telegram", "-1001", "ru", 5},
		{"discord", "20", "en", 21},
		{"max", "-3001", "ru", 0},
	} {
		d, err := e.store.EnsureDestination(target.name, target.chat, storage.Destination{Language: target.language, Format: "classic", UseThreads: target.thread != 0})
		must(t, err)
		e.connect(t, d, "https://github.com/octo/hello", "webhook-secret")
		if target.thread != 0 {
			e.topic(t, d, target.thread, "push")
		}
	}
	e.o = outbox.New(e.store, ms, nil, time.Now)
	e.srv = New(Config{DefaultLang: i18n.EN}, dispatcher.NewDispatcher(i18n.EN, false), e.store, e.o)
	body, err := os.ReadFile("../handler/testdata/github/push/branch.json")
	must(t, err)
	headers := ghHeaders("push")
	headers["X-Hub-Signature-256"] = sign("webhook-secret", string(body))
	headers["X-GitHub-Delivery"] = "three-messengers"
	if rec := e.post(t, headers, string(body)); rec.Code != http.StatusAccepted {
		t.Fatalf("webhook: %d %s", rec.Code, rec.Body.String())
	}
	mu.Lock()
	sentMessages := append([]sent(nil), messages...)
	mu.Unlock()
	if len(sentMessages) != 3 {
		t.Fatalf("got %d API sends, want 3: %+v", len(sentMessages), sentMessages)
	}
	counts := map[string]int{}
	for _, message := range sentMessages {
		switch {
		case strings.HasSuffix(message.path, "/sendMessage"):
			counts["telegram"]++
			if fmt.Sprint(message.body["chat_id"]) != "-1001" || message.body["message_thread_id"] != float64(5) || !strings.Contains(fmt.Sprint(message.body["text"]), "Новый пуш") {
				t.Errorf("Telegram target or language: %+v", message)
			}
		case message.path == "/api/v10/channels/21/messages":
			counts["discord"]++
			if !strings.Contains(fmt.Sprint(message.body["embeds"]), "New push") {
				t.Errorf("Discord language: %+v", message)
			}
		case message.path == "/messages":
			counts["max"]++
			if message.query.Get("chat_id") != "-3001" || !strings.Contains(fmt.Sprint(message.body["text"]), "Новый пуш") {
				t.Errorf("MAX target or language: %+v", message)
			}
		}
	}
	for name := range ms {
		if counts[name] != 1 {
			t.Errorf("%s received %d messages, want 1", name, counts[name])
		}
	}
	pending, dead, err := e.store.OutboxCounts()
	must(t, err)
	if pending != 0 || dead != 0 {
		t.Errorf("outbox after delivery: pending=%d dead=%d", pending, dead)
	}
	// The same delivery must not cause another send in any messenger.
	e.post(t, headers, string(body))
	mu.Lock()
	defer mu.Unlock()
	if len(messages) != 3 {
		t.Errorf("duplicate produced extra sends: %d", len(messages))
	}
}
