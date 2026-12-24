package handler

import (
	"GitHub-GitLab-Notifier/internal/platform"
	"testing"
)

func TestGitLabHandlers(t *testing.T) {
	runHandlerCases(t, []handlerCase{
		{
			fixture: "gitlab/push_hook/basic.json",
			event:   platform.GitLabPush,
			contains: []string{
				`<b><a href="https://gitlab.example.com/group/app">group/app</a></b>`,
				`/-/tree/master">master</a>`,
				`<a href="https://gitlab.example.com/dev1">@dev1</a>`,
				"Commits: <b>25</b>",
				"Update Catalan translation",
				"…and 23 more",
				"<code>CHANGELOG</code>",
				`https://gitlab.example.com/group/app/-/compare/95790bf891e76fee5e1747ab589903a6a1f80f22...da1560886d4f094c3e6c9ef40349f7d38b5d27d7`,
			},
			absent: []string{"github.com"},
		},
		{
			fixture:  "gitlab/tag_push_hook/basic.json",
			event:    platform.GitLabTagPush,
			contains: []string{"New tag", `<a href="https://gitlab.example.com/group/app/-/tags/v1.0.0">v1.0.0</a>`, "@dev1"},
		},
		{
			fixture: "gitlab/merge_request_hook/open.json",
			event:   platform.GitLabMergeRequest,
			contains: []string{
				"New merge request",
				`<a href="https://gitlab.example.com/group/app/-/merge_requests/3">!3 MS-Viewer update</a>`,
				"<code>ms-viewer</code> → <code>master</code>",
				"Adds a &lt;viewer&gt; &amp; fixes bugs",
			},
		},
		{
			fixture:  "gitlab/merge_request_hook/merge.json",
			event:    platform.GitLabMergeRequest,
			contains: []string{"Merge request merged", "!3"},
			absent:   []string{"blockquote"},
		},
		{
			fixture: "gitlab/merge_request_hook/update.json",
			event:   platform.GitLabMergeRequest,
			skip:    true,
		},
		{
			fixture:  "gitlab/issue_hook/open.json",
			event:    platform.GitLabIssue,
			contains: []string{"New issue", "#23", "New API: create/update/delete file", "Create new API"},
		},
		{
			fixture:  "gitlab/issue_hook/open.json",
			event:    platform.GitLabConfidentialIssue,
			contains: []string{"New issue", "#23"},
		},
		{
			fixture:  "gitlab/note_hook/merge_request.json",
			event:    platform.GitLabNote,
			contains: []string{"New comment on merge request", "!1", "This MR needs work.", "note_1244"},
		},
		{
			fixture:  "gitlab/note_hook/commit.json",
			event:    platform.GitLabNote,
			contains: []string{"New comment on commit", ">cfe32cf Add submodule<"},
		},
		{
			fixture: "gitlab/note_hook/snippet.json",
			event:   platform.GitLabNote,
			skip:    true,
		},
		{
			fixture: "gitlab/pipeline_hook/failed.json",
			event:   platform.GitLabPipeline,
			contains: []string{
				"CI failed",
				`<a href="https://gitlab.example.com/group/app/-/pipelines/31">#3 Pipeline`,
				"Pipeline for branch: master",
				">bcbb5ec<",
				"1h 2m 5s",
			},
		},
		{
			fixture: "gitlab/pipeline_hook/running.json",
			event:   platform.GitLabPipeline,
			skip:    true,
		},
		{
			fixture:  "gitlab/deployment_hook/success.json",
			event:    platform.GitLabDeployment,
			contains: []string{"Deployed", `<a href="https://staging.example.com">staging</a>`, "<code>master</code>", "Add new file", "@dev1"},
		},
		{
			fixture:  "gitlab/deployment_hook/failed.json",
			event:    platform.GitLabDeployment,
			contains: []string{"Deployment failed", `<a href="https://gitlab.example.com/group/app/-/jobs/796">staging</a>`},
		},
		{
			fixture: "gitlab/deployment_hook/running.json",
			event:   platform.GitLabDeployment,
			skip:    true,
		},
		{
			fixture:  "gitlab/release_hook/create.json",
			event:    platform.GitLabRelease,
			contains: []string{"New release", "Release 1.0", "First stable release", "/-/releases/v1.0.0"},
		},
	})
}

func TestGitLabUserURL(t *testing.T) {
	tests := []struct{ project, user, want string }{
		{"https://gitlab.com/group/app", "dev", "https://gitlab.com/dev"},
		{"http://git.local:8080/a/b/c", "dev", "http://git.local:8080/dev"},
		{"https://gitlab.com/group/app", "", ""},
		{"not a url", "dev", ""},
	}
	for _, tt := range tests {
		if got := gitlabUserURL(tt.project, tt.user); got != tt.want {
			t.Errorf("gitlabUserURL(%q, %q) = %q, want %q", tt.project, tt.user, got, tt.want)
		}
	}
}
