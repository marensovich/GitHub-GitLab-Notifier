package branches

import (
	"slices"
	"strings"
	"testing"

	"GitHub-GitLab-Notifier/internal/platform"
)

func TestMatch(t *testing.T) {
	for _, tt := range []struct {
		filter, branch string
		want           bool
	}{
		{"", "anything", true},
		{"main", "main", true},
		{"main", "Main", false},
		{"main", "main2", false},
		{"main", "feature/main", false},
		{"main release/*", "release/2.2", true},
		{"release/*", "release/2/hotfix", true},
		{"release/*", "release", false},
		{"*/hotfix", "a/b/hotfix", true},
		{"a*b*c", "a-b-b-c", true},
		{"a*b*c", "a-c-b", false},
		{"ab*ba", "aba", false},
		{"v1.0", "v1x0", false},
		{"!dependabot/*", "main", true},
		{"!dependabot/*", "dependabot/go/x", false},
		{"release/* !release/old", "release/2.2", true},
		{"release/* !release/old", "release/old", false},
		{"!release/old release/*", "release/old", false},
		{"main !dev", "feature", false},
	} {
		if got := Match(tt.filter, Refs{Names: []string{tt.branch}}); got != tt.want {
			t.Errorf("Match(%q, %q) = %v", tt.filter, tt.branch, got)
		}
	}
	if !Match("main !dev", Refs{}) {
		t.Error("an event without a branch was dropped")
	}
	if !Match("main !dev", Refs{Names: []string{"dev", "main"}}) {
		t.Error("one of two branches is enough")
	}
	from := func(source string) Refs { return Refs{Names: []string{"main"}, Source: source} }
	if Match("!dependabot/*", from("dependabot/go/x")) {
		t.Error("a pull request from an excluded branch passed")
	}
	if !Match("main !dependabot/*", from("feature")) {
		t.Error("the source branch must not have to match")
	}
}

func TestParse(t *testing.T) {
	for _, tt := range []struct {
		args []string
		want string
		ok   bool
	}{
		{[]string{"main", "release/*"}, "main release/*", true},
		{[]string{"main, dev,,main"}, "main dev", true}, // one Discord option
		{[]string{"refs/heads/main"}, "main", true},
		{[]string{"all"}, "", true},
		{[]string{"ALL"}, "", true},
		{[]string{"main", "*"}, "", true},
		{[]string{"main", "!dev"}, "main !dev", true},
		{[]string{"!refs/heads/dev"}, "!dev", true},
		{[]string{"*", "!dev"}, "!dev", true},
		{[]string{"!dev", "all"}, "!dev", true},
		{[]string{"main", "all"}, "main all", true}, // a branch may be called all
		{[]string{"release/*", "!release/old"}, "release/* !release/old", true},
		{[]string{"!"}, "", false},
		{[]string{"!!dev"}, "", false},
		{[]string{"!*"}, "", false}, // nothing is left
		{[]string{"main", "!main"}, "", false},
		{[]string{"release/1", "!release/*"}, "", false},
		{[]string{"*", "bad:name"}, "", false},
		{[]string{","}, "", false},
		{[]string{"bad:name"}, "", false},
		{[]string{"what?"}, "", false},
		{[]string{strings.Repeat("a", maxLength+1)}, "", false},
	} {
		got, ok := Parse(tt.args)
		if got != tt.want || ok != tt.ok {
			t.Errorf("Parse(%q) = %q, %v", tt.args, got, ok)
		}
	}
}

