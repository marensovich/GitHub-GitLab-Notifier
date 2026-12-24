package handler

import (
	"fmt"
	"strings"
	"testing"

	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/liveci"
)

const ciProject = `"project":{"path_with_namespace":"group/app","web_url":"https://git.example.com/group/app"}`

func pipelineBody(status, times, builds string) []byte {
	return []byte(fmt.Sprintf(`{"object_kind":"pipeline","user":{"username":"dev1"},%s,"object_attributes":{"id":31,"iid":3,"name":null,`+
		`"ref":"main","sha":"bcbb5ec396a2","status":%q,"stages":["build","test"],"created_at":"2026-12-24 10:00:00 UTC"%s},`+
		`"commit":{"message":"fix\nbody","url":"https://git.example.com/group/app/-/commit/bcbb5ec396a2"},"builds":[%s]}`, ciProject, status, times, builds))
}

func jobBody(status, project string) []byte {
	return []byte(fmt.Sprintf(`{"object_kind":"build","build_id":7,"build_name":"unit","build_stage":"test","build_status":%q,`+
		`"build_created_at":"2026-12-24T10:00:00.123Z","build_started_at":"2026-12-24T10:00:09.886Z","build_finished_at":null,`+
		`"build_allow_failure":true,"pipeline_id":31,%s}`, status, project))
}

func pipelineCard(t *testing.T, body []byte) *Card {
	t.Helper()
	c, err := (&GitLabPipelineHandler{}).Card(i18n.EN, body)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func cardState(t *testing.T, c *Card) liveci.State {
	t.Helper()
	s, err := liveci.Read(c.Notification)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestPipelineCardFailed(t *testing.T) {
	c := pipelineCard(t, pipelineBody("failed", `,"finished_at":"2026-12-24 10:03:12 UTC","duration":125`,
		`{"id":6,"stage":"test","name":"lint","status":"failed","allow_failure":true,"created_at":"2026-12-24 10:00:00 UTC"},`+
			`{"id":7,"stage":"test","name":"unit","status":"failed","started_at":"2026-12-24T10:01:00.5Z","finished_at":"2026-12-24T10:03:11.9Z"},`+
			`{"id":5,"stage":"build","name":"build","status":"success"},{"id":8,"stage":"test","name":"later","status":"skipped"}`))
	if c.UpdateOnly || !c.ReplyOnNewResult || c.Reply == nil {
		t.Fatalf("%+v", c)
	}
	if r := c.Reply; !r.Compact || r.Heading != "❌ Pipeline failed" || r.Item.Text != "#3" || r.Quote != "unit" || r.Actor.Text != "@dev1" ||
		r.Item.URL != "https://git.example.com/group/app/-/pipelines/31" {
		t.Errorf("reply %+v", r)
	}
	n := c.Notification
	if n.Key != "gitlab:git.example.com/group/app:pipeline:31" || !n.Final || n.Item.Text != "#3 Pipeline" || !liveci.Restarts(n) {
		t.Errorf("card %+v", n)
	}
	if len(n.Buttons) != 2 || n.Buttons[1].URL != "https://git.example.com/group/app/-/jobs/7" {
		t.Errorf("buttons %+v", n.Buttons)
	}
	s := cardState(t, c)
	if got := s.Run.Updated.Format("15:04:05.000"); got != "10:03:12.000" {
		t.Errorf("time %s", got)
	}
	if j := s.Jobs["7"]; j.Completed.Nanosecond() != 0 || !j.Seen.Equal(s.Run.Updated) {
		t.Errorf("job %+v", j)
	}
}

func TestPipelineCardStatuses(t *testing.T) {
	for status, want := range map[string]struct{ heading, reply string }{
		"created": {i18n.MsgCIQueued, ""}, "waiting_for_resource": {i18n.MsgCIQueued, ""}, "preparing": {i18n.MsgCIQueued, ""},
		"pending": {i18n.MsgCIQueued, ""}, "scheduled": {i18n.MsgCIQueued, ""}, "running": {i18n.MsgCIRunning, ""},
		"canceling": {i18n.MsgCIRunning, ""}, "manual": {i18n.MsgCIManual, ""}, "canceled": {i18n.MsgCICancelled, ""},
		"success": {i18n.MsgCISuccess, i18n.MsgPipelineFixed}, "failed": {i18n.MsgCIFailed, i18n.MsgPipelineFailed},
	} {
		c := pipelineCard(t, pipelineBody(status, "", ""))
		if c == nil || c.Notification.Heading != i18n.T(i18n.EN, want.heading) {
			t.Errorf("%s: %+v", status, c)
			continue
		}
		if (c.Reply != nil) != (want.reply != "") || c.Reply != nil && c.Reply.Heading != i18n.T(i18n.EN, want.reply) {
			t.Errorf("%s: reply %+v", status, c.Reply)
		}
	}
	for _, status := range []string{"skipped", "", "something_new"} {
		if c := pipelineCard(t, pipelineBody(status, "", "")); c != nil {
			t.Errorf("%q: %+v", status, c)
		}
	}
	if c := pipelineCard(t, []byte(`{"object_attributes":{"status":"failed"}}`)); c != nil {
		t.Errorf("no key: %+v", c)
	}
}

func TestPipelineReplyNamesFewJobs(t *testing.T) {
	var builds []string
	for i := 1; i <= 12; i++ {
		builds = append(builds, fmt.Sprintf(`{"id":%d,"stage":"test","name":"job-%02d","status":"failed"}`, i, i))
	}
	c := pipelineCard(t, pipelineBody("failed", "", strings.Join(builds, ",")))
	if c.Reply.Quote != "job-01, job-02, job-03, job-04, job-05, +7" {
		t.Fatalf("%q", c.Reply.Quote)
	}
}

func TestJobCard(t *testing.T) {
	h := &GitLabJobHandler{}
	if _, err := h.Handle(i18n.EN, jobBody("running", ciProject)); err != ErrSkip {
		t.Fatalf("job events are not messages of their own: %v", err)
	}
	for name, project := range map[string]string{
		"project":            ciProject,
		"older GitLab, repo": `"repository":{"homepage":"https://git.example.com/group/app"}`,
	} {
		c, err := h.Card(i18n.EN, jobBody("running", project))
		if err != nil || c == nil || !c.UpdateOnly || c.Reply != nil || c.Notification.Key != "gitlab:git.example.com/group/app:pipeline:31" {
			t.Fatalf("%s: %+v %v", name, c, err)
		}
		j := cardState(t, c).Jobs["7"]
		if j.Status != "in_progress" || j.Stage != "test" || !j.AllowFailure || j.URL != "https://git.example.com/group/app/-/jobs/7" ||
			j.Started.Nanosecond() != 0 || j.Seen.Before(j.Started) {
			t.Fatalf("%s: %+v", name, j)
		}
	}
	for _, body := range []string{`{"build_id":7,"build_status":"running",` + ciProject + `}`, `{"pipeline_id":31,"build_status":"running",` + ciProject + `}`,
		`{"build_id":7,"pipeline_id":31,"build_status":"something_new",` + ciProject + `}`} {
		if c, err := h.Card(i18n.EN, []byte(body)); c != nil || err != nil {
			t.Errorf("%s: %+v %v", body, c, err)
		}
	}
}
