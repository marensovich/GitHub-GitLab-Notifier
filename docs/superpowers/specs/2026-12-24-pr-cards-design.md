# Live pull/merge request cards

Date: 2026-12-24 · Status: approved in conversation by the owner · Target: 2.1 · Builds on NTF-20/21/23

## Intent

Today every pull request event (opened, reviewed, merged) is a separate chat message. A card replaces them with
one message that is edited in place, so the chat has less noise and the current state of a PR is visible at a
glance. Editing a message notifies nobody, so important events also post a one-line reply to the card.

```
🟣 Merged · #12 Add dark mode
octo/hello · feature → main
Changes: +120 / −30, 5 files
Reviews: ✅ @anna · ❌ @oleg
[Open PR] [Files changed]

  ↳ 🟣 Pull request merged · #12 — @anna
```

## Goals

- One card per PR/MR and chat, in Telegram, Discord and MAX, with no new settings.
- **Status:** draft, open, closed or merged. A late event never brings an old status back; merged is terminal.
- **Reviews:** the last decision of each reviewer. GitHub: approved, changes requested; a dismissed review is
  removed. GitLab: approvals; a revoked approval is removed.
- **Replies** for: approved, changes requested (with the review text), merged, closed, reopened.
- **Silent updates** for: new commits, title or branch edits, conversion to draft, a dismissed review, a revoked
  approval, a single GitLab approval while more are required. They only edit an existing card and never post one.
- An important event whose card is missing or older than `outbox.edit_max_age_days` posts a new card with the
  accumulated state.

## Non-goals

- CI status inside the card, live GitLab CI jobs, cards for issues.
- "Changes requested" on GitLab: replies and marks for it are GitHub only in this version. Added after
  2.3: GitLab 19.3 reports submitted reviews as an update of `changes.reviewers`.
- API calls to GitHub or GitLab: the card is built from webhooks alone.

## Anti-goals

- Personal DMs change in any way (text, count or recipients).
- A PR event produces both a new card and a reply saying the same thing.
- A silent event posts a message in a chat that has no card.

## Approaches considered

1. **Stored PR state, card rendered again on every event (chosen).** The pattern of live CI: state survives
   restarts and failed sends, and out-of-order events merge correctly.
2. Edit the text of the last message. No state to keep, but review decisions and late events cannot be merged.
3. Ask the platform API for the PR on each event. Always complete, but needs a token for every repository.

For notifications, the owner chose the card with replies over the card alone, where a merge is easy to miss.

## Behaviour details

- **Handlers.** `Handle` stays as it is and keeps feeding personal DMs. PR handlers also return a card through a
  separate optional method; the server uses the card for chats and `Handle` for DMs. A review that is only a
  comment, and PR comments, are not part of the card and stay separate messages.
- **Facts missing from an event** (review events carry no change counts) are kept from the stored state.
- **Order.** The newer `updated_at` wins. At equal times merged wins, otherwise the later arrival. Each
  reviewer's decision is ordered by its own time.
- **Author.** Shown when known: always on GitHub, on GitLab only when the "open" event was seen, because other
  GitLab events name only who acted.
- **Reply after card.** Both are queued in one transaction, card first, and the per-chat order holds.
  The reply looks up the card's message when it is sent. If that message was first posted after the reply was
  queued, the card already announces the event and the reply is dropped. With editing disabled
  (`edit_max_age_days: 0`) every important event therefore posts a full card and no reply.
- **Missing card message.** The reply is sent as a normal message if the messenger cannot find the card.
- **Retention.** PR state is kept for 90 days after its last event. CI state keeps its present retention.

## Calls made while writing this down

- `ready_for_review` also gets a reply: it is a chat message today, and reviewers wait for it.
- The PR description is not in the card, as in the agreed sketch. The opening message shows it today.
- The one-line reply is always plain formatted text, also in chats with the rich look.

## Left to the builder

Package layout, names, locale wording, and how the reply is rendered in each messenger.
