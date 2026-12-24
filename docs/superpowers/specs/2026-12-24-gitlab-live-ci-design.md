# Live GitLab pipelines

Date: 2026-12-24 · Status: approved in conversation by the owner · Target: 2.2 · Builds on live GitHub CI and PR cards

## Intent

GitLab pipelines are only reported when they finish. They get what GitHub Actions has: one message per pipeline that
shows its progress. An edit notifies nobody, so a failure must not depend on people noticing one: it also posts a
short reply with sound.

## Goals

- One message per pipeline and chat with status, jobs, duration and a link to a failed job. No new bot settings.
- A reply when a pipeline fails, naming the failed jobs, and when a restart turns a failed pipeline into a passed
  one. An ordinary success, a cancellation and a manual stop post no reply.
- A retry is the same pipeline in GitLab, so the same message goes back to "running" and then to the new result.
- Jobs waiting for a manual start are shown as such. A failed job with `allow_failure` is marked, gets no
  "Failed job" button and is not named in the reply.

## Non-goals

- Replies for GitHub Actions; trigger jobs (bridges) in the job list; joining child pipelines with their parent.
- Changes to personal DMs. Skipped pipelines still post nothing.

## Approaches considered

1. **Pipeline events with Job events (chosen).** A Pipeline Hook is sent when the pipeline status changes and lists
   the jobs; a Job Hook is sent when a job changes, which is the progress in between. Pipeline events alone also work.
2. Pipeline events only. Simpler to set up, but nothing changes in the chat while the jobs run.
3. A new message per retry, as for GitHub. GitLab does not number retries, so they cannot be told apart reliably.

## Behaviour details

- **Order.** A pipeline event has no update time. Its time is the latest time in it (creation, finish, job times), in
  whole seconds, because GitLab versions differ in precision. The later event wins; at equal times the finished one.
- **Restart.** A finished pipeline runs again when a later active event arrives or a job started (or, when queued, was
  created) after the pipeline finished. A late event of the old run is not later than its finish and changes nothing.
- **Jobs.** A job ID never runs twice, so its progress never goes back; a skipped job may still run. Of several jobs
  with the same stage and name the newest one counts. Jobs are listed in stage order.
- **Job events never post a message.** They have no pipeline number or branch. They update an existing message or are
  remembered until the pipeline event arrives.
- **Replies** are decided together with the stored state, in the transaction that queues the event: the event must
  have given the pipeline a new result, and a success must follow a failure. A message that was first posted with the
  result on it needs no reply.
- With `outbox.edit_max_age_days: 0` only finished pipelines are posted, as before.
