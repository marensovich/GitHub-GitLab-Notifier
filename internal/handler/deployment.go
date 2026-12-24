package handler

import (
	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/notify"
	"GitHub-GitLab-Notifier/internal/platform"
	"strings"
	"time"
)

// deployView describes a finished deployment on either platform.
type deployView struct {
	OK            bool
	Repo, RepoURL string
	Environment   string
	// SiteURL is the deployed site, LogURL the job that deployed it. Both can
	// be empty.
	SiteURL, LogURL string
	// Ref is a branch or a tag, empty when a bare commit was deployed.
	Ref            string
	SHA, CommitURL string
	CommitMsg      string
	Actor          string
	ActorURL       string
	// Reason is what the deploying tool says about a failure.
	Reason string
	Time   time.Time
}

func (d deployView) notification(lang i18n.Lang) notify.Notification {
	v := itemView{
		Heading: i18n.T(lang, i18n.MsgDeployed),
		Repo:    d.Repo, RepoURL: d.RepoURL,
		Title: d.Environment, URL: firstNonEmpty(d.SiteURL, d.LogURL),
		Actor: d.Actor, ActorURL: d.ActorURL,
		Time: d.Time,
	}
	style := notify.StyleSuccess
	if d.OK {
		if d.SiteURL != "" {
			v.Buttons = append(v.Buttons, button(lang, i18n.MsgBtnOpenSite, d.SiteURL, notify.StylePrimary))
		}
	} else {
		// The site still runs the previous version: the log matters.
		v.Heading, v.URL, v.Body = i18n.T(lang, i18n.MsgDeployFailed), d.LogURL, d.Reason
		style = notify.StyleDanger
	}
	if d.LogURL != "" {
		v.Buttons = append(v.Buttons, button(lang, i18n.MsgBtnOpenRun, d.LogURL, style))
	}

	var commit []notify.Part
	if d.SHA != "" {
		commit = append(commit, notify.L(shortSHA(d.SHA), d.CommitURL))
	}
	if msg := firstLine(d.CommitMsg); msg != "" {
		if len(commit) > 0 {
			commit = append(commit, notify.T(" "))
		}
		commit = append(commit, notify.T(truncate(msg, 70)))
	}
	if d.Ref != "" {
		v.Fields = append(v.Fields, field(lang, i18n.MsgFieldBranch, notify.C(d.Ref)))
	}
	v.Fields = append(v.Fields, field(lang, i18n.MsgFieldCommit, commit...))
	return v.notification()
}

// ─── deployment_status ───

// GitHubDeploymentStatusDto is the payload of the deployment_status event.
type GitHubDeploymentStatusDto struct {
	DeploymentStatus struct {
		State          string    `json:"state"`
		Environment    string    `json:"environment"`
		Description    string    `json:"description"`
		EnvironmentURL string    `json:"environment_url"`
		LogURL         string    `json:"log_url"`
		TargetURL      string    `json:"target_url"`
		CreatedAt      Timestamp `json:"created_at"`
	} `json:"deployment_status"`
	Deployment struct {
		Ref         string     `json:"ref"`
		SHA         string     `json:"sha"`
		Environment string     `json:"environment"`
		Creator     GitHubUser `json:"creator"`
	} `json:"deployment"`
	Repository GitHubRepository `json:"repository"`
}

// GitHubDeploymentStatusHandler reports the result of a deployment. Other
// states (queued, in_progress, inactive, ...) are quiet.
type GitHubDeploymentStatusHandler struct{}

func (h *GitHubDeploymentStatusHandler) GetEventType() platform.EventType {
	return platform.GitHubDeploymentStatus
}

func (h *GitHubDeploymentStatusHandler) Handle(lang i18n.Lang, payload []byte) (notify.Notification, error) {
	var dto GitHubDeploymentStatusDto
	if err := decode(lang, "deployment_status", payload, &dto); err != nil {
		return notify.Notification{}, err
	}
	status, d := dto.DeploymentStatus, dto.Deployment
	switch status.State {
	case "success", "failure", "error":
	default:
		return notify.Notification{}, ErrSkip
	}
	v := deployView{
		OK:   status.State == "success",
		Repo: dto.Repository.FullName, RepoURL: dto.Repository.HTMLURL,
		Environment: firstNonEmpty(status.Environment, d.Environment),
		SiteURL:     status.EnvironmentURL, LogURL: firstNonEmpty(status.LogURL, status.TargetURL),
		SHA:   d.SHA,
		Actor: d.Creator.Login, ActorURL: d.Creator.HTMLURL,
		Reason: strings.TrimSpace(status.Description), Time: status.CreatedAt.Time,
	}
	if d.Ref != d.SHA {
		v.Ref = branchName(d.Ref)
	}
	if d.SHA != "" && v.RepoURL != "" {
		v.CommitURL = v.RepoURL + "/commit/" + d.SHA
	}
	return v.notification(lang), nil
}

// ─── Deployment Hook ───

// GitLabDeploymentDto is the payload of the "Deployment Hook" event.
type GitLabDeploymentDto struct {
	Status          string        `json:"status"`
	StatusChangedAt Timestamp     `json:"status_changed_at"`
	Environment     string        `json:"environment"`
	ExternalURL     string        `json:"environment_external_url"`
	DeployableURL   string        `json:"deployable_url"`
	Ref             string        `json:"ref"`
	ShortSHA        string        `json:"short_sha"`
	CommitURL       string        `json:"commit_url"`
	CommitTitle     string        `json:"commit_title"`
	User            GitLabUser    `json:"user"`
	Project         GitLabProject `json:"project"`
}

// GitLabDeploymentHandler reports the result of a deployment. Other statuses
// (running, blocked, canceled, approved, ...) are quiet.
type GitLabDeploymentHandler struct{}

func (h *GitLabDeploymentHandler) GetEventType() platform.EventType {
	return platform.GitLabDeployment
}

func (h *GitLabDeploymentHandler) Handle(lang i18n.Lang, payload []byte) (notify.Notification, error) {
	var dto GitLabDeploymentDto
	if err := decode(lang, "Deployment Hook", payload, &dto); err != nil {
		return notify.Notification{}, err
	}
	if dto.Status != "success" && dto.Status != "failed" {
		return notify.Notification{}, ErrSkip
	}
	return deployView{
		OK:   dto.Status == "success",
		Repo: dto.Project.PathWithNamespace, RepoURL: dto.Project.WebURL,
		Environment: dto.Environment, SiteURL: dto.ExternalURL, LogURL: dto.DeployableURL,
		Ref: dto.Ref, SHA: dto.ShortSHA, CommitURL: dto.CommitURL, CommitMsg: dto.CommitTitle,
		Actor: dto.User.Username, ActorURL: gitlabUserURL(dto.Project.WebURL, dto.User.Username),
		Time: dto.StatusChangedAt.Time,
	}.notification(lang), nil
}
