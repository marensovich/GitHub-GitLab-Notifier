# Architecture

One process, one SQLite file. A webhook becomes a messenger-neutral notification, is stored in a send queue and
is sent by the adapter of each messenger. Chat commands go the opposite way: an adapter turns a messenger's
update into a `messenger.Command`, and the core answers it the same way for every messenger.

```
GitHub / GitLab ──► server ──► dispatcher ──► handler ──► notify.Notification
                       │                                        │
                       │  one row per subscribed chat (+ DMs)   ▼
                       └──────────────────────────────►  storage.outbox
                                                                │
                                         outbox: a worker per messenger, rate limits, retries
                                                                │
                              ┌─────────────────────────────────┼──────────────────────────┐
                              ▼                                 ▼                          ▼
                    messenger/telegram                 messenger/discord             messenger/max
                              │                                 │                          │
                              └──────── updates: Command / Press ┴──────────────────────────┘
                                                                ▼
                                                commands.Core (/connect, /configure, …)
```

## Packages

| Package | Responsibility |
|:--------|:---------------|
| `main.go`, `cmd.go` | Subcommands, loading `config.yaml`, building the adapters and wiring everything together; on shutdown waits for the adapters and the queue before the database closes |
| `internal/config` | `config.yaml` with `${VAR}` expansion and validation; `migrate-config` from a 1.x `.env` |
| `internal/server` | `/webhook`: finds the repository, checks the signature, deduplicates deliveries, queues one item per subscribed chat and per concerned person; `/health`; mounts the Discord and MAX endpoints |
| `internal/dispatcher`, `internal/handler`, `internal/platform` | Event name → handler → `notify.Notification` in a given language; event types and their categories |
| `internal/notify` | The notification: heading, item, repository, fields, quote, sections, notes, buttons, actor, time. It says *what* to show. `PlainText` renders it without messenger markup for panel previews or diagnostic tools |
| `internal/outbox` | Sends queued items: one worker per messenger, in order per chat, per-chat and global rate limits, retries, inactive chats, threads created on demand |
| `internal/messenger` | The adapter interface (`Messenger`, `Caps`, `Command`, `Press`, `Reply`) and the error classes every adapter maps its errors to |
| `internal/messenger/{telegram,discord,max}` | Rendering, sending, receiving updates, permissions and health for one messenger |
| `internal/commands` | Every chat command and button, written once against `messenger.Messenger` |
| `internal/branches` | Branch filters of subscriptions: patterns and the branch an event is about |
| `internal/webhooks` | Creates or updates a repository's webhook through the GitHub or GitLab API for `/webhook` |
| `internal/personal` | Who an event concerns (reviewers, assignees, mentions, pipeline author) and the `/link` token check |
| `storage` | SQLite access and the numbered migrations in `storage/migrations` |
| `internal/web` | The read-only panel |
| `internal/metrics`, `internal/i18n` | Prometheus text format; translations from `locales/` |

## Data model

- **Repository** (`repos_v2`): URL, platform, webhook secret.
- **Destination** (`destinations`): a chat in one messenger (`messenger`, `chat_id`), with its language, look,
  whether it uses threads, and `inactive` when the bot lost access. A private chat with a person is a destination
  too.
- **Thread** and **route** (`threads`, `routes`): a topic (Telegram) or forum post (Discord) of a destination,
  and which event category goes to which thread.
- **Subscription** (`subscriptions`): a repository posts to a destination. One repository can have many.
  `branches` limits it to some branches; `internal/branches` finds the branch of an event, and events without one pass.
- **Outbox item** (`outbox`): one message for one destination: the notification with its look and language, the
  thread it should go to, the attempt count, the next attempt time, the last error and the state (`pending`,
  `sending`, `done`, `dead`).
- **Person** and **account** (`people`, `accounts`): a messenger user, their DM destination and the GitHub/GitLab
  accounts they linked.
- **Delivery** (`deliveries`): the webhook log used for deduplication and the panel; metadata only.
- **Message** (`messages`): the last remote message ID for `(destination, event key)`, its actual chat, thread,
  rendering format, creation/update timestamps and accumulated state.
- **Outbox delivery link** (`outbox_deliveries`): each webhook represented by a shared outbound snapshot.
  All linked deliveries wait for all their destinations, and follow shared failures and redeliveries together.

Migrations run on start, in order, each once. Before the first 2.0 migration a 1.x database is copied to
`<db>.1x-backup`.

## Sending and errors

Keyed notifications use `Caps.Edit` and the optional `NotificationEditor` interface. A reference is used only
in the chat/thread where it was sent and while its original send time is within `outbox.edit_max_age_days`
(default 7; zero disables editing). Missing messages are sent again and their references replaced. The actual
format returned in `notify.Attempt` is retained, including a Telegram rich-to-classic fallback.

`Notification.State` is a map of named JSON entries: incoming entries replace entries with the same name;
absent entries survive. Future CI handlers can use job IDs as names. The reference/state and queue completion
are committed together. Remote requests remain at-least-once: a crash or uncertain network result between
the messenger call and its SQLite commit may cause a retry. References with no update within the edit window
are pruned hourly (7 days when editing is disabled).

`Outbox.EnqueueDelivery` marks snapshots eligible for coalescing before storage writes the webhook journal
and queue changes in one transaction. Pending snapshots match on destination, event key, thread and private-DM
membership scope. The newest payload wins, with named state entries accumulated. Source-specific event ordering
belongs to the handlers; coalescing itself uses arrival order.

