package handler

import (
	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/livepr"
	"GitHub-GitLab-Notifier/internal/notify"
	"fmt"
	"strings"
	"time"
)

// Card is how chats see an event of a pull or merge request or a CI
// run: a message edited in place, and sometimes a one-line reply to it.
type Card struct {
	// Notification is the card as this event alone knows it; the outbox
	// merges it with the stored state.
	Notification notify.Notification
	// UpdateOnly means the event edits an existing card but never posts one.
	UpdateOnly bool
	// Reply is nil when the event is not worth a notification of its own.
	Reply *notify.Notification
	// ReplyOnNewResult sends Reply only when the stored state says that the
	// event made the pipeline fail, or pass after a failure.
	ReplyOnNewResult bool
}

// CardHandler is implemented by handlers whose events belong to a card.
type CardHandler interface {
	// Card returns nil when the event is not part of a card; the result of
	// Handle applies then.
	Card(lang i18n.Lang, payload []byte) (*Card, error)
}

// cardEvent describes one event of a card.
type cardEvent struct {
	key        string
	state      livepr.State
	updateOnly bool

	// replyKey is the heading of the reply, "" for none.
	replyKey string
	replyURL string
	actor    notify.Link
	quote    string
}

func (e cardEvent) card(lang i18n.Lang) *Card {
	if e.key == "" {
		return nil
	}
	c := &Card{Notification: livepr.Render(lang, e.key, e.state), UpdateOnly: e.updateOnly}
	c.Notification.Final = !e.updateOnly
	if e.replyKey != "" {
		c.Reply = &notify.Notification{
			Compact: true,
			Heading: i18n.T(lang, e.replyKey),
			Item:    notify.Link{Text: e.state.PR.Ref, URL: e.replyURL},
			Actor:   e.actor,
			Quote:   e.quote,
			Time:    c.Notification.Time,
		}
	}
	return c
}

func oneReview(login, url string, d livepr.Decision, at time.Time) map[string]livepr.Review {
	if login == "" {
		return nil
	}
	return map[string]livepr.Review{strings.ToLower(login): {Login: login, URL: url, Decision: d, At: at}}
}

// githubPR is the card state a pull_request object describes.
func githubPR(pr GitHubPullRequest, repo GitHubRepository, action string) livepr.PR {
	status := livepr.Open
	switch {
	case pr.Merged || !pr.MergedAt.IsZero():
		status = livepr.Merged
	case pr.State == "closed" || pr.State == "" && action == "closed":
		status = livepr.Closed
	}
	files := ""
	if pr.HTMLURL != "" {
		files = pr.HTMLURL + "/files"
	}
	return livepr.PR{
		Repo: repo.FullName, RepoURL: repo.HTMLURL,
		Ref: fmt.Sprintf("#%d", pr.Number), Title: pr.Title, URL: pr.HTMLURL, FilesURL: files,
		Source: prSource(pr, repo.FullName), Target: pr.Base.Ref,
		Author: pr.User.Login, AuthorURL: pr.User.HTMLURL,
		Status: status, Draft: pr.Draft,
		HasStats: pr.ChangedFiles > 0, Additions: pr.Additions, Deletions: pr.Deletions,
		Files: pr.ChangedFiles, Commits: pr.Commits,
		Updated: pr.UpdatedAt.Time,
	}
}

func (h *GitHubPullRequestHandler) Card(lang i18n.Lang, payload []byte) (*Card, error) {
	var dto GitHubPullRequestDto
	if err := decode(lang, "pull_request", payload, &dto); err != nil {
		return nil, err
	}
	pr := dto.PullRequest
	e := cardEvent{
		key:      eventMessageKey("github", dto.Repository.HTMLURL, "pr", int64(pr.Number)),
		state:    livepr.State{PR: githubPR(pr, dto.Repository, dto.Action)},
		replyURL: pr.HTMLURL,
		actor:    actor(dto.Sender.Login, dto.Sender.HTMLURL),
	}
	switch dto.Action {
	case "opened":
	case "closed":
		e.replyKey = i18n.MsgPRClosed
		if e.state.PR.Status == livepr.Merged {
			e.replyKey = i18n.MsgPRMerged
		}
	case "reopened":
		e.replyKey = i18n.MsgPRReopened
	case "ready_for_review":
		e.replyKey = i18n.MsgPRReady
	case "synchronize", "edited", "converted_to_draft":
		e.updateOnly = true
	default:
		return nil, nil
	}
	return e.card(lang), nil
}

