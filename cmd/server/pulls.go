package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/bradleyfalzon/ghinstallation/v2"
	"github.com/google/go-github/v88/github"
	"github.com/nats-io/nats.go"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/pull"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	"go.temporal.io/sdk/client"
)

type pulls struct {
	revision, subject, queue string
	lookup                   func(context.Context, pull.Observation) ([]pull.Snapshot, error)
	notify                   chan struct{}
	required                 map[string]bool
}

func githubLookup(ctx context.Context, o pull.Observation) ([]pull.Snapshot, error) {
	id, err := strconv.ParseInt(os.Getenv("GITHUB_APP_ID"), 10, 64)
	if err != nil {
		return nil, errors.New("missing app id")
	}
	tr, err := ghinstallation.NewKeyFromFile(http.DefaultTransport, id, o.Installation, os.Getenv("GITHUB_APP_PRIVATE_KEY_FILE"))
	if err != nil {
		return nil, errors.New("cannot load app")
	}
	owner, repo, _ := strings.Cut(pull.Repository, "/")
	read := "read"
	tr.InstallationTokenOptions = &github.InstallationTokenOptions{Repositories: []string{repo}, Permissions: &github.InstallationPermissions{PullRequests: &read}}
	g, err := github.NewClient(github.WithHTTPClient(&http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}))
	if err != nil {
		return nil, err
	}
	return lookupPulls(ctx, g, owner, repo, o)
}

func lookupPulls(ctx context.Context, g *github.Client, owner, repo string, o pull.Observation) ([]pull.Snapshot, error) {
	var prs []*github.PullRequest
	if o.Number > 0 {
		p, _, err := g.PullRequests.Get(ctx, owner, repo, o.Number)
		if err != nil {
			return nil, errors.New("pull lookup failed")
		}
		prs = append(prs, p)
	} else {
		opts := &github.ListOptions{PerPage: 100}
		for {
			page, res, err := g.PullRequests.ListPullRequestsWithCommit(ctx, owner, repo, o.SHA, opts)
			if err != nil {
				return nil, errors.New("job association lookup failed")
			}
			prs = append(prs, page...)
			if res.NextPage == 0 {
				break
			}
			opts.Page = res.NextPage
		}
	}
	var out []pull.Snapshot
	for _, p := range prs {
		if p.GetBase().GetRepo().GetID() != o.Repository || (p.GetState() != "closed" && p.GetState() != "open") {
			return nil, errors.New("unverified pull")
		}
		out = append(out, pull.Snapshot{Number: p.GetNumber(), Head: p.GetHead().GetSHA(), Closed: p.GetState() == "closed"})
	}
	return out, nil
}

func (s *server) acceptPull(w http.ResponseWriter, r *http.Request, raw []byte) {
	delivery := r.Header.Get("X-GitHub-Delivery")
	o, err := pull.Parse(r.Header.Get("X-GitHub-Event"), delivery, raw)
	if err != nil {
		s.receipt(r, "invalid pull event", "")
		http.Error(w, "invalid pull event", 400)
		return
	}
	if o.Kind == "" {
		s.receipt(r, "filtered", "")
		w.WriteHeader(204)
		return
	}
	if s.pulls == nil {
		http.Error(w, "pull receiver unavailable", 503)
		return
	}
	b, _ := json.Marshal(o)
	digest := fmt.Sprintf("%x", sha256.Sum256(raw))
	var prior string
	err = s.DB.QueryRowContext(r.Context(), `INSERT INTO pull_deliveries(delivery,digest,observation) VALUES($1,$2,$3)
 ON CONFLICT(delivery) DO UPDATE SET
 repeats=pull_deliveries.repeats+(pull_deliveries.digest=excluded.digest)::int,
 conflicts=pull_deliveries.conflicts+(pull_deliveries.digest<>excluded.digest)::int RETURNING digest`, delivery, digest, b).Scan(&prior)
	if err != nil {
		http.Error(w, "delivery unavailable", 503)
		return
	}
	if prior != digest {
		http.Error(w, "conflicting delivery", 409)
		return
	}
	select {
	case s.pulls.notify <- struct{}{}:
	default:
	}
	w.WriteHeader(202)
}