An initial pending send stays immediately due. Edits wait `edit_debounce` (default 2s) after the latest change,
bounded by `edit_max_delay` (10s) after the first. `Notification.Final` skips that window; an observed final
snapshot keeps the queue entry urgent even if another snapshot arrives. Retry-after and ordinary retry
deadlines are separate lower bounds and can exceed the debounce maximum. Per-destination FIFO is retained.
Notification edits use the adapter's per-chat rate without burst, including final updates. The latest stored
message update anchors that spacing across event keys and process restarts. Local scheduling waits do not
consume a send token or count as failed API calls.

An in-flight row is immutable. New arrivals form one pending successor; when a request fails, its successor
is merged back into the retry with all delivery links, state and the retry floor intact. Claiming rechecks
the due time atomically, so a worker cannot claim a snapshot whose quiet window was extended after selection.
Scheduling and delivery links survive restarts. Completed CI events are final.

### Live CI

`internal/liveci` builds the message of a GitHub run attempt or a GitLab pipeline from a state stored in
`notification_states`; each event is merged into it in the transaction that queues the event.

- A GitHub attempt never runs again, so completed runs and jobs never go back. A GitLab pipeline keeps its ID when a
  job is retried. Its states have `Restarts` set: the later event wins, and a job that started after the end of the
  pipeline runs it again. Times are cut to whole seconds, because GitLab versions differ in precision.
- `GitLabJobHandler` returns update-only cards. Until a pipeline event arrives the state is `Partial` and nothing is
  sent, not even an edit.
- `Payload.OnNewResult` marks the reply about a result. `storage.OutboxItem.If` decides on it from the state before
  and after the event, so repeated and late events queue no reply.
- Pipeline messages follow the rules of `Payload.ReplyKey` and threads described for pull request cards below.

### Pull request cards

Handlers of pull/merge request events also implement `handler.CardHandler`. `Handle` still feeds personal DMs;
chats get the `Card`: a keyed snapshot built by `internal/livepr`, and sometimes a compact reply. The server queues
both in one transaction, card first. `livepr` merges snapshots with the stored state: the newer `updated_at` wins,
merged is terminal, each reviewer's decision has its own time, and facts an event lacks are kept.

- `Payload.UpdateOnly` rows edit an existing message and are completed without sending when there is none to edit.
  Two pending snapshots stay update-only only if both are; the stored state never passes its flag on, which is why
  `storage.EditSchedule` has `Reduce` next to `Merge`.
- `Payload.ReplyKey` rows reply to the message with that key. For cards, `messages.created_at` is the queue time of
  the newest event the message showed when it was posted. A reply queued no later than that is dropped, because the
  card already tells about the event. If the card is missing, the reply is sent without a link.
- A card is edited, and replied to, in the thread where it was posted, even if the chat's route has changed since. A
  card deleted together with its thread is posted again by the current route.
- `Outbox.RequeueDead` shows a redelivered card with the stored state, not with what the failed row knew.
- `notification_states.keep_until` keeps the state for 90 days after the last event; message references are pruned
  as before.

An adapter's `Send` returns an error that `messenger.Classify` sorts into a class, and the outbox acts on the
class, not on the messenger:

| Class | Outbox reaction |
|:------|:----------------|
| rate limited | wait as long as the messenger asked, for that chat only |
| temporary | retry later with a growing delay, up to 10 attempts |
| message not found (edit) | send a replacement and store its new ID |
| thread not found | forget the thread and send to the main chat, or create it again where a forum has no main chat |
| needs thread | create the thread (through `commands.Core.MakeThread`) and send again |
| chat moved | store the chat's new ID and send there |
| chat gone | mark the destination inactive; a command in that chat makes it active again |
| rejected | the message itself is refused: give up on it, keep the chat |

The health of a messenger is its last successful API call; when there was none recently, `Health` asks the API,
at most once per 30 seconds (`messenger.Probe`).

## Adding a messenger

1. **Config.** Add a struct to `config.Messengers` in `internal/config/config.go`, a `Messenger…` name constant,
   validation, and a commented section in `config.example.yaml`.
2. **Adapter.** Create `internal/messenger/<name>` with a type that implements `messenger.Messenger`:
   - `Caps` says what the messenger can do (threads, looks, buttons per row, rate limits, hidden commands);
     the core reads it instead of checking which messenger it is talking to.
   - `Run` receives updates and calls `Handler.HandleCommand` / `HandlePress`. If updates come over HTTP, also
     implement `http.Handler` and mount it in `main.go` next to the Discord and MAX paths.
   - `Send` renders a `notify.Notification` in the messenger's markup and maps every API error to a
     `messenger` class (wrap `ErrChatGone`, `ErrRejected`, `ErrThreadNotFound`, return `*RateLimited`, …).
   - `Reply`, `Edit` and `Answer` show command answers; `Reply.Text` is the small HTML subset of the locales
     (`b`, `i`, `code`, `a`), converted to the messenger's markup.
   - Implement `DirectMessenger` for personal DMs and `MemberChecker` for private-repository checks if the
     messenger can do them.
   - Never put the token in an error or a log line.
3. **Wiring.** Build the adapter in `main.go`, add it to the `ms` map and start its `Run` with the others.
4. **Tests.** Test the adapter against an `httptest` server that imitates the API (see the existing adapters);
   `internal/messenger/fake` is the in-memory adapter the core and outbox tests use.
5. **Docs.** A section in the README and a line in `CHANGELOG.md`.

No schema change is needed: destinations are keyed by messenger name.

## Adding an event

Register the event type in `internal/platform`, write a handler in `internal/handler` that returns a
`notify.Notification`, add translations to every file in `locales/`, and add a payload fixture with its golden
file. Each adapter renders the notification, so a new event needs no messenger code. The step-by-step guide with
an example is in [CONTRIBUTING.md](../CONTRIBUTING.md#adding-a-new-event-handler). If the event should also reach
people privately, teach `personal.Extract` who it concerns.
