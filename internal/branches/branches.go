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

// Refs are the branches an event is about.
type Refs struct {
	// Names are compared with the filter; one that passes is enough.
	Names []string
	// Source is the branch a pull or merge request comes from, "" when it is
	// in a fork. It can only be excluded.
	Source string
}

// Parse turns the words of a command into a filter: patterns separated by
// single spaces, "" for all branches. A pattern after "!" is an exclusion. ok
// is false when the words are no patterns or leave no branch.
func Parse(args []string) (filter string, ok bool) {
	words := strings.FieldsFunc(strings.Join(args, " "), func(r rune) bool { return r == ',' || r == ' ' })
	var patterns []string
	for _, w := range words {
		name, excluded := strings.CutPrefix(w, "!")
		name = strings.TrimPrefix(name, "refs/heads/")
		// Characters git does not allow in names. A second "!" is a typo.
		if name == "" || excluded && name[0] == '!' || strings.ContainsAny(name, "~^:?[\\") ||
			strings.ContainsFunc(name, func(r rune) bool { return r < ' ' || r == 0x7f }) {
			return "", false
		}
		if excluded {
			name = "!" + name
		}
		if !slices.Contains(patterns, name) {
			patterns = append(patterns, name)
		}
	}
	if len(patterns) == 0 {
		return "", false
	}
	included, excluded := Split(strings.Join(patterns, " "))
	if slices.Contains(included, "*") || len(included) == 1 && strings.EqualFold(included[0], "all") {
		included = nil
		patterns = slices.DeleteFunc(patterns, func(p string) bool { return p[0] != '!' })
	}
	dropped := func(pattern string) bool { return matchesAny(excluded, pattern) }
	if dropped("*") || len(included) > 0 && !slices.ContainsFunc(included, func(p string) bool { return !dropped(p) }) {
		return "", false
	}
	if filter = strings.Join(patterns, " "); len(filter) > maxLength {
		return "", false
	}
	return filter, true
}

// Split returns the patterns of a filter and its exclusions without the "!".
// No patterns mean all branches.
func Split(filter string) (included, excluded []string) {
	for _, p := range strings.Fields(filter) {
		if name, ok := strings.CutPrefix(p, "!"); ok {
			excluded = append(excluded, name)
		} else {
			included = append(included, p)
		}
	}
	return included, excluded
}

// Match reports whether a filter lets an event about the branches through.
// Exclusions win, in any order. Events without a branch always pass.
func Match(filter string, refs Refs) bool {
	included, excluded := Split(filter)
	if refs.Source != "" && matchesAny(excluded, refs.Source) {
		return false
	}
	return len(refs.Names) == 0 || slices.ContainsFunc(refs.Names, func(name string) bool {
		return (len(included) == 0 || matchesAny(included, name)) && !matchesAny(excluded, name)
	})
}

func matchesAny(patterns []string, name string) bool {
	return slices.ContainsFunc(patterns, func(p string) bool { return matches(p, name) })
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
// on or deploys, or the target of a pull or merge request (with the previous target when
// it changes). It is empty for other events, tags and unknown branches.
func Of(p platform.Platform, eventName string, payload []byte) Refs {
	event := platform.FromEventName(p, eventName)
	if event == nil {
		return Refs{}
	}
	type githubRef struct {
		Ref  string `json:"ref"`
		Repo struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
	}
	type githubPull struct {
		Head githubRef `json:"head"`
		Base githubRef `json:"base"`
	}
	var found []string
	source := ""
	own := func(pr githubPull) string {
		if pr.Head.Repo != pr.Base.Repo {
			return "" // a branch of a fork
		}
		return pr.Head.Ref
	}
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
		source = own(dto.PullRequest)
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
			source = own(dto.PullRequest)
		}
	case platform.GitLabMergeRequest:
		var dto struct {
			ObjectAttributes struct {
				TargetBranch    string `json:"target_branch"`
				SourceBranch    string `json:"source_branch"`
				TargetProjectID int64  `json:"target_project_id"`
				SourceProjectID int64  `json:"source_project_id"`
			} `json:"object_attributes"`
			Changes struct {
				TargetBranch struct {
					Previous string `json:"previous"`
				} `json:"target_branch"`
			} `json:"changes"`
		}
		read(payload, &dto)
		found = []string{dto.ObjectAttributes.TargetBranch, dto.Changes.TargetBranch.Previous}
		if dto.ObjectAttributes.SourceProjectID == dto.ObjectAttributes.TargetProjectID {
			source = dto.ObjectAttributes.SourceBranch
		}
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
	case platform.GitHubDeploymentStatus:
		var dto struct {
			Deployment struct {
				Ref string `json:"ref"`
				SHA string `json:"sha"`
			} `json:"deployment"`
		}
		read(payload, &dto)
		if d := dto.Deployment; d.Ref != d.SHA { // else a bare commit
			found = []string{strings.TrimPrefix(d.Ref, "refs/heads/")}
		}
	case platform.GitLabDeployment:
		var dto struct {
			Ref string `json:"ref"`
		}
		read(payload, &dto)
		found = []string{dto.Ref}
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
	return Refs{Names: slices.DeleteFunc(found, func(name string) bool { return name == "" }), Source: source}
}

// read ignores errors: handlers report payloads that cannot be read.
func read(payload []byte, dto any) { _ = json.Unmarshal(payload, dto) }
