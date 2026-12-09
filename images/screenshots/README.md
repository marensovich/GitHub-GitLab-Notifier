# Screenshots

Screenshots are captured from the current application, with English notifications and sample webhook data.
Notification content is produced by the real handlers and messenger adapters. The local panel uses its
production templates and a separate SQLite database filled with sample records.

Only the selected test conversation belongs in a messenger screenshot. Crop out unrelated conversations,
account details, tokens and webhook URLs. Do not redraw notification text or invent client UI.

Recorded CI stages: [queued](telegram-ci-queued.png), [running](telegram-ci-running.png),
[completed](telegram-ci-completed.png). These are separate captures of the same edited message.

The forum captures use the published `v2.0.0-rc.1` Windows binary with a separate English demo configuration.
`/configure` created all six topics; `/connect` subscribed the example repository; signed push and CI webhooks
went through the real HTTP server and outbox into their respective topics. The running and final rich CI
captures show the same remote message ID. Command crops contain only the bot's response; README captions name
the corresponding command. The displayed `notifier.example.com` URL and `readme-demo-only` secret are sample values.

Additional setup stages: [topic routing choice](telegram-configure-topics.png) and
[configuration complete](telegram-configure-complete.png).

Live Discord validation was deferred. No live MAX bot was available. Neither platform is represented by a fake
messenger screenshot.

## Reproduce the Telegram demo

Run from the repository root. Supply your own test chat ID and an ignored local `.env` file containing the bot
configuration. The helper sends real messages to the explicitly selected chat; it does not start polling or
replace a running bot's webhook. Keep the same demo database between CI phases to edit one message.

```bash
go run ./scripts/readme-demo -phase push -chat "$TEST_CHAT" -db /tmp/notifier-readme.db
go run ./scripts/readme-demo -phase queued -chat "$TEST_CHAT" -db /tmp/notifier-readme.db
go run ./scripts/readme-demo -phase running -chat "$TEST_CHAT" -db /tmp/notifier-readme.db
go run ./scripts/readme-demo -phase failed -chat "$TEST_CHAT" -db /tmp/notifier-readme.db
```

Capture the conversation between phases. For a forum topic, add `-thread "$TEST_TOPIC"`; use a separate demo
database for an independent screenshot sequence. The default language is English. Use a fresh database to
repeat a sequence after its final state: delayed events intentionally cannot regress completed jobs.

## Reproduce the local panel

```bash
go run ./scripts/readme-demo -phase panel -out /tmp/notifier-readme-panel
python -m http.server 18743 --bind 127.0.0.1 --directory /tmp/notifier-readme-panel
```

Open `http://127.0.0.1:18743/` and capture the rendered panel. The sample MAX destination illustrates panel
grouping; it does not demonstrate a live MAX delivery. Keep exported HTML and SQLite files out of the repository.
