// Package branches limits a subscription to some branches: it reads filters
// typed in chats and finds the branch an event is about.
package branches

import (
	"encoding/json"
	"slices"
	"strings"

	"GitHub-GitLab-Notifier/internal/platform"
)

// maxLength bounds a stored filter, so that messages listing it stay short.
const maxLength = 500

// Parse turns the words of a command into a filter: patterns separated by
// single spaces, "" for all branches. ok is false when they are no patterns.
func Parse(args []string) (filter string, ok bool) {
	words := strings.FieldsFunc(strings.Join(args, " "), func(r rune) bool { return r == ',' || r == ' ' })
	var patterns []string
	for _, w := range words {
		w = strings.TrimPrefix(w, "refs/heads/")
		if w == "*" || len(words) == 1 && strings.EqualFold(w, "all") {
			return "", true
		}
		// Characters git does not allow in names.
		if w == "" || strings.ContainsAny(w, "~^:?[\\") || strings.ContainsFunc(w, func(r rune) bool { return r < ' ' || r == 0x7f }) {
			return "", false
		}
		if !slices.Contains(patterns, w) {
			patterns = append(patterns, w)
		}
	}
	filter = strings.Join(patterns, " ")
	if filter == "" || len(filter) > maxLength {
		return "", false
	}
	return filter, true
}

// Match reports whether a filter lets an event about the branches through.
// Events without a branch always pass.
func Match(filter string, branches []string) bool {
	patterns := strings.Fields(filter)
	if len(patterns) == 0 || len(branches) == 0 {
		return true
	}
	for _, p := range patterns {
		for _, b := range branches {
			if matches(p, b) {
				return true
			}
		}
	}
	return false
}

// matches compares a name with a pattern in which * stands for any text.
func matches(pattern, name string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == name
	}
	first, last := parts[0], parts[len(parts)-1]
	if len(name) < len(first)+len(last) || !strings.HasPrefix(name, first) || !strings.HasSuffix(name, last) {
		return false
	}
	name = name[len(first) : len(name)-len(last)]
	for _, part := range parts[1 : len(parts)-1] {
		i := strings.Index(name, part)
		if i < 0 {
			return false
		}
		name = name[i+len(part):]
	}
	return true
}

// Of returns the branches an event is about: the pushed one, the one CI runs
// on, or the target of a pull or merge request (with the previous target when
// it changes). It is empty for other events, tags and unknown branches.
func Of(p platform.Platform, eventName string, payload []byte) []string {
	event := platform.FromEventName(p, eventName)
	if event == nil {
		return nil
	}
	type githubPull struct {
		Base struct {
			Ref string `json:"ref"`
		} `json:"base"`
	}
	var found []string
	switch *event {
	case platform.GitHubPush, platform.GitLabPush:
		var dto struct {
			Ref string `json:"ref"`
		}
		read(payload, &dto)
		if name, ok := strings.CutPrefix(dto.Ref, "refs/heads/"); ok {
			found = []string{name}
		}
	case platform.GitHubPullRequest:
		var dto struct {
			PullRequest githubPull `json:"pull_request"`
			Changes     struct {
				Base struct {
					Ref struct {
						From string `json:"from"`
					} `json:"ref"`
				} `json:"base"`
			} `json:"changes"`
		}
		read(payload, &dto)
		found = []string{dto.PullRequest.Base.Ref, dto.Changes.Base.Ref.From}
	case platform.GitHubPullRequestReview:
		var dto struct {
			Review struct {
				State string `json:"state"`
			} `json:"review"`
			PullRequest githubPull `json:"pull_request"`
		}
		read(payload, &dto)
		if dto.Review.State != "commented" { // comments are not filtered
			found = []string{dto.PullRequest.Base.Ref}
		}
	case platform.GitLabMergeRequest:
		var dto struct {
			ObjectAttributes struct {
				TargetBranch string `json:"target_branch"`
			} `json:"object_attributes"`
			Changes struct {
				TargetBranch struct {
					Previous string `json:"previous"`
				} `json:"target_branch"`
			} `json:"changes"`
		}
		read(payload, &dto)
		found = []string{dto.ObjectAttributes.TargetBranch, dto.Changes.TargetBranch.Previous}
	case platform.GitHubWorkflowRun, platform.GitHubWorkflowJob:
		type run struct {
			HeadBranch string `json:"head_branch"`
		}
		var dto struct {
			Run run `json:"workflow_run"`
			Job run `json:"workflow_job"`
		}
		read(payload, &dto)
		found = []string{dto.Run.HeadBranch, dto.Job.HeadBranch}
	case platform.GitLabPipeline, platform.GitLabJob:
		type ref struct {
			Ref string `json:"ref"`
			Tag bool   `json:"tag"`
		}
		var dto struct {
			ref
			Pipeline ref `json:"object_attributes"`
		}
		read(payload, &dto)
		for _, r := range []ref{dto.ref, dto.Pipeline} {
			// A job of a merge request names no branch.
			if !r.Tag && !strings.HasPrefix(r.Ref, "refs/") {
				found = append(found, r.Ref)
			}
		}
	}
	return slices.DeleteFunc(found, func(name string) bool { return name == "" })
}

// read ignores errors: handlers report payloads that cannot be read.
func read(payload []byte, dto any) { _ = json.Unmarshal(payload, dto) }
