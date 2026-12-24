package commands

import (
	"context"
	"errors"
	"html"
	"log"

	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/webhooks"
)

// webhook creates the webhook of a connected repository with a token of its
// owner. The token is used for this setup and dropped. The right to manage
// webhooks, which the platform checks, is all the sender needs.
func (c *Core) webhook(r *request) {
	say := c.hideToken(r)
	if !r.cmd.IsPrivate && !r.m.Caps().HiddenCommands {
		say(i18n.T(r.lang, i18n.MsgWebhookPrivateOnly))
		return
	}
	if len(r.cmd.Args) < 2 {
		say(i18n.T(r.lang, i18n.MsgWebhookUsage))
		return
	}
	target := c.webhookURL()
	if target == "" {
		say(i18n.T(r.lang, i18n.MsgConnectNoDomain))
		return
	}
	// The arguments may be swapped: the first one is never echoed.
	repo, err := c.store.FindRepo(r.cmd.Args[0])
	switch {
	case err != nil:
		log.Printf("❌ find a repository for /webhook: %v", err)
		say(i18n.T(r.lang, i18n.MsgCfgFailed))
		return
	case repo == nil:
		say(i18n.T(r.lang, i18n.MsgWebhookNotConnected))
		return
	case repo.Secret == "":
		say(i18n.T(r.lang, i18n.MsgWebhookNoSecret))
		return
	}

	ctx, cancel := context.WithTimeout(r.ctx, 2*verifyTimeout) // two requests
	created, err := c.Webhooks.Ensure(ctx, repo.URL, repo.Platform, r.cmd.Args[1], target, repo.Secret)
	cancel()
	if err != nil {
		log.Printf("❌ webhook of %s: %v", repo.URL, err)
	}
	switch {
	case errors.Is(err, webhooks.ErrBadToken):
		say(i18n.T(r.lang, i18n.MsgWebhookBadToken))
	case errors.Is(err, webhooks.ErrNoAccess):
		say(i18n.T(r.lang, i18n.MsgWebhookNoAccess))
	case errors.Is(err, webhooks.ErrAddress):
		say(i18n.Tf(r.lang, i18n.MsgWebhookRefused, html.EscapeString(target)))
	case err != nil:
		say(i18n.Tf(r.lang, i18n.MsgWebhookFailed, html.EscapeString(err.Error())))
	default:
		log.Printf("🪝 %s user %s set up the webhook of %s", r.cmd.Messenger, r.cmd.UserID, repo.URL)
		done := i18n.MsgWebhookUpdated
		if created {
			done = i18n.MsgWebhookCreated
		}
		say(i18n.Tf(r.lang, done, html.EscapeString(repo.URL)))
	}
}
