package handler

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/liveci"
	"GitHub-GitLab-Notifier/internal/notify"
	"GitHub-GitLab-Notifier/internal/platform"
)

// maxFailedJobs is how many failed jobs a reply names.
const maxFailedJobs = 5

// gitlabCIStatus translates a pipeline or job status; ok is false for one
// the bot does not know.
func gitlabCIStatus(status string) (state, conclusion string, ok bool) {
	switch status {
	case "created", "waiting_for_resource", "waiting_for_callback", "preparing", "pending", "scheduled":
		return "queued", "", true
	case "running", "canceling":
		return "in_progress", "", true
	case "manual":
		return "manual", "", true
	case "success", "failed", "canceled", "skipped":
		return "completed", status, true
	}
	return "", "", false
}

// seconds drops the fraction: only some GitLab versions and events have it.
func seconds(t Timestamp) time.Time { return t.UTC().Truncate(time.Second) }

func latest(times ...time.Time) time.Time {
	var last time.Time
	for _, t := range times {
		if t.After(last) {
			last = t
		}
	}
	return last
}

func gitlabJobURL(projectURL string, id int64) string {
	if projectURL == "" {
		return ""
	}
	return fmt.Sprintf("%s/-/jobs/%d", projectURL, id)
}

// Card is the live message of the pipeline. The reply is sent only when the
// event gives the pipeline a new result.
func (h *GitLabPipelineHandler) Card(lang i18n.Lang, payload []byte) (*Card, error) {
	var dto GitLabPipelineDto
	if err := decode(lang, "Pipeline Hook", payload, &dto); err != nil {
		return nil, err
	}
	p, project := dto.ObjectAttributes, dto.Project
	key := eventMessageKey("gitlab", project.WebURL, "pipeline", int64(p.ID))
	status, conclusion, ok := gitlabCIStatus(p.Status)
	if key == "" || !ok || conclusion == "skipped" {
		return nil, nil
	}

	run := liveci.Run{
		Repo: project.PathWithNamespace, RepoURL: project.WebURL,
		Name: firstNonEmpty(p.Name, "Pipeline"), Number: dto.number(), URL: dto.url(),
		Branch: p.Ref, SHA: p.SHA, Actor: dto.User.Username, ActorURL: gitlabUserURL(project.WebURL, dto.User.Username),
		Status: status, Conclusion: conclusion, Stages: p.Stages,
		Updated: latest(seconds(p.CreatedAt), seconds(p.FinishedAt)),
	}
	if dto.Commit != nil {
		run.Commit, run.CommitURL = dto.Commit.Message, dto.Commit.URL
	}
	if p.Duration != nil {
		run.Duration = *p.Duration
	}
	jobs := map[string]liveci.Job{}
	for _, b := range dto.Builds {
		status, conclusion, ok := gitlabCIStatus(b.Status)
		if !ok || b.ID <= 0 {
			continue
		}
		j := liveci.Job{
			ID: b.ID, Name: b.Name, Stage: b.Stage, URL: gitlabJobURL(project.WebURL, b.ID),
			Status: status, Conclusion: conclusion, AllowFailure: b.AllowFailure,
			Created: seconds(b.CreatedAt), Started: seconds(b.StartedAt), Completed: seconds(b.FinishedAt),
		}
		run.Updated = latest(run.Updated, j.Created, j.Started, j.Completed)
		jobs[strconv.FormatInt(b.ID, 10)] = j
	}
	for id, j := range jobs {
		j.Seen = run.Updated
		jobs[id] = j
	}

	state := liveci.State{Run: run, Jobs: jobs, Restarts: true}
	c := &Card{Notification: liveci.Render(lang, key, state), ReplyOnNewResult: true}
	reply := notify.Notification{
		Compact: true,
		Item:    notify.Link{Text: fmt.Sprintf("#%d", run.Number), URL: run.URL},
		Actor:   c.Notification.Actor,
		Time:    run.Updated,
	}
	switch conclusion {
	case "failed":
		names := liveci.FailedJobs(state)
		if more := len(names) - maxFailedJobs; more > 0 {
			names = append(names[:maxFailedJobs], fmt.Sprintf("+%d", more))
		}
		reply.Heading, reply.Quote = i18n.T(lang, i18n.MsgPipelineFailed), strings.Join(names, ", ")
		c.Reply = &reply
	case "success":
		reply.Heading = i18n.T(lang, i18n.MsgPipelineFixed)
		c.Reply = &reply
	}
	return c, nil
}

// ─── Job Hook ───

// GitLabJobHandler adds the progress of jobs to the message of their
// pipeline. Alone a job event cannot make one: it lacks the pipeline's number.
type GitLabJobHandler struct{}

func (h *GitLabJobHandler) GetEventType() platform.EventType { return platform.GitLabJob }

func (h *GitLabJobHandler) Handle(i18n.Lang, []byte) (notify.Notification, error) {
	return notify.Notification{}, ErrSkip
}

func (h *GitLabJobHandler) Card(lang i18n.Lang, payload []byte) (*Card, error) {
	var dto struct {
		ID           int64         `json:"build_id"`
		Name         string        `json:"build_name"`
		Stage        string        `json:"build_stage"`
		Status       string        `json:"build_status"`
		ChangedAt    Timestamp     `json:"build_status_changed_at"`
		CreatedAt    Timestamp     `json:"build_created_at"`
		StartedAt    Timestamp     `json:"build_started_at"`
		FinishedAt   Timestamp     `json:"build_finished_at"`
		AllowFailure bool          `json:"build_allow_failure"`
		PipelineID   int64         `json:"pipeline_id"`
		Project      GitLabProject `json:"project"`
		Repository   struct {
			Homepage string `json:"homepage"`
		} `json:"repository"`
	}
	if err := decode(lang, "Job Hook", payload, &dto); err != nil {
		return nil, err
	}
	projectURL := firstNonEmpty(dto.Project.WebURL, dto.Repository.Homepage)
	key := eventMessageKey("gitlab", projectURL, "pipeline", dto.PipelineID)
	status, conclusion, ok := gitlabCIStatus(dto.Status)
	if key == "" || !ok || dto.ID <= 0 {
		return nil, nil
	}
	j := liveci.Job{
		ID: dto.ID, Name: dto.Name, Stage: dto.Stage, URL: gitlabJobURL(projectURL, dto.ID),
		Status: status, Conclusion: conclusion, AllowFailure: dto.AllowFailure,
		Created: seconds(dto.CreatedAt), Started: seconds(dto.StartedAt), Completed: seconds(dto.FinishedAt),
	}
	j.Seen = latest(j.Created, j.Started, j.Completed, seconds(dto.ChangedAt))
	state := liveci.State{Restarts: true, Jobs: map[string]liveci.Job{strconv.FormatInt(dto.ID, 10): j}}
	return &Card{Notification: liveci.Render(lang, key, state), UpdateOnly: true}, nil
}
