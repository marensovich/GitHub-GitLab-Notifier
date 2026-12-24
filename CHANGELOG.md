# Changelog

All notable changes to this project are documented in this file.
The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and the project follows [Semantic Versioning](https://semver.org/).

## [Unreleased]

## [2.4.0] — 2026-12-25

Messages about finished deployments, and requested changes on GitLab merge request cards.

### Upgrading from 2.3

- No configuration changes and no database migration.
- GitHub webhooks set to **Send me everything** start posting deployments after the upgrade. In other webhooks enable
  **Deployment statuses** (GitHub) or **Deployment events** (GitLab), or run `/webhook` again.
- For an existing systemd installation:

  ```bash
  curl -fsSL https://github.com/marensovich/GitHub-GitLab-Notifier/releases/download/v2.4.0/install.sh -o install-2.4.0.sh
  sudo bash install-2.4.0.sh update --version v2.4.0
  ```
- Docker image: `ghcr.io/marensovich/github-gitlab-notifier:2.4.0` (also published as `:2.4` and `:latest`).

### Validation and scope

- The changes are covered by automated tests with payloads written from the documentation of GitHub and GitLab. They
  have not been tested with the real GitHub or GitLab or in a live Telegram, Discord or MAX chat; the same is still
  true of the features of 2.2.0 and 2.3.0.

### Added

- Merge request cards show who requested changes, with a reply in the chat. This needs GitLab 19.3 or newer: older
  versions do not send it to webhooks.
- Messages about finished deployments of GitHub and GitLab: the environment, branch and commit, with links to the site
  and the log. Webhooks set to send everything start posting them; in others enable **Deployment statuses** (GitHub) or
  **Deployment events** (GitLab), or run `/webhook` again. Branch filters apply.

### Fixed

- Approvals that GitLab drops after a push no longer remove requested changes from the card.

## [2.3.0] — 2026-12-25

Failed GitHub Actions runs are announced in the chat, and branch filters can exclude branches.

### Upgrading from 2.2

- No configuration changes and no database migration. Existing branch filters work as before.
- On GitHub, enable **Workflow jobs** next to **Workflow runs** in the webhook to see the names of failed jobs.
- For an existing systemd installation:

  ```bash
  curl -fsSL https://github.com/marensovich/GitHub-GitLab-Notifier/releases/download/v2.3.0/install.sh -o install-2.3.0.sh
  sudo bash install-2.3.0.sh update --version v2.3.0
  ```
- Docker image: `ghcr.io/marensovich/github-gitlab-notifier:2.3.0` (also published as `:2.3` and `:latest`).

### Validation and scope

- The changes are covered by automated tests against local servers. They have not been tested with the real GitHub or
  GitLab or in a live Telegram, Discord or MAX chat; the same is still true of the features of 2.2.0.
- Excluding a branch also hides pull/merge requests from it: `!dev` hides a pull request from `dev` into `main`.

### Added

- A short reply when a GitHub Actions run fails, times out or cannot start: messengers do not notify about the edit
  of the live message. The reply names the failed jobs, and each attempt of a run is announced once.
- Exclusions in branch filters: `/branches <url> !dependabot/*` follows all branches except these. An excluded branch
  hides its pushes, its CI and the pull/merge requests from it or into it.

### Changed

- The live message of a GitHub Actions run is edited where it was posted, even if the chat's topic has changed.

### Fixed

- `/connect` and `/webhook` name `server.public_url` of `config.yaml` when the bot's address is not set. They used to
  ask for the `DOMAIN` variable of 1.x.

## [2.2.0] — 2026-12-24

Live GitLab pipelines, a choice of branches for every chat, and webhooks that the bot sets up itself.

### Upgrading from 2.1

- Back up the database (`notifier db backup <path>`); it is migrated on first start. No configuration changes, and
  existing subscriptions keep getting all branches.
- On GitLab, enable **Job events** next to **Pipeline events** in the webhook to see jobs progress. Without them the
  message changes only when the status of the whole pipeline does.
- For an existing systemd installation:

  ```bash
  curl -fsSL https://github.com/marensovich/GitHub-GitLab-Notifier/releases/download/v2.2.0/install.sh -o install-2.2.0.sh
  sudo bash install-2.2.0.sh update --version v2.2.0
  ```
- Docker image: `ghcr.io/marensovich/github-gitlab-notifier:2.2.0` (also published as `:2.2` and `:latest`).

### Validation and scope

- The new features are covered by automated tests against local servers. They have not been tested with a real GitLab
  server or in a live Telegram, Discord or MAX chat, and `/webhook` has not been used with the real GitHub and GitLab
  APIs yet. If it fails, set the webhook up by hand as before.
- The bot does not delete webhooks: after `/disconnect`, remove the webhook in the repository settings.

### Added

- Live GitLab pipelines: one message per pipeline shows its status, jobs and duration, and is edited while it runs and
  when a job is retried. Jobs that wait for a manual start and failures that are allowed are marked.
- A short reply when a GitLab pipeline fails, naming the failed jobs, and when it passes after a failure.
- `/branches <url> main release/*` limits a repository to some branches in one chat: pushes, CI and pull/merge requests
  (by target branch). `/branches <url> all` removes the filter, and `/status` shows it.
- `/webhook <url> <token>` in a private chat creates the webhook of a connected repository, or updates the one with the
  bot's address. The token is used once and is not stored.

### Changed

- GitLab pipelines are posted when they are created, not when they finish. With `outbox.edit_max_age_days: 0` only
  finished pipelines are posted, as before. Personal messages about failed pipelines do not change.
- The SQLite driver is updated to 1.64.0.

## [2.1.0] — 2026-12-24

Pull and merge requests become live cards: one message per request that is updated in place, with a short reply
when something important happens.

### Upgrading from 2.0

- Back up the database (`notifier db backup <path>`); it is migrated on first start. No configuration changes.
- On GitHub, enable both **Pull requests** and **Pull request reviews** in the webhook.
- For an existing systemd installation:

  ```bash
  curl -fsSL https://github.com/marensovich/GitHub-GitLab-Notifier/releases/download/v2.1.0/install.sh -o install-2.1.0.sh
  sudo bash install-2.1.0.sh update --version v2.1.0
  ```
- Docker image: `ghcr.io/marensovich/github-gitlab-notifier:2.1.0` (also published as `:2.1` and `:latest`).

### Validation and scope

- Cards are covered by unit tests and by end-to-end tests against a local Telegram Bot API server. They have not
  been tested in a live Telegram, Discord or MAX chat.
- GitLab has no "changes requested" on cards, and live GitLab CI jobs are not part of this release.

### Added

- Pull and merge request cards in Telegram, Discord and MAX: one message per request shows its status, branches,
  size and reviews, and is edited as they change. Merges, closings, reopenings, approvals, requested changes and
  "ready for review" also post a one-line reply to the card.
- New commits, title and branch edits, conversion to draft, dismissed reviews and revoked approvals now update the
  card. They never post a message.

### Changed

- Chats no longer get a separate full message for every pull request event, and the pull request description is
  not shown there any more. Personal messages keep their text.
- The state of a pull request is kept for 90 days after its last event. The database is migrated on start.

### Fixed

- Redelivering a failed GitHub Actions webhook no longer edits a finished run back to an older status.

## [2.0.0] — 2026-12-10

Stable 2.0 release: one core for Telegram, Discord and MAX, durable delivery, live GitHub Actions CI and
updated English documentation with real Telegram screenshots.

### Upgrading from 1.x

Configuration now uses `config.yaml`, and the database is migrated on first start. Read the
[migration and rollback guide](https://github.com/marensovich/GitHub-GitLab-Notifier/blob/v2.0.0/docs/MIGRATION-2.0.md)
and keep a pre-upgrade backup.

For an existing systemd installation, use the stable installer:

```bash
curl -fsSL https://github.com/marensovich/GitHub-GitLab-Notifier/releases/download/v2.0.0/install.sh -o install-2.0.0.sh
sudo bash install-2.0.0.sh update --version v2.0.0
```

Docker image: `ghcr.io/marensovich/github-gitlab-notifier:2.0.0` (also published as `:2.0` and `:latest`).

### Validation and scope

- CI covers race tests, vet, formatting, dependency tidiness, ShellCheck and multi-architecture Docker builds.
- Upgrade from 1.1.1, persisted sends across restart and backup-based rollback were checked in Docker.
- The published RC binary was used in a real Telegram chat and forum: `/configure`, `/connect`, `/help`,
  signed demo webhooks, rich notifications, topic routing and in-place CI updates with four jobs all passed.
- Discord and MAX have automated HTTP integration coverage. Live Discord validation is deferred; a verified
  MAX partner account was not available for a live test bot.
- GitLab currently reports completed pipelines. Live GitLab jobs and mutable PR/MR cards remain planned for 2.1.

### Breaking changes

- Configuration moved from `.env` to `config.yaml` (template: `config.example.yaml`). `${VAR}` and
  `${VAR:-default}` take values from the environment. Convert a 1.x file once with
  `notifier migrate-config --from notifier.env --to config.yaml`; `install.sh update` does it for you and keeps the
  old file as `notifier.env.1x`.
- `serve` no longer reads `.env`. A `.env` passed to `--config`, or one left without `config.yaml`, stops with the
  command to run. Without any `config.yaml`, a process environment with `BOT_TOKEN` (Docker `env_file`) still
  starts from the 1.x variables, with a warning.
- `--db` and `--lang` still work but are deprecated; `.env.example` is gone.
- The database schema is upgraded on first start. Before that, a 1.x database is copied once to
  `<db>.1x-backup`, so a downgrade has something to go back to.
- Repositories that were in the 1.x database without a chat are dropped by the upgrade.

### Added

- Updated English screenshots from the Telegram client and production admin panel, with a reproducible demo
  helper and explicit notes about sample panel data and the limits of live messenger validation.
- Live GitHub Actions CI (NTF-21): workflow and job events update one message per run attempt, including
  per-job results, durations and a link to a failed job. State survives failed sends and restarts; delayed events
  cannot regress completed runs or jobs. Enable both **Workflow runs** and **Workflow jobs** in the webhook.
- Plain-text notification rendering (NTF-12) and expandable previews of messages the send queue gave up on
  in the web panel; previews escape HTML, mask configured and repository secrets, and limit their length.
- Pending edit coalescing (NTF-23): keyed snapshots share one queue entry and accumulate state, with a default
  2s quiet window and 10s maximum delay. Final CI snapshots bypass the window. In-flight requests stay immutable;
  updates received during a failed request merge into its retry without bypassing retry-after. Every webhook
  keeps its own delivery history and follows the shared message through completion or redelivery.
- Editable notifications (NTF-20): message IDs, actual chat/thread/format and accumulated event state are kept
  in SQLite. Updates with the same event key edit the existing Telegram, Discord or MAX message; deleted or
  expired messages are replaced. `outbox.edit_max_age_days` defaults to 7; 0 disables editing. Completed GitHub
  workflow runs are keyed by repository, run ID and attempt, and GitLab pipelines by repository and pipeline ID.
- MAX (NTF-50): the bot posts to MAX group chats and runs every command there, personal DMs included. Updates
  come by webhook (`<public_url>/max/updates`, secret-checked) when `server.public_url` is HTTPS on port 443, and by
  long polling otherwise. Messages are HTML with link buttons; `messengers.max.api_url` replaces the API base.
- Personal DMs (NTF-30): `/link github|gitlab <token> [host]` ties a GitHub or GitLab account to a Telegram or
  Discord user, proved by a personal access token that is used for one request and never stored or logged. The bot
  then writes privately about review requests, assignments, mentions and failed own pipelines in connected
  repositories; for a private repository only while the person is still in a chat connected to it. `/me` turns
  each kind off and on, `/unlink` removes a link (bot administrators may remove anyone's), and the web panel has a
  People page. In Telegram `/link` works only in the private chat and the message with the token is deleted; in
  Discord it also works in a server, where nobody else sees it. Assignments and review requests are sent only to
  DMs, so chat messages stay as they were.
- Subcommands: `serve` (default), `version`, `config check`, `migrate-config`, `db backup <path>`, `help`.
- Send queue (outbox): every notification is stored first and sent by one worker per messenger, in order per
  chat, with per-chat and global rate limits. Failures are retried with growing delays for up to 10 attempts; a
  `429` delays only that chat; a deleted topic falls back to the main chat; a chat the bot lost access to is
  marked inactive. Messages are not lost on restart. Redelivering a failed webhook from GitHub/GitLab queues it
  again.
- Web panel: chats grouped by messenger with their titles and an "inactive" mark; the overview shows the send
  queue, the last messages given up on and repositories that kept sending webhooks in the last 7 days without
  any chat subscribed. Error texts on the panel never show the token or webhook secret.
- `/healthz` reports one check per messenger next to the database.
- Discord: notifications as embeds with link buttons in text channels and forums (one post per event category,
  created by `/configure` and again when deleted), slash commands whose answers only the sender sees, and
  `/discord/interactions` for Discord to call, checked against the application's public key. Mentions in
  commit messages never ping anyone. The invite link and the endpoint URL are printed on start.
- Telegram: bot commands are ephemeral, so in a group only the sender sees the command and the bot's answer
  (Telegram clients that support ephemeral messages; older ones get the usual reply).

### Changed

- README now shows real Telegram command replies, forum setup and the new message look, captured using the
  published 2.0.0-rc.1 Windows binary. Signed demo webhooks were delivered to the generated Pushes and CI/CD
  topics; the rich CI notification kept the same message ID through its final update. Live Discord validation
  is deferred to a later release; MAX still has automated coverage only.

- Integration coverage now sends one signed webhook through the real Telegram, Discord and MAX HTTP adapters,
  checking per-chat languages, topic routing, successful queue completion and duplicate suppression.
- Repositories, chats (destinations) and subscriptions are stored per messenger; a repository can be connected to
  several chats.
- Chat commands are handled by the core, the same way for every messenger.
- Webhooks are answered with `202 QUEUED` once stored; a repository nobody is connected to gets `202 SKIPPED`
  ("not connected") and is listed on the panel.
- The Docker image runs `serve` from `/` and reads `/etc/notifier/config.yaml`.
- README rewritten for 2.0 (`config.yaml`, three messengers, the send queue); new
  `docs/MIGRATION-2.0.md` (systemd, Docker, going back to 1.1.x) and `docs/ARCHITECTURE.md` (model, error
  classes, adding a messenger or an event).

### Fixed

- Discord tests select the request being checked instead of whichever request arrived last, so background
  command registration no longer causes intermittent send, thread and interaction test failures.
- Telegram initialization accepts the bot information returned by telego 1.14 (`BotFullInfo`), restoring
  builds after the dependency update.
- The bot token no longer appears in error texts (logs, `/healthz`, the stored send errors) when a request to
  the Telegram API fails at the network level.

## [2.0.0-rc.1] — 2026-12-10

First release candidate for 2.0: one core for Telegram, Discord and MAX, durable delivery and live GitHub CI.

### Trying the release candidate

- Docker image: `ghcr.io/marensovich/github-gitlab-notifier:2.0.0-rc.1`.
- For an existing systemd installation, use the installer attached to this release and select the RC explicitly:

  ```bash
  curl -fsSL https://github.com/marensovich/GitHub-GitLab-Notifier/releases/download/v2.0.0-rc.1/install.sh -o install-2.0.0-rc.1.sh
  sudo bash install-2.0.0-rc.1.sh update --version v2.0.0-rc.1
  ```

- Read the [migration and rollback guide](https://github.com/marensovich/GitHub-GitLab-Notifier/blob/v2.0.0-rc.1/docs/MIGRATION-2.0.md)
  before upgrading from 1.x. Configuration and database formats change; keep the pre-upgrade backup.
- Upgrade and rollback from 1.1.1 were checked in Docker with a local Telegram API. Messenger delivery and
  live GitHub CI have automated HTTP integration coverage. English push notifications and in-place CI updates
  were also checked in a real Telegram chat with demo events. Live Discord and MAX checks are still pending;
  no verified MAX partner account was available for a test bot.

### Scope

- GitLab currently reports completed pipelines. Live GitLab jobs and mutable PR/MR cards are planned for 2.1.

### Breaking changes

- Configuration moved from `.env` to `config.yaml` (template: `config.example.yaml`). `${VAR}` and
  `${VAR:-default}` take values from the environment. Convert a 1.x file once with
  `notifier migrate-config --from notifier.env --to config.yaml`; `install.sh update` does it for you and keeps the
  old file as `notifier.env.1x`.
- `serve` no longer reads `.env`. A `.env` passed to `--config`, or one left without `config.yaml`, stops with the
  command to run. Without any `config.yaml`, a process environment with `BOT_TOKEN` (Docker `env_file`) still
  starts from the 1.x variables, with a warning.
- `--db` and `--lang` still work but are deprecated; `.env.example` is gone.
- The database schema is upgraded on first start. Before that, a 1.x database is copied once to
  `<db>.1x-backup`, so a downgrade has something to go back to.
- Repositories that were in the 1.x database without a chat are dropped by the upgrade.

### Added

- Updated English screenshots from the Telegram client and production admin panel, with a reproducible demo
  helper and explicit notes about sample panel data and the limits of live messenger validation.
- Live GitHub Actions CI (NTF-21): workflow and job events update one message per run attempt, including
  per-job results, durations and a link to a failed job. State survives failed sends and restarts; delayed events
  cannot regress completed runs or jobs. Enable both **Workflow runs** and **Workflow jobs** in the webhook.
- Plain-text notification rendering (NTF-12) and expandable previews of messages the send queue gave up on
  in the web panel; previews escape HTML, mask configured and repository secrets, and limit their length.
- Pending edit coalescing (NTF-23): keyed snapshots share one queue entry and accumulate state, with a default
  2s quiet window and 10s maximum delay. Final CI snapshots bypass the window. In-flight requests stay immutable;
  updates received during a failed request merge into its retry without bypassing retry-after. Every webhook
  keeps its own delivery history and follows the shared message through completion or redelivery.
- Editable notifications (NTF-20): message IDs, actual chat/thread/format and accumulated event state are kept
  in SQLite. Updates with the same event key edit the existing Telegram, Discord or MAX message; deleted or
  expired messages are replaced. `outbox.edit_max_age_days` defaults to 7; 0 disables editing. Completed GitHub
  workflow runs are keyed by repository, run ID and attempt, and GitLab pipelines by repository and pipeline ID.
- MAX (NTF-50): the bot posts to MAX group chats and runs every command there, personal DMs included. Updates
  come by webhook (`<public_url>/max/updates`, secret-checked) when `server.public_url` is HTTPS on port 443, and by
  long polling otherwise. Messages are HTML with link buttons; `messengers.max.api_url` replaces the API base.
- Personal DMs (NTF-30): `/link github|gitlab <token> [host]` ties a GitHub or GitLab account to a Telegram or
  Discord user, proved by a personal access token that is used for one request and never stored or logged. The bot
  then writes privately about review requests, assignments, mentions and failed own pipelines in connected
  repositories; for a private repository only while the person is still in a chat connected to it. `/me` turns
  each kind off and on, `/unlink` removes a link (bot administrators may remove anyone's), and the web panel has a
  People page. In Telegram `/link` works only in the private chat and the message with the token is deleted; in
  Discord it also works in a server, where nobody else sees it. Assignments and review requests are sent only to
  DMs, so chat messages stay as they were.
- Subcommands: `serve` (default), `version`, `config check`, `migrate-config`, `db backup <path>`, `help`.
- Send queue (outbox): every notification is stored first and sent by one worker per messenger, in order per
  chat, with per-chat and global rate limits. Failures are retried with growing delays for up to 10 attempts; a
  `429` delays only that chat; a deleted topic falls back to the main chat; a chat the bot lost access to is
  marked inactive. Messages are not lost on restart. Redelivering a failed webhook from GitHub/GitLab queues it
  again.
- Web panel: chats grouped by messenger with their titles and an "inactive" mark; the overview shows the send
  queue, the last messages given up on and repositories that kept sending webhooks in the last 7 days without
  any chat subscribed. Error texts on the panel never show the token or webhook secret.
- `/healthz` reports one check per messenger next to the database.
- Discord: notifications as embeds with link buttons in text channels and forums (one post per event category,
  created by `/configure` and again when deleted), slash commands whose answers only the sender sees, and
  `/discord/interactions` for Discord to call, checked against the application's public key. Mentions in
  commit messages never ping anyone. The invite link and the endpoint URL are printed on start.
- Telegram: bot commands are ephemeral, so in a group only the sender sees the command and the bot's answer
  (Telegram clients that support ephemeral messages; older ones get the usual reply).

### Changed

- Integration coverage now sends one signed webhook through the real Telegram, Discord and MAX HTTP adapters,
  checking per-chat languages, topic routing, successful queue completion and duplicate suppression.
- Repositories, chats (destinations) and subscriptions are stored per messenger; a repository can be connected to
  several chats.
- Chat commands are handled by the core, the same way for every messenger.
- Webhooks are answered with `202 QUEUED` once stored; a repository nobody is connected to gets `202 SKIPPED`
  ("not connected") and is listed on the panel.
- The Docker image runs `serve` from `/` and reads `/etc/notifier/config.yaml`.
- README rewritten for 2.0 (`config.yaml`, three messengers, the send queue); new
  `docs/MIGRATION-2.0.md` (systemd, Docker, going back to 1.1.x) and `docs/ARCHITECTURE.md` (model, error
  classes, adding a messenger or an event).

### Fixed

- Discord tests select the request being checked instead of whichever request arrived last, so background
  command registration no longer causes intermittent send, thread and interaction test failures.
- Telegram initialization accepts the bot information returned by telego 1.14 (`BotFullInfo`), restoring
  builds after the dependency update.
- The bot token no longer appears in error texts (logs, `/healthz`, the stored send errors) when a request to
  the Telegram API fails at the network level.

## [1.1.1] — 2026-11-17

### Changed

- `notifier_messages_sent_total` has a new `result="retried"` for a failed attempt that a later one replaced (a
  rich message sent again as classic, a keyboard sent again as links). `result="error"` now counts only messages
  that were not delivered, so the "Failed sends, 24h" stat no longer includes recovered sends.
- The web panel says when rich messages are off (`RICH_MESSAGES=false` or no `sendRichMessage` on the Bot API
  server) and marks the chats that get classic messages instead of the look they chose.

### Fixed

- Very large events (hundreds of labels, huge bodies) could exceed Telegram's limits: the classic message is now
  kept within 4096 characters and the rich message within 32 768 characters of HTML, dropping listed items, the
  quote, notes and then long field values, in that order. The heading, item, repository and buttons always stay.
- A rejected rich message is logged once per kind of error instead of once per byte offset, and the set of logged
  errors is bounded.
- `/configure`:
  - a failed topic creation keeps the buttons, so the choice can be made again without running the command;
  - the button stops spinning while the topics are being created;
  - in a regular group nothing is saved until a button is pressed;
  - when the bot cannot check who is an administrator and the command came from an anonymous administrator,
    the alert explains what to do instead of saying "only administrators".
- `/status` in a regular group says that topic routing is off.

## [1.1.0] — 2026-11-17

### Added

- Local read-only web panel (`PANEL_ADDRESS`, e.g. `127.0.0.1:8081`): overview with warnings for repositories
  without a webhook secret, the list of connected repositories and their chats, and every chat with its topics
  and event routing. It listens only on loopback unless `PANEL_ALLOW_REMOTE=true`, rejects non-loopback `Host`
  headers, accepts only `GET`/`HEAD`, never shows secrets, and needs no internet access. Open it through an SSH
  tunnel: `ssh -L 8081:127.0.0.1:8081 user@server`.
- Delivery log and deduplication: every incoming webhook is recorded (metadata only) with its result —
  `delivered`, `ignored`, `rejected`, `failed` or `duplicate`. A redelivery of an already delivered webhook
  (`X-GitHub-Delivery`, GitLab `Idempotency-Key` / `X-Gitlab-Event-UUID`) is answered with `200 DUPLICATE` and
  not posted again. The log is pruned hourly after `DELIVERIES_RETENTION_DAYS` (default 14, `0` keeps it).
- Health report: JSON with version, uptime and `db` / `telegram` checks; `503` when one fails, with the error.
  The Telegram check uses a `getMe` probe once a minute and successful sends, never a call per request.
- Prometheus metrics at `/metrics` (`METRICS_ENABLED`, default on): webhooks by platform/event/status, webhook
  handling time, send attempts by result, build info and start time. `METRICS_ADDR` serves them on a separate
  address such as `127.0.0.1:9090`. No new dependencies. Grafana dashboard in `docs/grafana-dashboard.json`.
- Docker image on GitHub Container Registry for `linux/amd64`, `linux/arm64` and `linux/arm/v7`:
  `ghcr.io/marensovich/github-gitlab-notifier` with tags `X.Y.Z`, `X.Y`, `latest` (stable releases only) and
  `edge` (every push to `development`). `docker-compose.yml` now pulls this image; `--build` still builds locally.
  The Dockerfile cross-compiles in the build stage instead of emulating the target platform.

- Golden tests for notifications: every handler is rendered from payload fixtures in
  `internal/handler/testdata/<platform>/<event>/` in every language and compared with `.golden` files
  (`go test ./internal/handler -run TestGolden -update` regenerates them). All 19 events are covered, including
  force pushes, branch creation/deletion, 50-commit pushes, pull requests from forks, drafts, pre-releases,
  confidential GitLab issues and notes, notes on issues and skipped actions. `scripts/scrub-fixture.sh` cleans a
  real payload before it becomes a fixture.

- GitLab confidential issues, comments on them and internal notes are marked with 🔒 "Confidential — visible only
  to project members in GitLab", so the chat sees that the text was not public in the project.

- New notification look using Telegram rich messages: a heading, the item as a bold link, a compact table of
  repository, branch and other details, long text in an expandable quote, commit and file lists collapsed under a
  summary, coloured buttons ("Open PR", "Compare", "Open run"…) and a footer with the author and the event time,
  shown relative in the reader's language and time zone. If Telegram rejects a rich message, the classic message
  is sent instead (counted in `notifier_rich_fallbacks_total`). `RICH_MESSAGES=false` turns rich messages off for
  the whole installation.
- `/configure` is a short setup with buttons, edited in place: in a forum chat it asks whether to create topics or
  post everything to the main chat, then every chat picks the new look or the classic one (for old and third-party
  Telegram clients, which show rich messages as unsupported). Current choices are marked with ✓; run it again to
  change them. Only chat administrators can press the buttons. The web panel and `/status` show each chat's look
  and topic routing; `/status` also says when the new look is off on the server.

### Changed

- Classic notifications use the same layout as the new look and carry their links as coloured inline buttons.
- `/configure` works in regular groups too (it skips the topics step and posts to the main chat) instead of
  refusing them.
- `notifier_messages_sent_total` has a `format` label (`rich` / `classic`); dashboards that sum it by
  `messenger, result` keep working. The Grafana dashboard splits "Messages sent" by format and shows rich fallbacks.
- Database migration `0003` adds `format` (default `rich`) and `use_topics` (default on) to every chat, so an
  upgraded installation gets the new look with the same routing.
- `GET /health` and `/webhook/health` return the health report (same as the new `/healthz`) instead of `pong`,
  and answer `503` when the database or Telegram is not working. Monitors that compared the body with `pong`
  need to check the status code instead. The installer prints the report when the check fails.
- The database schema is now versioned (`schema_version` table, numbered SQL files in `storage/migrations/`).
  Pending migrations run at start-up, each in its own transaction; a failed one is rolled back and the bot stops
  with the name of the migration. Databases from 1.0.x are recognised and marked as version 1 without changes.
  A database written by a newer version is refused instead of being opened by an older binary.

### Fixed

- Push notifications for created and deleted branches repeated the branch label in English and Russian;
  they now show the action followed by the branch name.
- Pull requests from forks showed the source branch without its owner (often `main` → `main`); they now show
  `owner:branch`.
- A slow `setMyCommands` at start-up (Telegram answering `504` after minutes) kept the webhook port closed until it
  gave up; the command menu is now registered in the background.

## [1.0.1] — 2026-10-30

### Security

- Update `github.com/klauspost/compress` to 1.18.7 (indirect dependency of the Telegram client) to fix
  [GHSA-259r-337f-4rfw](https://github.com/advisories/GHSA-259r-337f-4rfw) / CVE-2026-63209
  (integer overflow and out-of-bounds write, severity high).

## [1.0.0] — 2026-10-30

First stable release: complete GitHub and GitLab support, one-command Linux installation and Docker image.

Pre-built binaries: Linux (amd64, arm64, armv7), macOS (Intel, Apple Silicon), Windows (amd64, arm64),
FreeBSD (amd64, arm64).

### Added

- **GitHub events:** `pull_request`, `pull_request_review`, `issues`, `issue_comment`, `release`, `workflow_run`,
  `fork`, `ping`; tag pushes are shown as "New tag" / "Tag deleted".
- **GitLab events:** Push, Tag Push, Merge Request, Issue, Confidential Issue, Note, Confidential Note, Pipeline and
  Release hooks. User links work with self-hosted GitLab.
- Forum topics for Pull Requests, Issues, Releases and CI/CD in addition to Stars and Pushes.
- Commands `/status`, `/lang`, `/version`, `/disconnect`; command list in Telegram's Menu button.
- Per-chat notification language.
- Webhook signature verification (GitHub `X-Hub-Signature-256`, GitLab `X-Gitlab-Token`) with per-repository secrets
  shown by `/connect` and an optional global `WEBHOOK_SECRET`.
- Notifications of a connected repository are delivered only to the chat it was connected from.
- Linux installer `scripts/install.sh` with a hardened systemd service (install, update with rollback, uninstall).
- `Dockerfile` (distroless, non-root) and `docker-compose.yml`.
- CI workflow (gofmt, vet, race tests, shellcheck, Docker build) and a Build workflow that cross-compiles all
  platforms on every push to `master`.
- Release binaries for linux/armv7, windows/arm64 and freebsd/arm64; the installer supports 32-bit ARM.
- Configuration: `BOT_LANG`, `DB_PATH`, `WEBHOOK_SECRET`, `NOTIFY_UNKNOWN_EVENTS`, `TELEGRAM_API_URL`;
  flags `--config` and `--db`; `/health` endpoint.
- Graceful shutdown on SIGINT/SIGTERM.
- Tests for handlers (real payload fixtures), server, storage, bot command parsing and translations.
- `CONTRIBUTING.md`, `SECURITY.md`, `.editorconfig`, `.gitattributes`.

### Changed

- Translations are embedded into the binary; the bot no longer depends on the working directory.
- Unsupported events (e.g. `check_suite`, `watch`) are ignored instead of posting "New event …" messages.
- `CHAT_ID` is optional (fallback only).
- `/configure` can be re-run to add new topics; it keeps the chat language.
- `/connect` accepts any GitHub/GitLab URL including self-hosted GitLab, keeps the secret on reconnect and works before
  `/configure`.
- Release workflow uses the Go version from `go.mod`, builds macOS arm64, produces static binaries and checksums.

### Fixed

- Commit messages, titles and file names containing `<`, `>` or `&` broke Telegram messages (HTML is now escaped).
- Cyrillic commit messages were cut in the middle of a character.
- `SERVER_ADDRESS` was ignored.
- Crash on commands sent by anonymous group admins.
- "FOREIGN KEY constraint failed" when `/connect` was used before `/configure`.
- `go vet` warnings; unused BoltDB dependency removed.

## [0.0.1] — 2026-05-16

### Added

- SQLite database with tables: chats, topics, repos, event_mapping
- Forum topic auto-creation via `/configure`
- Command `/connect` with webhook URL generation
- Command `/status` to view database contents
- Handler for GitHub `star` events
- Auto-detection of external IP for webhook URL
- HTTPS/HTTP toggle via `USE_HTTPS` env variable
- DOMAIN normalization (strips protocol and trailing slash)

### Changed

- Migrated from BoltDB to SQLite for better querying
- Improved `/configure` — saves chat first, then creates topics (fixes FK errors)
- All logs use i18n keys for localization

### Fixed

- FOREIGN KEY constraint failed on first `/configure`
- Wrong IP from VPN in `/connect` output
- HTML parsing error in `/help` (unsupported `<url>` tag)

[Unreleased]: https://github.com/marensovich/GitHub-GitLab-Notifier/compare/v2.4.0...HEAD
[2.4.0]: https://github.com/marensovich/GitHub-GitLab-Notifier/compare/v2.3.0...v2.4.0
[2.3.0]: https://github.com/marensovich/GitHub-GitLab-Notifier/compare/v2.2.0...v2.3.0
[2.2.0]: https://github.com/marensovich/GitHub-GitLab-Notifier/compare/v2.1.0...v2.2.0
[2.1.0]: https://github.com/marensovich/GitHub-GitLab-Notifier/compare/v2.0.0...v2.1.0
[2.0.0]: https://github.com/marensovich/GitHub-GitLab-Notifier/compare/v1.1.1...v2.0.0
[2.0.0-rc.1]: https://github.com/marensovich/GitHub-GitLab-Notifier/compare/v1.1.1...v2.0.0-rc.1
[1.1.1]: https://github.com/marensovich/GitHub-GitLab-Notifier/compare/v1.1.0...v1.1.1
[1.1.0]: https://github.com/marensovich/GitHub-GitLab-Notifier/compare/v1.0.1...v1.1.0
[1.0.1]: https://github.com/marensovich/GitHub-GitLab-Notifier/compare/v1.0.0...v1.0.1
[1.0.0]: https://github.com/marensovich/GitHub-GitLab-Notifier/compare/v.0.0.1...v1.0.0
[0.0.1]: https://github.com/marensovich/GitHub-GitLab-Notifier/releases/tag/v.0.0.1
