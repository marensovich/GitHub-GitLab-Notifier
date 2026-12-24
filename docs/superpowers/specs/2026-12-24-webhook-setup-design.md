# Creating webhooks with `/webhook`

Date: 2026-12-24 · Status: approved in conversation by the owner · Target: 2.2

## Intent

After `/connect` people copy the webhook URL and secret into the repository settings and pick the events by hand.
The bot can do that itself when it is given a token once.

## Behaviour

- `/connect` works as before; its answer also mentions `/webhook`.
- `/webhook <repository_url> <token>` in a private chat with the bot, or as a hidden slash command in Discord, creates
  the webhook of a repository that is already connected.
- A webhook with the bot's address is updated instead of duplicated: it gets the stored secret and is switched on, and
  missing events are added. Events the owner chose beyond that stay.
- GitHub needs a fine-grained token with **Webhooks: read and write** for the repository (classic:
  `admin:repo_hook`). GitLab needs a token with the `api` scope of a Maintainer; a project access token works.

## Security

- The token is used for this one setup and is not stored. The message with it is deleted, or the user is asked to
  delete it. It never reaches the log, an answer or an error text.
- It is sent over HTTPS only, to the host of the stored repository, and redirects are not followed.
- The answer does not show the webhook secret. Being able to manage webhooks proves the right to do this, so no other
  permission is asked for.
- A repository without a stored secret (from 1.x) is refused: the bot must not make an unsigned webhook.
- Confidential GitLab issues and comments are not switched on for a new webhook.

## Approaches considered

1. **A token used once (chosen).** Nothing worth stealing is kept. The webhook must be deleted by hand after
   `/disconnect`.
2. A token in the configuration: automatic on connect and disconnect, but the server keeps access to every repository.
3. A GitHub App: nothing for GitLab, and every bot owner would have to register one.

## Plan

- [x] `internal/webhooks`: `Client.Ensure` for GitHub and GitLab.
- [x] Hide `/webhook` arguments in the logs of every messenger.
- [x] `/webhook`, the hint in `/connect`, Discord options, both locales.
- [x] README, ARCHITECTURE, CHANGELOG; the full suite; review of the diff.
