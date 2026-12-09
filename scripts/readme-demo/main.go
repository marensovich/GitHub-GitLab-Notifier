// readme-demo renders the production panel with sample data, or delivers demo
// webhooks to an explicitly selected Telegram chat. It never starts polling.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http/httptest"
	"os"
	"path/filepath"
	"time"

	"GitHub-GitLab-Notifier/internal/config"
	"GitHub-GitLab-Notifier/internal/handler"
	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/messenger"
	"GitHub-GitLab-Notifier/internal/messenger/telegram"
	"GitHub-GitLab-Notifier/internal/notify"
	"GitHub-GitLab-Notifier/internal/outbox"
	"GitHub-GitLab-Notifier/internal/platform"
	"GitHub-GitLab-Notifier/internal/web"
	"GitHub-GitLab-Notifier/storage"
)

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func main() {
	phase := flag.String("phase", "panel", "panel, push, queued, running, failed or success")
	envFile := flag.String("env", ".env", "local 1.x config; credentials are never written to generated files")
	chat := flag.String("chat", "", "explicit Telegram chat ID (required to send)")
	thread := flag.String("thread", "", "optional Telegram forum topic ID")
	look := flag.String("look", "classic", "Telegram notification format")
	lang := flag.String("lang", "en", "notification language: en or ru")
	dbPath := flag.String("db", "", "demo SQLite database; reuse across CI phases to edit one message")
	out := flag.String("out", "", "panel export directory")
	flag.Parse()
	must(i18n.Load("locales"))
	if *phase == "panel" {
		if *out == "" {
			log.Fatal("-out is required")
		}
		exportPanel(*out)
		return
	}
	if *chat == "" || *dbPath == "" {
		log.Fatal("sending requires explicit -chat and -db")
	}
	switch *phase {
	case "push", "queued", "running", "failed", "success":
	default:
		log.Fatal("unknown phase")
	}
	values, err := config.ReadEnvFile(*envFile)
	must(err)
	raw, _, err := config.FromEnv(values, false)
	must(err)
	cfg, err := config.Parse(raw, os.LookupEnv)
	must(err)
	if cfg.Messengers.Telegram == nil {
		log.Fatal("Telegram is not configured")
	}
	rich := *look == "rich"
	cfg.Messengers.Telegram.RichMessages = &rich
	tg, err := telegram.New(*cfg.Messengers.Telegram, i18n.Lang(*lang), "v2.0.0-rc.1")
	must(err)
	s, err := storage.Open(*dbPath)
	must(err)
	defer s.Close()
	d, err := s.EnsureDestination("telegram", *chat, storage.Destination{Language: *lang, Format: *look, UseThreads: *thread != ""})
	must(err)
	o := outbox.New(s, map[string]messenger.Messenger{"telegram": tg}, nil, time.Now)
	var notices []notify.Notification
	event, topic := "workflow_run", string(platform.TopicCI)
	if *phase == "push" {
		event, topic = "push", string(platform.TopicPushes)
		body, err := os.ReadFile("internal/handler/testdata/github/push/branch.json")
		must(err)
		n, err := (&handler.GitHubPushHandler{}).Handle(i18n.Lang(*lang), body)
		must(err)
		notices = append(notices, n)
	} else {
		notices = ciEvents(*phase, i18n.Lang(*lang))
	}
	for i, n := range notices {
		payload, err := json.Marshal(outbox.Payload{Lang: i18n.Lang(*lang), Look: *look, N: n, Topic: topic})
		must(err)
		_, err = o.EnqueueDelivery(storage.Delivery{DeliveryID: fmt.Sprintf("readme-%s-%d-%d", *phase, time.Now().UnixNano(), i), Platform: string(platform.GitHub), Event: event, ReceivedAt: time.Now()},
			[]storage.OutboxItem{{DestinationID: d.ID, ThreadID: *thread, EventType: event, Payload: payload, NextAttemptAt: time.Now()}})
		must(err)
	}
	o.Drain(context.Background())
	// An edit can wait for debounce or the previous edit's chat rate slot.
	for i := 0; i < 5; i++ {
		pending, _, err := s.OutboxCounts()
		must(err)
		if pending == 0 {
			break
		}
		time.Sleep(time.Second)
		o.Drain(context.Background())
	}
	pending, dead, err := s.OutboxCounts()
	must(err)
	if pending != 0 || dead != 0 {
		log.Fatalf("demo delivery incomplete: pending=%d failed=%d", pending, dead)
	}
	fmt.Printf("Demo %s delivered through @%s\n", *phase, tg.Username())
}