func (h *GitHubPullRequestReviewHandler) Card(lang i18n.Lang, payload []byte) (*Card, error) {
	var dto GitHubPullRequestReviewDto
	if err := decode(lang, "pull_request_review", payload, &dto); err != nil {
		return nil, err
	}
	pr, review := dto.PullRequest, dto.Review
	e := cardEvent{
		key:      eventMessageKey("github", dto.Repository.HTMLURL, "pr", int64(pr.Number)),
		state:    livepr.State{PR: githubPR(pr, dto.Repository, "")},
		replyURL: firstNonEmpty(review.HTMLURL, pr.HTMLURL),
		actor:    actor(review.User.Login, review.User.HTMLURL),
		quote:    review.Body,
	}
	decision, at := livepr.Withdrawn, review.SubmittedAt.Time
	switch {
	case dto.Action == "submitted" && review.State == "approved":
		decision, e.replyKey = livepr.Approved, i18n.MsgReviewApproved
	case dto.Action == "submitted" && review.State == "changes_requested":
		decision, e.replyKey = livepr.ChangesRequested, i18n.MsgReviewChangesRequested
	case dto.Action == "dismissed":
		// submitted_at tells which review it is: the person may have given a
		// newer one since.
		e.updateOnly, decision = true, livepr.Dismissed
		if at.IsZero() {
			at = pr.UpdatedAt.Time
		}
	default:
		return nil, nil
	}
	e.state.Reviews = oneReview(review.User.Login, e.replyURL, decision, at)
	return e.card(lang), nil
}

func (h *GitLabMergeRequestHandler) Card(lang i18n.Lang, payload []byte) (*Card, error) {
	var dto GitLabMergeRequestDto
	if err := decode(lang, "Merge Request Hook", payload, &dto); err != nil {
		return nil, err
	}
	mr := dto.ObjectAttributes
	userURL := gitlabUserURL(dto.Project.WebURL, dto.User.Username)
	pr := livepr.PR{
		Repo: dto.Project.PathWithNamespace, RepoURL: dto.Project.WebURL,
		Ref: fmt.Sprintf("!%d", mr.IID), Title: mr.Title, URL: mr.URL, MR: true,
		Source: mr.SourceBranch, Target: mr.TargetBranch,
		Status: livepr.Open, Draft: mr.Draft || mr.WorkInProgress, Updated: mr.UpdatedAt.Time,
	}
	if mr.URL != "" {
		pr.FilesURL = mr.URL + "/diffs"
	}
	switch {
	case mr.State == "merged" || mr.State == "" && mr.Action == "merge":
		pr.Status = livepr.Merged
	case mr.State == "closed" || mr.State == "" && mr.Action == "close":
		pr.Status = livepr.Closed
	}

	e := cardEvent{
		key:      eventMessageKey("gitlab", dto.Project.WebURL, "mr", int64(mr.IID)),
		replyURL: mr.URL,
		actor:    actor(dto.User.Username, userURL),
	}
	decision := livepr.Decision("")
	switch mr.Action {
	case "open":
		// The payload has no author, only the user who acted.
		pr.Author, pr.AuthorURL = dto.User.Username, userURL
	case "close":
		e.replyKey = i18n.MsgMRClosed
	case "merge":
		e.replyKey = i18n.MsgMRMerged
	case "reopen":
		e.replyKey = i18n.MsgMRReopened
	case "approved":
		e.replyKey, decision = i18n.MsgMRApproved, livepr.Approved
	case "approval":
		e.updateOnly, decision = true, livepr.Approved
	case "unapproved", "unapproval":
		e.updateOnly, decision = true, livepr.Withdrawn
	case "update":
		e.updateOnly = true
		e.state.Reviews = dto.Changes.Reviewers.reviews(dto.User.Username, mr.URL, pr.Updated)
		if e.state.Reviews[strings.ToLower(dto.User.Username)].Decision == livepr.ChangesRequested {
			e.updateOnly, e.replyKey = false, i18n.MsgReviewChangesRequested
		}
	default:
		return nil, nil
	}
	e.state.PR = pr
	if mr.SystemAction == "approvals_reset_on_push" {
		// GitLab does not document whose approval such an event is about.
		e.state.Reset, decision = true, ""
	}
	if decision != "" {
		e.state.Reviews = oneReview(dto.User.Username, mr.URL, decision, pr.Updated)
	}
	return e.card(lang), nil
}
