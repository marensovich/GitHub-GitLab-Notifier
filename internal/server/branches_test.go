package server

import (
	"fmt"
	"testing"
	"time"

	"GitHub-GitLab-Notifier/storage"
)

func (e *env) filter(t *testing.T, d storage.Destination, filter string) {
	t.Helper()
	repo, err := e.store.FindRepo("https://github.com/octo/hello")
	must(t, err)
	ok, err := e.store.SetBranchFilter(repo.ID, d.ID, filter)
	must(t, err)
	if !ok {
		t.Fatal("not subscribed")
	}
}

func pushTo(ref string) string {
	return fmt.Sprintf(`{"ref":%q,"commits":[{"id":"abc","message":"fix"}],"head_commit":{"id":"abc","message":"fix"},%s}`, ref, repoJSON(false))
}

func TestBranchFilterIsPerChat(t *testing.T) {
	e := newEnv(t, Config{})
	filtered, open := e.chat(t, 200, "en"), e.chat(t, 300, "en")
	e.connect(t, filtered, "https://github.com/octo/hello", "")
	e.connect(t, open, "https://github.com/octo/hello", "")
	e.filter(t, filtered, "main release/*")

	want := func(name string, chats ...int64) {
		t.Helper()
		got := e.sent()
		if len(got) != len(chats) {
			t.Fatalf("%s: sent %+v, want chats %v", name, got, chats)
		}
		for i := range chats {
			if got[i].chatID != chats[i] {
				t.Fatalf("%s: sent %+v, want chats %v", name, got, chats)
			}
		}
	}
	e.post(t, ghHeaders("push"), pushTo("refs/heads/feature"))
	want("other branch", 300)
	e.post(t, ghHeaders("push"), pushTo("refs/heads/release/2.2"))
	want("matching branch", 300, 200, 300)
	e.post(t, ghHeaders("issue_comment"), commentPayload("hi"))
	want("comment", 300, 200, 300, 200, 300)
}

func TestFilteredEventIsLoggedAsIgnored(t *testing.T) {
	e := newEnv(t, Config{})
	d := e.chat(t, 200, "en")
	e.connect(t, d, "https://github.com/octo/hello", "")
	e.filter(t, d, "main")
	if r := e.post(t, ghHeaders("push"), pushTo("refs/heads/feature")); r.Code != 200 || r.Body.String() != "SKIPPED" {
		t.Errorf("answer %d %s", r.Code, r.Body)
	}
	if got := lastDelivery(t, e); got.Status != storage.DeliveryIgnored || len(e.sent()) != 0 {
		t.Errorf("delivery %+v, sent %+v", got, e.sent())
	}
}

// A DM that is subscribed itself gets one message per event, but the filter
// of its subscription must not take the personal one away.
func TestBranchFilterKeepsPersonalMessage(t *testing.T) {
	e := newEnv(t, Config{})
	dm := e.dm(t, "5", "en", "1", "boss")
	e.connect(t, dm, "https://github.com/octo/hello", "")
	e.filter(t, dm, "main")
	run := func(branch string) string {
		return `{"action":"completed","workflow_run":{"id":7,"name":"CI","conclusion":"failure","html_url":"https://github.com/octo/hello/actions/runs/7","head_branch":"` + branch + `",` +
			`"actor":{"login":"boss","id":1},"triggering_actor":{"login":"boss","id":1}},` + repoJSON(false) + `}`
	}
	e.post(t, ghHeaders("workflow_run"), run("feature"))
	if sent := e.m.SentList(); len(sent) != 1 || len(sent[0].N.Notes) == 0 {
		t.Fatalf("sent %+v, want the personal message", sent)
	}
}

// Jobs of a merge request pipeline name the merge request instead of the
// branch. They only update a posted pipeline, so they pass every filter.
func TestBranchFilterAndMergeRequestJobs(t *testing.T) {
	p := newPREnv(t)
	for chat, filter := range map[int64]string{200: "feature", 300: "main"} {
		d := p.chat(t, chat, "en")
		p.connect(t, d, "https://git.example.com/group/app", "secret")
		repo, err := p.store.FindRepo("https://git.example.com/group/app")
		must(t, err)
		_, err = p.store.SetBranchFilter(repo.ID, d.ID, filter)
		must(t, err)
	}
	p.gitlab(t, "Pipeline Hook", `{"object_kind":"pipeline",`+glProject+`,"object_attributes":{"id":31,"iid":3,"ref":"feature","tag":false,`+
		`"status":"running","stages":["test"],"created_at":"2026-12-24 10:00:00 UTC"},"builds":[`+glBuild(1, "unit", "running", 1, 0)+`]}`)
	p.drain(time.Minute)
	p.gitlab(t, "Job Hook", `{"object_kind":"build","ref":"refs/merge-requests/4/head","tag":false,"build_id":1,"build_name":"unit","build_stage":"test",`+
		`"build_status":"success","pipeline_id":31,"build_created_at":"2026-12-24T10:01:00Z","build_started_at":"2026-12-24T10:01:00Z",`+glProject+`}`)
	p.drain(time.Minute)
	p.last(t, 1, 1)
	if got := fmt.Sprint(p.sent[0]["chat_id"]); got != "200" {
		t.Errorf("sent to chat %s, want the one that follows feature", got)
	}
}

// Excluding a bot's branches hides its pushes and its pull requests alike.
func TestExcludedBranchHidesItsPullRequests(t *testing.T) {
	e := newEnv(t, Config{})
	d := e.chat(t, 200, "en")
	e.connect(t, d, "https://github.com/octo/hello", "")
	e.filter(t, d, "!dependabot/*")
	pr := func(number int, branch string) string {
		return fmt.Sprintf(`{"action":"opened","pull_request":{"number":%d,"title":"Bump","html_url":"https://github.com/octo/hello/pull/%d","user":{"login":"dev"},`+
			`"head":{"ref":%q,"repo":{"full_name":"octo/hello"}},"base":{"ref":"main","repo":{"full_name":"octo/hello"}}},%s}`, number, number, branch, repoJSON(false))
	}
	e.post(t, ghHeaders("push"), pushTo("refs/heads/dependabot/go/x"))
	e.post(t, ghHeaders("pull_request"), pr(1, "dependabot/go/x"))
	if got := e.sent(); len(got) != 0 {
		t.Fatalf("excluded branch was sent: %+v", got)
	}
	e.post(t, ghHeaders("push"), pushTo("refs/heads/feature"))
	e.post(t, ghHeaders("pull_request"), pr(2, "feature"))
	if got := e.sent(); len(got) != 2 {
		t.Fatalf("sent %+v, want the push and the pull request", got)
	}
}
