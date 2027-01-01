package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/google/go-github/v88/github"
	"github.com/tbhb-dev/simhub"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"go.temporal.io/sdk/client"
)

func TestPublicationWorker(t *testing.T) {
	key := crashSchema(t)
	if key == "" {
		t.Skip("publication subprocess")
	}
	parts := regexp.MustCompile(`^(reserved|blind):(http://127\.0\.0\.1:[0-9]+)$`).FindStringSubmatch(os.Getenv("DURABILITY_START_FAULT"))
	if parts == nil {
		t.Fatal("expected loopback forge")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	l := &lab{server: connectDurability(t, ctx, key), ctx: ctx, t: t, queue: key}
	pub := &reviewPublisher{db: l.DB, url: parts[2] + fixturePull + "/reviews", reserve: parts[1] == "reserved", retainIDs: true}
	// Initially empty forge. Only the POST response reaches this merge.
	pub.before = func(stage string) {
		if stage == "merge" {
			os.Exit(71)
		}
	}
	registerPublisher(l, pub.invoke)
	l.start()
	<-ctx.Done()
	t.Fatal("missed crash")
}

func TestPublicationCrash(t *testing.T) {
	for _, mode := range []string{"fresh", "blind", "reserved", "delayed"} {
		t.Run(mode, func(t *testing.T) {
			l := newLab(t)
			h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{{Op: "open", Number: 7, SHA: campaignHead}}})
			if err != nil {
				t.Fatal(err)
			}
			h.Drain()
			if mode != "fresh" {
				if err := h.Apply(simhub.Step{Op: "hold"}); err != nil {
					t.Fatal(err)
				}
			}
			srv := httptest.NewServer(h)
			defer srv.Close()
			seedPublication(l, true)
			pub := &reviewPublisher{db: l.DB, url: srv.URL + fixturePull + "/reviews", reserve: mode != "blind", retainIDs: true}
			registerPublisher(l, pub.invoke)
			start := publicationRuns(l)
			first := start()
			policy := "reserved"
			if !pub.reserve {
				policy = "blind"
			}
			crashProcess(t, l.ctx, l.queue, policy+":"+srv.URL, "TestPublicationWorker")
			since := time.Now()
			var saved int
			if err := l.DB.QueryRowContext(l.ctx, "SELECT count(*) FROM publication WHERE receipt<>0").Scan(&saved); err != nil || saved != 0 || len(h.Snapshot().Truth.Reviews[7]) != 1 {
				t.Fatal(saved, err)
			}
			changePull(l, func(p *pullRecord) {
				if p.current().Verdict != "approved" || len(p.Launches) != 0 {
					t.Fatal(p)
				}
			})
			// Both attempts must see the same empty listing before either can send.
			race := mode == "reserved" || mode == "blind"
			if race {
				pub.barrier = make(chan struct{})
			}
			l.start()
			if race {
				// Start the competitor only once Temporal has redelivered the first activity.
				for pub.readers.Load() == 0 {
					select {
					case <-time.After(10 * time.Millisecond):
					case <-l.ctx.Done():
						t.Fatal(l.ctx.Err())
					}
				}
				second := start()
				for _, run := range []client.WorkflowRun{first, second} {
					var v ir.Value
					if err := run.Get(l.ctx, &v); err != nil {
						t.Fatal(err)
					}
					phase := v.Data["phase"]
					if (pub.reserve && phase != "unresolved") || (!pub.reserve && phase != "posted" && phase != "conflict") {
						t.Fatal(v)
					}
					t.Log(run.GetID(), phase)
				}
			} else if mode == "fresh" {
				l.finish(first, "posted")
			} else {
				l.finish(first, "unresolved")
			}
			elapsed := time.Since(since)
			if mode == "reserved" && os.Getenv("STUDIO_PUBLICATION") == "1" {
				inspectPublication(l, h, pub, first.GetID(), false)
			}
			want := 1
			if !pub.reserve {
				want = 3
			}
			if n := len(h.Snapshot().Truth.Reviews[7]); n != want {
				t.Fatal(n)
			}
			if mode == "delayed" {
				events := h.Drain()
				if len(events) != 1 {
					t.Fatal(len(events))
				}
				secret := []byte("fixture")
				req, err := events[0].Request("http://fixture.invalid", secret)
				if err != nil {
					t.Fatal(err)
				}
				raw, err := github.ValidatePayload(req, secret)
				req.Body.Close()
				var e github.PullRequestReviewEvent
				if err != nil || json.Unmarshal(raw, &e) != nil {
					t.Fatal("bad webhook", err)
				}
				r := e.GetReview()
				var key string
				if err := l.DB.QueryRowContext(l.ctx, "SELECT intent FROM publication WHERE receipt=0").Scan(&key); err != nil {
					t.Fatal(err)
				}
				if e.GetAction() != "submitted" || e.GetRepo().GetID() != 1 || e.GetInstallation().GetID() != 2 || e.GetPullRequest().GetNumber() != 7 || r.GetUser().GetLogin() != "fixture" || r.GetCommitID() != campaignHead || r.GetBody() != key || r.GetState() != "approved" || r.GetID() <= 0 {
					t.Fatal(e)
				}
				for range 2 {
					if _, err := pub.mergeReceipts(l.ctx, key, []int64{r.GetID()}); err != nil {
						t.Fatal(err)
					}
				}
			} else if race {
				if err := h.Apply(simhub.Step{Op: "sync"}); err != nil {
					t.Fatal(err)
				}
			}
			if mode != "fresh" {
				if pub.reserve {
					l.finish(start(), "posted")
				} else {
					l.finish(start(), "conflict")
				}
			}
			var evidence, done int
			expectedDone := map[string]int{"fresh": 1, "blind": 3, "reserved": 3, "delayed": 2}[mode]
			if err := l.DB.QueryRowContext(l.ctx, "SELECT cardinality(evidence),(SELECT count(*) FROM events WHERE phase='completed') FROM publication").Scan(&evidence, &done); err != nil || done != expectedDone || evidence != want || len(h.Snapshot().Truth.Reviews[7]) != want {
				t.Fatal(evidence, done, err)
			}
			t.Logf("mode=%s reviews=%d completions=%d restart=%v final=%v", mode, want, done, elapsed, time.Since(since))
		})
	}
}