// One small repository, one ordered dispatcher. Move the GitHub read off
// the webhook request. A failed lookup stays durable and is retried later.
func (s *server) dispatchPull(ctx context.Context) (bool, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var seq int64
	var body []byte
	err = tx.QueryRowContext(ctx, "SELECT seq,observation FROM pull_deliveries WHERE ready_at<=now() ORDER BY seq LIMIT 1 FOR UPDATE").Scan(&seq, &body)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var o pull.Observation
	if err = json.Unmarshal(body, &o); err != nil {
		return false, err
	}
	lookupCtx, cancel := context.WithTimeout(ctx, 9*time.Second)
	snapshots, err := s.pulls.lookup(lookupCtx, o)
	cancel()
	if err != nil {
		log.Printf("pull delivery %d: %v", seq, err)
		if _, err = tx.ExecContext(ctx, "UPDATE pull_deliveries SET ready_at=now()+interval '30 seconds', error='GitHub lookup pending' WHERE seq=$1", seq); err != nil {
			return false, err
		}
		return true, tx.Commit()
	}
	var ids []string
	for _, p := range snapshots {
		id, err := pull.Enqueue(ctx, tx, s.pulls.revision, seq, o, p, s.pulls.required[o.Job])
		if err != nil {
			return false, err
		}
		ids = append(ids, id)
	}
	if _, err = tx.ExecContext(ctx, "UPDATE pull_deliveries SET ready_at=NULL,error='',targets=$2 WHERE seq=$1", seq, ids); err != nil {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	for _, id := range ids {
		if err = s.NATS.Publish(s.pulls.subject, []byte(id)); err != nil {
			log.Print("pull wake deferred: ", err)
		}
	}
	return true, nil
}

func (s *server) wakePull(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	var raw json.RawMessage
	err := s.DB.QueryRowContext(ctx, `SELECT v.definition FROM (`+pull.Pending+`) p JOIN runs r ON p.run_id=r.id JOIN revisions v ON v.id=r.revision WHERE r.id=$1`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return
	}
	if err == nil {
		opts := client.StartWorkflowOptions{ID: id, TaskQueue: s.pulls.queue}
		_, err = s.temporal.SignalWithStartWorkflow(ctx, id, "wake", true, opts, runtime.PullOwner, id, raw)
	}
	if err != nil {
		log.Print("pull wake pending: ", err)
	}
}

func (s *server) subscribePulls() error {
	raw, err := os.ReadFile("examples/pull-events.json")
	if err != nil {
		return err
	}
	var g ir.Graph
	if err = ir.Decode(raw, &g); err != nil {
		return err
	}
	var subject string
	for _, n := range g.Nodes {
		if n.Kind != "branch" && n.Kind != "end" {
			return fmt.Errorf("unsupported pull node %s", n.ID)
		}
		if n.ID == g.Entry.To {
			subject = n.Subscribe
		}
	}
	if subject != pull.Subject {
		return fmt.Errorf("expected approved pull subject %s", pull.Subject)
	}
	revision, err := s.saveRaw(context.Background(), raw)
	if err != nil {
		return err
	}
	jobs := os.Getenv("PULL_REQUIRED_JOBS")
	if jobs == "" {
		jobs = "slugify"
	}
	s.pulls = &pulls{revision: revision, subject: subject, queue: runtime.Queue, lookup: githubLookup, notify: make(chan struct{}, 1), required: map[string]bool{}}
	for _, job := range strings.Split(jobs, ",") {
		s.pulls.required[strings.TrimSpace(job)] = true
	}
	_, err = s.listenPulls()
	if err != nil {
		return err
	}
	go func() {
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		for range tick.C {
			s.sweepPulls()
		}
	}()
	go func() {
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		for {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			more, err := s.dispatchPull(ctx)
			cancel()
			if err != nil {
				log.Print("pull dispatch: ", err)
			}
			if !more {
				select {
				case <-tick.C:
				case <-s.pulls.notify:
				}
			}
		}
	}()
	return nil
}

func (s *server) sweepPulls() {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	rows, err := s.DB.QueryContext(ctx, pull.Pending)
	if err != nil {
		log.Print(err)
		return
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			log.Print(err)
			return
		}
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		log.Print(err)
	}
	for _, id := range ids {
		s.wakePull(id)
	}
}

func (s *server) listenPulls() (*nats.Subscription, error) {
	return s.NATS.QueueSubscribe(s.pulls.subject, "pull-dispatch", func(m *nats.Msg) {
		if len(m.Data) < 80 && strings.HasPrefix(string(m.Data), "pull-") {
			s.wakePull(string(m.Data))
		}
	})
}