func TestOf(t *testing.T) {
	for _, tt := range []struct {
		name  string
		event platform.EventType
		body  string
		want  []string
	}{
		{"push", platform.GitHubPush, `{"ref":"refs/heads/feature/x"}`, []string{"feature/x"}},
		{"tag", platform.GitHubPush, `{"ref":"refs/tags/v1"}`, nil},
		{"gitlab push", platform.GitLabPush, `{"ref":"refs/heads/main"}`, []string{"main"}},
		{"gitlab tag", platform.GitLabTagPush, `{"ref":"refs/tags/v1"}`, nil},
		{"pull request", platform.GitHubPullRequest, `{"pull_request":{"head":{"ref":"x"},"base":{"ref":"main"}}}`, []string{"main"}},
		{"retargeted", platform.GitHubPullRequest, `{"pull_request":{"base":{"ref":"main"}},"changes":{"base":{"ref":{"from":"dev"}}}}`, []string{"main", "dev"}},
		{"review", platform.GitHubPullRequestReview, `{"review":{"state":"approved"},"pull_request":{"base":{"ref":"main"}}}`, []string{"main"}},
		{"comment review", platform.GitHubPullRequestReview, `{"review":{"state":"commented"},"pull_request":{"base":{"ref":"main"}}}`, nil},
		{"merge request", platform.GitLabMergeRequest, `{"object_attributes":{"source_branch":"x","target_branch":"main"},"changes":{"target_branch":{"previous":"dev","current":"main"}}}`, []string{"main", "dev"}},
		{"new merge request", platform.GitLabMergeRequest, `{"object_attributes":{"target_branch":"main"},"changes":{"target_branch":{"previous":null,"current":"main"}}}`, []string{"main"}},
		{"run", platform.GitHubWorkflowRun, `{"workflow_run":{"head_branch":"main"}}`, []string{"main"}},
		{"job", platform.GitHubWorkflowJob, `{"workflow_job":{"head_branch":"main"}}`, []string{"main"}},
		{"job without a branch", platform.GitHubWorkflowJob, `{"workflow_job":{"head_branch":null}}`, nil},
		{"pipeline", platform.GitLabPipeline, `{"object_attributes":{"ref":"main","tag":false}}`, []string{"main"}},
		{"tag pipeline", platform.GitLabPipeline, `{"object_attributes":{"ref":"v1","tag":true}}`, nil},
		{"gitlab job", platform.GitLabJob, `{"ref":"main","tag":false}`, []string{"main"}},
		{"gitlab tag job", platform.GitLabJob, `{"ref":"v1","tag":true}`, nil},
		{"merge request job", platform.GitLabJob, `{"ref":"refs/merge-requests/4/head"}`, nil},
		{"deployment", platform.GitHubDeploymentStatus, `{"deployment":{"ref":"main","sha":"abc"}}`, []string{"main"}},
		{"deployment of a commit", platform.GitHubDeploymentStatus, `{"deployment":{"ref":"abc","sha":"abc"}}`, nil},
		{"gitlab deployment", platform.GitLabDeployment, `{"ref":"main"}`, []string{"main"}},
		{"issue", platform.GitHubIssues, `{"ref":"refs/heads/main"}`, nil},
		{"bad payload", platform.GitHubPush, `[]`, nil},
	} {
		if got := Of(tt.event.Platform, tt.event.Name, []byte(tt.body)); !slices.Equal(got.Names, tt.want) {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestOfSource(t *testing.T) {
	pull := func(head, extra string) string {
		return `{"pull_request":{"head":{"ref":"dependabot/x","repo":{"full_name":"` + head + `"}},"base":{"ref":"main","repo":{"full_name":"o/r"}}}` + extra + `}`
	}
	merge := func(source string) string {
		return `{"object_attributes":{"source_branch":"dependabot/x","target_branch":"main","source_project_id":` + source + `,"target_project_id":5}}`
	}
	for _, tt := range []struct {
		name  string
		event platform.EventType
		body  string
		want  string
	}{
		{"pull request", platform.GitHubPullRequest, pull("o/r", ""), "dependabot/x"},
		{"pull request of a fork", platform.GitHubPullRequest, pull("fork/r", ""), ""},
		{"review", platform.GitHubPullRequestReview, pull("o/r", `,"review":{"state":"approved"}`), "dependabot/x"},
		{"comment review", platform.GitHubPullRequestReview, pull("o/r", `,"review":{"state":"commented"}`), ""},
		{"merge request", platform.GitLabMergeRequest, merge("5"), "dependabot/x"},
		{"merge request of a fork", platform.GitLabMergeRequest, merge("6"), ""},
	} {
		if got := Of(tt.event.Platform, tt.event.Name, []byte(tt.body)); got.Source != tt.want {
			t.Errorf("%s: source %q, want %q", tt.name, got.Source, tt.want)
		}
	}
}
