# Live GitLab Pipelines Implementation Plan

**Goal:** one live message per GitLab pipeline, with replies on failure and recovery.

**Architecture:** `internal/liveci` learns states that can restart; the pipeline handler and a new job handler return a
`handler.Card`; the outbox queues a result reply only when the stored state says the result is new.

**Spec:** `docs/superpowers/specs/2026-12-24-gitlab-live-ci-design.md`

## Constraints

- GitHub behaviour and stored JSON do not change: new fields are `omitempty`/`omitzero`.
- Every behaviour gets a test that fails first. English commits, Angular subject, detailed body, no trailers.

### Task 1: restartable state (`internal/liveci`)

- [ ] Tests: retry reopens; late events do not; any arrival order gives one state; retried and skipped jobs;
  manual and allowed failures in the rendered message; `NewResult`.
- [ ] `State.Restarts`, `Run.{Stages,Duration}`, `State.Last` (previous passed/failed result),
  `Job.{Stage,AllowFailure,Seen}`; `Restarts(n)`, `NewResult(before *State, after State) bool`, `FailedJobs(State)`.

### Task 2: events (`internal/handler`, `internal/platform`)

- [ ] `GitLabJob` event type ("Job Hook", CI topic); `GitLabJobHandler`: `Handle` skips, `Card` is update-only.
- [ ] `GitLabPipelineHandler.Card`; `Handle` stays for DMs. `Card.ReplyOnNewResult`.

### Task 3: replies (`internal/outbox`, `storage`, `internal/server`)

- [ ] `storage.OutboxItem.If(before, after)` for a row that follows an aggregate; `Payload.OnNewResult`.
- [ ] GitLab messages are edited and replied to where they were posted, like PR cards.
- [ ] End to end: signed webhooks to the Telegram adapter: run, fail, retry, fix, duplicates, late events.

### Task 4: docs

- [ ] README, `connect_gitlab` in both locales, ARCHITECTURE, CHANGELOG.
- [ ] `go vet ./...`, `gofmt -l .`, `go test ./...`, then a review of the whole diff.