func ciEvents(phase string, lang i18n.Lang) []notify.Notification {
	// Fixed source times keep the snapshots reproducible between screenshots.
	start := time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)
	repo := map[string]any{"full_name": "octo/hello", "html_url": "https://github.com/octo/hello"}
	action, result := "requested", ""
	if phase == "running" {
		action = "in_progress"
	}
	if phase == "failed" || phase == "success" {
		action = "completed"
		result = "failure"
		if phase == "success" {
			result = "success"
		}
	}
	run := map[string]any{"action": action, "repository": repo, "workflow_run": map[string]any{
		"id": 43, "run_attempt": 1, "name": "Build & Test", "run_number": 57, "html_url": "https://github.com/octo/hello/actions/runs/43",
		"head_branch": "main", "head_sha": "59b20b8d5c6ff8d09518454d4dd8b7b30f095ab5", "head_commit": map[string]string{"message": "fix: handle empty payload"},
		"actor": map[string]string{"login": "octocat", "html_url": "https://github.com/octocat"}, "status": action, "conclusion": result,
		"run_started_at": start, "updated_at": start.Add(125 * time.Second)}}
	var notices []notify.Notification
	// Jobs arrive before the run snapshot so terminal status is sent with all jobs.
	for i, name := range []string{"lint", "test", "build", "deploy"} {
		status, conclusion := "queued", ""
		if phase == "running" {
			if i == 0 {
				status = "completed"
				conclusion = "success"
			} else if i == 1 || i == 2 {
				status = "in_progress"
			}
		}
		if action == "completed" {
			status = "completed"
			conclusion = "success"
			if phase == "failed" && i == 1 {
				conclusion = "failure"
			}
			if phase == "failed" && i == 3 {
				conclusion = "skipped"
			}
		}
		job := map[string]any{"id": i + 1, "run_id": 43, "run_attempt": 1, "name": name, "workflow_name": "Build & Test", "head_branch": "main",
			"head_sha": "59b20b8d5c6ff8d09518454d4dd8b7b30f095ab5", "html_url": fmt.Sprintf("https://github.com/octo/hello/actions/runs/43/job/%d", i+1),
			"status": status, "conclusion": conclusion, "created_at": start}
		if status != "queued" && conclusion != "skipped" {
			job["started_at"] = start.Add(5 * time.Second)
		}
		if status == "completed" {
			job["completed_at"] = start.Add(time.Duration(17+i*30) * time.Second)
		}
		body, err := json.Marshal(map[string]any{"action": status, "repository": repo, "workflow_job": job})
		must(err)
		n, err := (&handler.GitHubWorkflowJobHandler{}).Handle(lang, body)
		must(err)
		notices = append(notices, n)
	}
	body, err := json.Marshal(run)
	must(err)
	n, err := (&handler.GitHubWorkflowRunHandler{}).Handle(lang, body)
	must(err)
	return append(notices, n)
}

func exportPanel(out string) {
	must(os.MkdirAll(out, 0755))
	db := filepath.Join(out, "demo.db")
	if _, err := os.Stat(db); err == nil {
		log.Fatal("export directory already contains demo.db; choose a fresh directory")
	}
	s, err := storage.Open(db)
	must(err)
	defer s.Close()
	repo, err := s.CreateRepo("https://github.com/octo/hello", string(platform.GitHub), "demo-secret")
	must(err)
	gl, err := s.CreateRepo("https://gitlab.com/example/backend", string(platform.GitLab), "demo-secret")
	must(err)
	var dests []storage.Destination
	for _, c := range []struct{ m, id, title, lang string }{{"telegram", "-1001001", "Engineering", "en"}, {"discord", "1002001", "Engineering / notifications", "en"}, {"max", "1003001", "Engineering team", "en"}} {
		d, err := s.EnsureDestination(c.m, c.id, storage.Destination{Title: c.title, Language: c.lang, Format: "classic", UseThreads: true})
		must(err)
		must(s.Subscribe(repo.ID, d.ID))
		must(s.Subscribe(gl.ID, d.ID))
		dests = append(dests, d)
		for i, topic := range []string{"Pushes", "CI/CD"} {
			event := "push"
			if i == 1 {
				event = "workflow_run"
			}
			must(s.SaveThread(storage.Thread{DestinationID: d.ID, ThreadID: fmt.Sprint(i + 10), Name: topic}, event))
		}
	}
	for i, d := range dests {
		n := ciEvents("failed", i18n.EN)
		payload, err := json.Marshal(outbox.Payload{Lang: i18n.EN, Look: "classic", N: n[len(n)-1]})
		must(err)
		_, err = s.EnqueueDelivery(storage.Delivery{DeliveryID: fmt.Sprint(i), Platform: string(platform.GitHub), ReceivedAt: time.Now()}, []storage.OutboxItem{{DestinationID: d.ID, EventType: "workflow_run", Payload: payload, NextAttemptAt: time.Now()}})
		must(err)
	}
	it, err := s.ClaimNext("discord", time.Now(), nil)
	must(err)
	if it == nil {
		log.Fatal("demo queue row missing")
	}
	must(s.MarkRetry(it.ID, 10, time.Now(), "message rejected by chat"))
	it, err = s.ClaimNext("discord", time.Now(), nil)
	must(err)
	must(s.MarkDead(it.ID, "message rejected by chat"))
	panel, err := web.New(web.Config{Addr: "127.0.0.1:8081", Version: "2.0.0-rc.1", StartedAt: time.Now().Add(-2 * time.Hour)}, s)
	must(err)
	for _, page := range []struct{ url, file string }{{"/", "index.html"}, {"/chats", "chats/index.html"}, {"/repos", "repos/index.html"}, {"/people", "people/index.html"}, {"/static/style.css", "static/style.css"}} {
		rec := httptest.NewRecorder()
		panel.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "http://localhost"+page.url, nil))
		if rec.Code != 200 {
			log.Fatalf("render %s: %d", page.url, rec.Code)
		}
		path := filepath.Join(out, filepath.FromSlash(page.file))
		must(os.MkdirAll(filepath.Dir(path), 0755))
		must(os.WriteFile(path, rec.Body.Bytes(), 0644))
	}
	fmt.Println("Production panel exported with sample data")
}
