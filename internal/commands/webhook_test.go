package commands

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/messenger"
	"GitHub-GitLab-Notifier/internal/webhooks"
)

// hooks answers the webhook API: list for reading, status for changes. It
// returns the bodies of the changes.
func (e *env) hooks(t *testing.T, list string, status int) *[]string {
	t.Helper()
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, list)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(raw))
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	e.core.Webhooks = webhooks.Client{HTTP: srv.Client(), BaseURL: func(string, string) string { return srv.URL }}
	return &bodies
}

func TestWebhookCreated(t *testing.T) {
	e := newEnv(t, telegramCaps)
	if got := e.run(in("/connect " + repo)); !strings.Contains(got, "/webhook "+repo) {
		t.Errorf("/connect does not mention /webhook: %q", got)
	}
	bodies := e.hooks(t, `[]`, 201)
	r, _ := e.store.FindRepo(repo)
	got := e.run(dm("5", "/webhook github.com/octo/hello tok-SECRET"))
	if got != i18n.Tf(i18n.EN, i18n.MsgWebhookCreated, r.URL) || len(e.m.Deleted) != 1 {
		t.Errorf("reply %q, deleted %d", got, len(e.m.Deleted))
	}
	if len(*bodies) != 1 || !strings.Contains((*bodies)[0], r.Secret) || !strings.Contains((*bodies)[0], "https://notify.example.com/webhook") {
		t.Errorf("requests %v", *bodies)
	}
	e.hooks(t, `[{"id":1,"config":{"url":"https://notify.example.com/webhook"}}]`, 200)
	if got := e.run(dm("5", "/webhook "+repo+" tok-SECRET")); got != i18n.Tf(i18n.EN, i18n.MsgWebhookUpdated, r.URL) {
		t.Errorf("second time: %q", got)
	}
}

func TestWebhookRefusals(t *testing.T) {
	e := newEnv(t, telegramCaps)
	bodies := e.hooks(t, `[]`, 201)
	_, _ = e.store.CreateRepo("https://github.com/old/unsigned", "GitHub", "")
	e.run(in("/connect " + repo))
	for _, tt := range []struct {
		cmd  messenger.Command
		want string
	}{
		{in("/webhook " + repo + " tok-SECRET"), i18n.MsgWebhookPrivateOnly},
		{dm("5", "/webhook"), i18n.MsgWebhookUsage},
		{dm("5", "/webhook tok-SECRET"), i18n.MsgWebhookUsage},
		{dm("5", "/webhook tok-SECRET "+repo), i18n.MsgWebhookNotConnected},
		{dm("5", "/webhook https://github.com/octo/other tok-SECRET"), i18n.MsgWebhookNotConnected},
		{dm("5", "/webhook https://github.com/old/unsigned tok-SECRET"), i18n.MsgWebhookNoSecret},
	} {
		deleted := len(e.m.Deleted)
		if got := e.run(tt.cmd); got != i18n.T(i18n.EN, tt.want) {
			t.Errorf("%v: %q", tt.cmd.Args, got)
		}
		if len(tt.cmd.Args) > 0 && len(e.m.Deleted) != deleted+1 {
			t.Errorf("%v: the message was not deleted", tt.cmd.Args)
		}
	}
	if len(*bodies) != 0 {
		t.Errorf("requests %v", *bodies)
	}
}

func TestWebhookErrors(t *testing.T) {
	e := newEnv(t, telegramCaps)
	e.run(in("/connect " + repo))
	for status, want := range map[int]string{
		401: i18n.T(i18n.EN, i18n.MsgWebhookBadToken),
		403: i18n.T(i18n.EN, i18n.MsgWebhookNoAccess),
		422: i18n.Tf(i18n.EN, i18n.MsgWebhookRefused, "https://notify.example.com/webhook"),
		500: i18n.Tf(i18n.EN, i18n.MsgWebhookFailed, "github.com answered 500"),
	} {
		e.hooks(t, `[]`, status)
		if got := e.run(dm("5", "/webhook "+repo+" tok-SECRET")); got != want {
			t.Errorf("%d: %q", status, got)
		}
	}
	e.m.DeleteErr = errors.New("cannot delete")
	if got := e.run(dm("5", "/webhook "+repo+" tok-SECRET")); !strings.Contains(got, i18n.T(i18n.EN, i18n.MsgLinkDeleteToken)) {
		t.Errorf("no hint to delete the token: %q", got)
	}
}

func TestWebhookWhereCommandsAreHidden(t *testing.T) {
	e := newEnvNamed(t, "discord", messenger.Caps{Looks: []string{"embed"}, HiddenCommands: true})
	c := in("/connect " + repo)
	c.Messenger = "discord"
	e.run(c)
	bodies := e.hooks(t, `[]`, 201)
	c = in("/webhook " + repo + " tok-SECRET")
	c.Messenger = "discord"
	if e.run(c); len(*bodies) != 1 {
		t.Errorf("requests %v", *bodies)
	}
}
