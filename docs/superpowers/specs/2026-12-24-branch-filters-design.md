# Branch filters

Date: 2026-12-24 · Status: approved in conversation by the owner · Target: 2.2

## Intent

A chat subscribed to a repository gets events of every branch. A team chat often cares only about `main` or the
release branches. Each chat can now limit a repository to some branches.

## Behaviour

- `/branches <url> main release/*` sets the filter, `/branches <url>` shows it, `/branches <url> all` removes it.
  `/status` shows it next to the repository. Whoever can use `/connect` can use it.
- The filter belongs to the subscription: one chat and one repository. No filter means all branches, so an upgrade
  changes nothing. Connecting again keeps it; disconnecting removes it.
- `*` stands for any part of a name, slashes included. Names are case-sensitive, as in git.

| Event | Compared branch |
|:--|:--|
| push, branch created or deleted | the branch |
| CI | the branch it runs on |
| pull/merge request cards and their replies | the target branch, and the previous one when it changes |
| everything else, tags, personal DMs | not filtered |

- A review that only comments is a comment: not filtered. A GitLab tag pipeline is a tag. GitHub does not tell a tag
  from a branch in CI events, so a tag there needs a pattern such as `v*`.
- An event of a filtered kind whose branch is unknown is sent: a filter must not lose events silently.
- A chat that is subscribed and is also somebody's DM still gets the personal message when the filter drops the event.

### Exclusions (added 2026-12-25 for the next release)

- `!pattern` excludes branches. Exclusions win whatever the order; without other patterns the rest of the branches pass.
- An exclusion is also compared with the source branch of a pull/merge request, unless it is in a fork. Comparing only
  the target would hide the pushes of `dependabot/*` but not its pull requests, which are the noise.
- A filter whose exclusions leave none of its patterns is rejected.

## Approaches considered

1. **A command with a list of patterns (chosen).** The same in all messengers.
2. Buttons in `/configure`: no way to type a pattern, and the bot does not know the branches.
3. Exclusions as well: more flexible, harder to explain. Added later, see above.

## Plan

- [x] `internal/branches`: `Parse`, `Match`, `Of(platform, event, payload)`.
- [x] `storage`: migration 0011 `subscriptions.branches`; `SetBranchFilter`, `BranchFilters`.
- [x] `internal/server`: skip filtered subscriptions in `items`.
- [x] `/branches`, `/status`, Discord options, both locales.
- [x] README, ARCHITECTURE, CHANGELOG; the full suite; review of the diff.
