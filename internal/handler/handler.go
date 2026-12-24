package handler

import (
	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/notify"
	"GitHub-GitLab-Notifier/internal/platform"
	"errors"
)

// ErrSkip is returned by a handler when the event is valid but should not
// produce a notification (e.g. noisy PR actions or in-progress pipelines).
var ErrSkip = errors.New("event skipped")

// ErrPersonalOnly is returned with a notification that goes only to the
// people the event concerns (an assignment, a review request), not to chats.
var ErrPersonalOnly = errors.New("personal only")

// EventHandler processes a specific webhook event.
type EventHandler interface {
	// GetEventType returns the event type this handler processes.
	GetEventType() platform.EventType

	// Handle parses the JSON payload and returns the notification, with its
	// text in the requested language. Rendering is left to package notify.
	Handle(lang i18n.Lang, payload []byte) (notify.Notification, error)
}

// All returns every built-in event handler.
func All() []EventHandler {
	return []EventHandler{
		// GitHub
		&GitHubPingHandler{},
		&GitHubPushHandler{},
		&GitHubStarHandler{},
		&GitHubForkHandler{},
		&GitHubPullRequestHandler{},
		&GitHubPullRequestReviewHandler{},
		&GitHubIssuesHandler{},
		&GitHubIssueCommentHandler{},
		&GitHubReleaseHandler{},
		&GitHubWorkflowRunHandler{},
		&GitHubWorkflowJobHandler{},
		&GitHubDeploymentStatusHandler{},

		// GitLab
		&GitLabPushHandler{},
		&GitLabTagPushHandler{},
		&GitLabMergeRequestHandler{},
		&GitLabIssueHandler{Event: platform.GitLabIssue},
		&GitLabIssueHandler{Event: platform.GitLabConfidentialIssue},
		&GitLabNoteHandler{Event: platform.GitLabNote},
		&GitLabNoteHandler{Event: platform.GitLabConfidentialNote},
		&GitLabPipelineHandler{},
		&GitLabJobHandler{},
		&GitLabReleaseHandler{},
		&GitLabDeploymentHandler{},
	}
}
