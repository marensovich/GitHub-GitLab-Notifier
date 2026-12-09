package handler

import (
	"fmt"
	"strconv"
	"time"

	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/liveci"
	"GitHub-GitLab-Notifier/internal/notify"
	"GitHub-GitLab-Notifier/internal/platform"
)

type GitHubWorkflowJobHandler struct{}

func (*GitHubWorkflowJobHandler) GetEventType() platform.EventType { return platform.GitHubWorkflowJob }

func (*GitHubWorkflowJobHandler) Handle(lang i18n.Lang, payload []byte) (notify.Notification, error) {
	var dto struct {
		Action string `json:"action"`
		Job    struct {
			ID           int64     `json:"id"`
			RunID        int64     `json:"run_id"`
			Attempt      int       `json:"run_attempt"`
			Name         string    `json:"name"`
			WorkflowName string    `json:"workflow_name"`
			URL          string    `json:"html_url"`
			Branch       string    `json:"head_branch"`
			SHA          string    `json:"head_sha"`
			Conclusion   string    `json:"conclusion"`
			Created      time.Time `json:"created_at"`
			Started      time.Time `json:"started_at"`
			Completed    time.Time `json:"completed_at"`
		} `json:"workflow_job"`
		Repo GitHubRepository `json:"repository"`
	}
	if err := decode(lang, "workflow_job", payload, &dto); err != nil {
		return notify.Notification{}, err
	}
	switch dto.Action {
	case "queued", "in_progress", "completed":
	default:
		return notify.Notification{}, ErrSkip
	}
	j := dto.Job
	// Never guess the attempt: a job from a rerun must not mutate attempt 1.
	if j.ID <= 0 || j.RunID <= 0 || j.Attempt <= 0 {
		return notify.Notification{}, ErrSkip
	}
	key := eventMessageKey("github", dto.Repo.HTMLURL, "run", j.RunID)
	if key == "" {
		return notify.Notification{}, ErrSkip
	}
	s := liveci.State{Run: liveci.Run{Repo: dto.Repo.FullName, RepoURL: dto.Repo.HTMLURL,
		Name: j.WorkflowName, URL: fmt.Sprintf("%s/actions/runs/%d/attempts/%d", dto.Repo.HTMLURL, j.RunID, j.Attempt), Branch: j.Branch, SHA: j.SHA},
		Jobs: map[string]liveci.Job{strconv.FormatInt(j.ID, 10): {ID: j.ID, Name: j.Name, URL: j.URL, Status: dto.Action, Conclusion: j.Conclusion, Created: j.Created, Started: j.Started, Completed: j.Completed}}}
	return liveci.Render(lang, fmt.Sprintf("%s:%d", key, j.Attempt), s), nil
}
