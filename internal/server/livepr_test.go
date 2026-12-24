package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"GitHub-GitLab-Notifier/internal/config"
	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/messenger"
	"GitHub-GitLab-Notifier/internal/messenger/telegram"
	"GitHub-GitLab-Notifier/internal/outbox"
)

// prEnv is the real pipeline from signed webhooks to the Telegram adapter;
// only the Bot API is replaced by a local server.
type prEnv struct {
	*env
	now  time.Time
	seq  int
	mu   sync.Mutex
	sent []map[string]any
	edit []map[string]any
}

func newPREnv(t *testing.T) *prEnv {
	t.Helper()
	p := &prEnv{now: time.Now()}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/getMe") {
			fmt.Fprint(w, `{"ok":true,"result":{"id":42,"is_bot":true,"first_name":"Bot","username":"test_bot"}}`)
			return
		}
		send, edit := strings.HasSuffix(r.URL.Path, "/sendMessage"), strings.HasSuffix(r.URL.Path, "/editMessageText")
		if !send && !edit {
			fmt.Fprint(w, `{"ok":true,"result":true}`)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		id := 0
		if send {
			p.sent = append(p.sent, body)
			id = 99 + len(p.sent)
		} else {
			p.edit = append(p.edit, body)
			id = int(body["message_id"].(float64))
		}
		fmt.Fprintf(w, `{"ok":true,"result":{"message_id":%d,"date":0,"chat":{"id":200,"type":"supergroup"}}}`, id)
	}))
	t.Cleanup(api.Close)
	rich := false
	adapter, err := telegram.New(config.Telegram{Token: "123456:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", APIURL: api.URL, RichMessages: &rich}, i18n.EN, "test")
	must(t, err)
	p.env = newEnv(t, Config{})
	p.o = outbox.New(p.store, map[string]messenger.Messenger{"telegram": adapter}, nil, func() time.Time { return p.now })
	p.srv.queue = p.o
	return p
}

func (p *prEnv) webhook(t *testing.T, event, body string) {
	t.Helper()
	p.seq++
	headers := ghHeaders(event)
	headers["X-GitHub-Delivery"] = fmt.Sprintf("pr-%d", p.seq)
	headers["X-Hub-Signature-256"] = sign("secret", body)
	if r := p.postOnly(t, headers, body); r.Code != 202 {
		t.Fatalf("webhook: %d %s", r.Code, r.Body)
	}
}

// drain sends what is due after wait. The server queues rows by the real clock,
// so the test clock must not fall behind it on a slow machine.
func (p *prEnv) drain(wait time.Duration) {
	if real := time.Now(); p.now.Before(real) {
		p.now = real
	}
	p.now = p.now.Add(wait)
	p.o.Drain(context.Background())
}

func text(message map[string]any) string { return fmt.Sprint(message["text"]) }

// pull is a pull_request object updated at the given minute.
func pull(minute int, extra string) string {
	return fmt.Sprintf(`"pull_request":{"number":12,"title":"Dark mode","body":"Adds a dark theme @alice","html_url":"https://github.com/octo/hello/pull/12",`+
		`"user":{"login":"dev","id":7,"html_url":"https://github.com/dev"},"head":{"ref":"dark"},"base":{"ref":"main"},`+
		`"updated_at":"2026-12-24T10:%02d:00Z"%s},"repository":{"full_name":"octo/hello","html_url":"https://github.com/octo/hello"},`+
		`"sender":{"login":"dev","id":7,"html_url":"https://github.com/dev"}`, minute, extra)
}

const stats = `,"state":"open","additions":%d,"deletions":1,"changed_files":2,"commits":3`

func reviewBody(state string, minute int) string {
	return fmt.Sprintf(`{"action":"submitted","review":{"state":%q,"body":"Looks fine","html_url":"https://github.com/octo/hello/pull/12#r1",`+
		`"submitted_at":"2026-12-24T10:%02d:00Z","user":{"login":"anna","html_url":"https://github.com/anna"}},`+
		pull(minute, `,"state":"open"`)+`}`, state, minute)
}

func TestPRCardLifecycle(t *testing.T) {
	p := newPREnv(t)
	p.connect(t, p.chat(t, 200, "en"), "https://github.com/octo/hello", "secret")

	p.webhook(t, "pull_request", `{"action":"opened",`+pull(1, fmt.Sprintf(stats, 10))+`}`)
	p.drain(time.Second)
	p.webhook(t, "pull_request", `{"action":"synchronize",`+pull(2, fmt.Sprintf(stats, 120))+`}`)
	p.drain(time.Minute)
	p.webhook(t, "pull_request_review", reviewBody("approved", 3))
	p.drain(time.Minute)
	p.webhook(t, "pull_request", `{"action":"closed",`+pull(4, `,"state":"closed","merged":true`)+`}`)
	p.drain(time.Minute)
	p.webhook(t, "pull_request", `{"action":"synchronize",`+pull(2, fmt.Sprintf(stats, 50))+`}`)
	p.drain(time.Minute)

	if len(p.sent) != 3 || len(p.edit) < 3 {
		t.Fatalf("%d sends, %d edits", len(p.sent), len(p.edit))
	}
	if !strings.Contains(text(p.sent[0]), "🟢 Open") || p.sent[0]["reply_parameters"] != nil {
		t.Errorf("card %+v", p.sent[0])
	}
	for i, want := range []string{"approved", "merged"} {
		reply := p.sent[i+1]
		to, _ := reply["reply_parameters"].(map[string]any)
		if !strings.Contains(text(reply), want) || to["message_id"] != 100.0 {
			t.Errorf("reply %d: %+v", i, reply)
		}
	}
	for _, edit := range p.edit {
		if edit["message_id"] != 100.0 {
			t.Errorf("edited another message: %+v", edit)
		}
	}
	last := text(p.edit[len(p.edit)-1])
	for _, want := range []string{"🟣 Merged", "@anna", "+120", "@dev"} {
		if !strings.Contains(last, want) {
			t.Errorf("final card has no %q: %s", want, last)
		}
	}
}

func TestPRCardPerChatLanguage(t *testing.T) {
	p := newPREnv(t)
	p.connect(t, p.chat(t, 200, "en"), "https://github.com/octo/hello", "secret")
	p.connect(t, p.chat(t, 300, "ru"), "https://github.com/octo/hello", "secret")
	p.webhook(t, "pull_request", `{"action":"opened",`+pull(1, fmt.Sprintf(stats, 10))+`}`)
	p.drain(time.Second)
	p.webhook(t, "pull_request", `{"action":"closed",`+pull(4, `,"state":"closed","merged":true`)+`}`)
	p.drain(time.Minute)
	if len(p.sent) != 4 || len(p.edit) != 2 {
		t.Fatalf("%d sends, %d edits", len(p.sent), len(p.edit))
	}
	for _, m := range append(p.sent[2:], p.edit...) {
		en, ru := strings.Contains(text(m), "erged"), strings.Contains(text(m), "лит")
		if m["chat_id"] == 200.0 && (!en || ru) || m["chat_id"] == 300.0 && (en || !ru) {
			t.Errorf("wrong language: %+v", m)
		}
	}
}

func TestCommentReviewStaysSeparate(t *testing.T) {
	p := newPREnv(t)
	p.connect(t, p.chat(t, 200, "en"), "https://github.com/octo/hello", "secret")
	p.webhook(t, "pull_request", `{"action":"opened",`+pull(1, fmt.Sprintf(stats, 10))+`}`)
	p.drain(time.Second)
	p.webhook(t, "pull_request_review", reviewBody("commented", 3))
	p.drain(time.Minute)
	if len(p.sent) != 2 || len(p.edit) != 0 || !strings.Contains(text(p.sent[1]), "Looks fine") || p.sent[1]["reply_parameters"] != nil {
		t.Errorf("sent %+v, edits %d", p.sent, len(p.edit))
	}
}

func TestPersonalMessagesKeepTheirText(t *testing.T) {
	e := newEnv(t, Config{})
	e.hello(t)
	e.dm(t, "5", "en", "10", "alice")
	if rec := e.postOnly(t, ghHeaders("pull_request"), `{"action":"opened",`+pull(1, fmt.Sprintf(stats, 10))+`}`); rec.Code != 202 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	q := e.queued(t)
	if len(q) != 2 {
		t.Fatalf("queued %+v", q)
	}
	dm := q["5"].N
	if dm.Heading != i18n.T(i18n.EN, i18n.MsgPROpened) || !strings.Contains(dm.Quote, "dark theme") || dm.Key != "" {
		t.Errorf("dm %+v", dm)
	}
	if chat := q["100"].N; chat.Key == "" || chat.Heading != "🟢 Open" {
		t.Errorf("chat %+v", chat)
	}

	e.postOnly(t, ghHeaders("pull_request"), `{"action":"review_requested","requested_reviewer":{"login":"alice","id":10},`+pull(2, "")+`}`)
	if q := e.queued(t); len(q) != 1 || q["5"].N.Heading != i18n.T(i18n.EN, i18n.MsgPRReviewRequested) {
		t.Errorf("review request %+v", q)
	}
}
