package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	"github.com/tbhb-dev/temporal-interpreter/internal/verify"
	enum "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/client"
)

type server struct {
	pulls *pulls
	*runtime.Store
	temporal client.Client
	example  engine.Definition
	fixture  engine.Value
	secret   []byte
}

func main() {
	store, err := runtime.Open(context.Background(), true)
	if err != nil {
		log.Fatal(err)
	}
	c, err := client.Dial(client.Options{})
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()
	s := &server{Store: store, temporal: c, secret: []byte(os.Getenv("GITHUB_APP_WEBHOOK_SECRET"))}
	for path, target := range map[string]any{"examples/research.json": &s.example, "examples/issue.json": &s.fixture} {
		data, err := os.ReadFile(path)
		if err != nil {
			log.Fatal(err)
		}
		if err = engine.Decode(data, target); err != nil {
			log.Fatal(err)
		}
	}
	if _, err = engine.Compile(s.example); err != nil {
		log.Fatal(err)
	}
	if len(s.secret) > 0 {
		if err = s.subscribePulls(); err != nil {
			log.Fatal(err)
		}
		go serve("127.0.0.1:8091", s.webhook())
	} else {
		log.Print("webhooks disabled (no secret)")
	}
	go s.sweep()
	serve("127.0.0.1:8090", s.api())
}
func serve(addr string, h http.Handler) {
	log.Println("listening", addr)
	srv := http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second}
	log.Fatal(srv.ListenAndServe())
}

func send(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, err error) { http.Error(w, err.Error(), http.StatusBadRequest) }
func read(w http.ResponseWriter, r *http.Request, v any) error {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 256<<10))
	if err != nil {
		return err
	}
	return engine.Decode(b, v)
}
func (s *server) save(ctx context.Context, d engine.Definition) (string, error) {
	if _, _, err := verify.Check(d); err != nil {
		return "", err
	}
	b, err := json.Marshal(d)
	if err != nil {
		return "", err
	}
	id := fmt.Sprintf("%x", sha256.Sum256(b))
	_, err = s.DB.ExecContext(ctx, "INSERT INTO revisions (id,name,definition) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING", id, d.Name, b)
	return id, err
}

func (s *server) start(ctx context.Context, id, revision string, input engine.Value, provider string) error {
	switch provider {
	case "fixture", "factory-acp", "panel-acp", "local-acp", "codex", "agy", "agy-acp", "codex-acp", "claude-acp", "claude":
	default:
		return errors.New("unknown provider")
	}
	var raw []byte
	if err := s.DB.QueryRowContext(ctx, "SELECT definition FROM revisions WHERE id=$1", revision).Scan(&raw); err != nil {
		return err
	}
	if provider == "factory-acp" && (!v2(raw) || input.Tag != "FactoryIssue") {
		return errors.New("factory-acp requires a factory issue")
	}
	if provider == "panel-acp" && (!v2(raw) || input.Tag != "PanelSubject") {
		return errors.New("panel-acp requires a panel subject")
	}
	if v2(raw) {
		return s.startV2(ctx, id, revision, raw, input, provider)
	}
	// Normalize exact API numbers to v1's existing representation.
	b, err := json.Marshal(input)
	if err != nil {
		return err
	}
	input = engine.Value{}
	if err = engine.Decode(b, &input); err != nil {
		return err
	}
	var d engine.Definition
	if err := engine.Decode(raw, &d); err != nil {
		return err
	}
	p, err := engine.Compile(d)
	if err != nil {
		return err
	}
	if _, err = p.Start(input); err != nil {
		return err
	}
	res, err := s.DB.ExecContext(ctx, "INSERT INTO runs(id,revision,input) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING", id, revision, b)
	if err != nil {
		return err
	}
	if count, _ := res.RowsAffected(); count == 0 {
		var status string
		if err := s.DB.QueryRowContext(ctx, "SELECT status FROM runs WHERE id=$1", id).Scan(&status); err != nil {
			return err
		}
		if status != "starting" && status != "start_unknown" {
			return nil
		}
	}
	_, err = s.temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: id, TaskQueue: runtime.Queue, WorkflowIDReusePolicy: enum.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE}, runtime.Interpret, runtime.Run{ID: id, Definition: d, Input: input, Provider: provider})
	if err != nil {
		// A timeout can also mean Temporal accepted the start. Keep the original
		// ID for redelivery and let the first activity supersede this status.
		_, dbErr := s.DB.ExecContext(context.WithoutCancel(ctx), "UPDATE runs SET status='start_unknown',detail=$2 WHERE id=$1 AND status='starting'", id, err.Error())
		if dbErr != nil {
			log.Printf("record start error: %v", dbErr)
		}
	}
	return err
}

func (s *server) api() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/example", func(w http.ResponseWriter, r *http.Request) {
		send(w, map[string]any{"definition": s.example, "input": s.fixture})
	})
	mux.HandleFunc("POST /api/validate", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Definition json.RawMessage
			Input      json.RawMessage
		}
		withInput := r.URL.Query().Has("input")
		var target any = &req.Definition
		if withInput {
			target = &req
		}
		if err := read(w, r, target); err != nil {
			fail(w, err)
			return
		}
		var input engine.Value
		if v2(req.Definition) {
			pinned, err := s.pin(r.Context(), req.Definition)
			if err != nil {
				fail(w, err)
				return
			}
			p, err := ir.Compile(pinned, review.Registry())
			if err == nil && withInput {
				err = ir.Decode(req.Input, &input)
				if err == nil {
					err = checkStart(p, input, "check")
				}
			}
			if err != nil {
				fail(w, err)
				return
			}
			if source := r.URL.Query().Get("source"); source != "" {
				index, err := strconv.Atoi(r.URL.Query().Get("route"))
				if err != nil {
					fail(w, err)
					return
				}
				choices, err := p.BindingOptions(source, index)
				if err != nil {
					fail(w, err)
					return
				}
				send(w, choices)
				return
			}
			send(w, map[string]bool{"valid": true})
			return
		}
		var d engine.Definition
		if err := engine.Decode(req.Definition, &d); err != nil {
			fail(w, err)
			return
		}
		if withInput {
			if err := engine.Decode(req.Input, &input); err != nil {
				fail(w, err)
				return
			}
		}
		p, _, err := verify.Check(d)
		if err != nil {
			fail(w, err)
			return
		}
		if withInput {
			if _, err = p.Start(input); err != nil {
				fail(w, err)
				return
			}
		}
		send(w, map[string]any{"valid": true, "warnings": verify.Analyze(d, nil), "contracts": verify.Contracts(d)})
	})
	mux.HandleFunc("POST /api/verify", func(w http.ResponseWriter, r *http.Request) {
		var req json.RawMessage
		if err := read(w, r, &req); err != nil {
			fail(w, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		var bundle map[string]json.RawMessage
		if err := ir.Decode(req, &bundle); err != nil {
			fail(w, err)
			return
		}
		if v2(bundle["definition"]) {
			pinned, err := s.pin(ctx, bundle["definition"])
			if err != nil {
				fail(w, err)
				return
			}
			bundle["definition"] = pinned
			req, err = json.Marshal(bundle)
			if err != nil {
				fail(w, err)
				return
			}
		}
		report, err := verify.CheckJSON(ctx, req, nil)
		if err != nil {
			fail(w, err)
			return
		}
		send(w, report)
	})
	mux.HandleFunc("POST /api/revisions", func(w http.ResponseWriter, r *http.Request) {
		var d json.RawMessage
		if err := read(w, r, &d); err != nil {
			fail(w, err)
			return
		}
		id, err := s.saveRaw(r.Context(), d)
		if err != nil {
			fail(w, err)
			return
		}
		send(w, map[string]string{"id": id})
	})
	mux.HandleFunc("POST /api/runs", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Revision string
			Input    json.RawMessage
			Provider string
		}
		if err := read(w, r, &req); err != nil {
			fail(w, err)
			return
		}
		var input engine.Value
		if err := ir.Decode(req.Input, &input); err != nil {
			fail(w, err)
			return
		}
		if req.Provider == "" {
			req.Provider = "fixture"
		}
		id := uuid.NewString()
		if err := s.start(r.Context(), id, req.Revision, input, req.Provider); err != nil {
			fail(w, err)
			return
		}
		send(w, map[string]string{"id": id})
	})
	mux.HandleFunc("GET /api/revisions", s.query("SELECT coalesce(json_agg(r),'[]') FROM (SELECT * FROM revisions ORDER BY created DESC LIMIT 50) r"))
	mux.HandleFunc("GET /api/runs/{id}/children/{step}", s.query(partitionQuery))
	mux.HandleFunc("GET /api/deliveries", s.query(deliveryHistory))
	mux.HandleFunc("GET /api/runs", s.query("SELECT coalesce(json_agg(r),'[]') FROM (SELECT runs.*,revisions.name FROM runs JOIN revisions ON revision=revisions.id ORDER BY runs.created DESC LIMIT 100) r"))
	mux.HandleFunc("GET /api/runs/{id}", s.query(`SELECT to_json(r) FROM (
 SELECT runs.*,revisions.definition,
 (SELECT json_agg(c ORDER BY c.id) FROM (
  SELECT d.id,d.payload->>'kind' AS kind,d.payload->'version' AS version,
    coalesce(d.payload->'base','0'::jsonb) AS base,d.answer_version AS "answerVersion",
    CASE WHEN q.state#>>'{candidate,id}'=d.id THEN 'pending' ELSE d.outcome END AS outcome
  FROM question_deliveries d JOIN questions q USING(run_id) WHERE d.run_id=runs.id
  UNION ALL
  SELECT id,'advance',to_jsonb(version),NULL,NULL,NULL FROM review_deliveries WHERE run_id=runs.id
 ) c) AS receipts,
 (SELECT json_agg(json_build_object('node',a.node,'operation',a.operation,'subject',a.subject,'identity',a.attribution,'trailer',a.trailer) ORDER BY a.created)
  FROM agent_sessions a WHERE a.run_id=runs.id) AS agents,
 (SELECT to_json(p) FROM (SELECT o.number,o.head,o.generation,o.closed,o.question_id,
   coalesce((SELECT json_agg(j ORDER BY j.seq DESC) FROM (
    SELECT d.delivery,i.first_step,i.seq,i.input->>'tag' AS kind,i.disposition,i.reason->>'tag' AS reason,i.repair_id,
     i.observation_id,d.observation->>'Conclusion' AS conclusion
    FROM pull_inbox i JOIN pull_deliveries d USING(seq) WHERE i.run_id=o.run_id ORDER BY i.seq DESC LIMIT 30) j),'[]') AS inbox,
   coalesce((SELECT json_agg(to_jsonb(r)||jsonb_build_object('delivery',to_jsonb(f)) ORDER BY r.generation DESC)
    FROM pull_repairs r LEFT JOIN pull_finishes f ON f.repair_id=r.id WHERE r.run_id=o.run_id),'[]') AS repairs
  FROM pull_owners o WHERE o.run_id=runs.id) p) AS pull,
 (SELECT state FROM questions WHERE run_id=runs.id) AS question,(SELECT state FROM reviews WHERE run_id=runs.id) AS review,coalesce((SELECT json_agg(payload ORDER BY step,created) FROM events WHERE run_id=runs.id),'[]') AS events
 FROM runs JOIN revisions ON revision=revisions.id WHERE runs.id=$1) r`))
	mux.HandleFunc("POST /api/runs/{id}/question", s.questionEvent)
	mux.HandleFunc("POST /api/runs/{id}/review", s.reviewEvent)
	mux.HandleFunc("POST /api/runs/{id}/selection", s.selection)
	mux.HandleFunc("POST /api/runs/{id}/interrupt", s.interrupt)
	mux.HandleFunc("POST /api/runs/{id}/decision", func(w http.ResponseWriter, r *http.Request) {
		var d runtime.Decision
		if err := read(w, r, &d); err != nil {
			fail(w, err)
			return
		}
		id := r.PathValue("id")
		var step int
		err := s.DB.QueryRowContext(r.Context(), "SELECT max(step) FROM events JOIN runs ON runs.id=run_id WHERE runs.id=$1 AND status='waiting' AND phase='waiting'", id).Scan(&step)
		if err != nil || step != d.Step {
			http.Error(w, "approval is no longer pending", 409)
			return
		}
		if err = s.temporal.SignalWorkflow(r.Context(), id, "", "decision", d); err != nil {
			fail(w, err)
			return
		}
		send(w, d)
	})
	mux.HandleFunc("POST /api/runs/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.PathValue("id"), "pull-") {
			http.Error(w, "pull ownership follows the forge", 409)
			return
		}
		if err := s.cancelRun(r.Context(), r.PathValue("id")); err != nil {
			fail(w, err)
			return
		}
		send(w, true)
	})
	mux.HandleFunc("POST /api/runs/{id}/steer", func(w http.ResponseWriter, r *http.Request) {
		var msg struct{ Prompt string }
		if err := read(w, r, &msg); err != nil {
			fail(w, err)
			return
		}
		if err := s.NATS.Publish("runs."+r.PathValue("id")+".steer", []byte(msg.Prompt)); err != nil {
			fail(w, err)
			return
		}
		send(w, true)
	})
	mux.HandleFunc("GET /api/events", s.events)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "127.0.0.1:8090" && r.Host != "localhost:8090" {
			http.Error(w, "invalid host", 403)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://127.0.0.1:5173" && origin != "http://localhost:5173" && origin != "http://"+r.Host {
			http.Error(w, "invalid origin", 403)
			return
		}
		if r.Method == "POST" && r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "expected JSON", 415)
			return
		}
		mux.ServeHTTP(w, r)
	})
}
func (s *server) query(q string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var args []any
		if id := r.PathValue("id"); id != "" {
			args = append(args, id)
			if step := r.PathValue("step"); step != "" {
				n, err := strconv.Atoi(step)
				if err != nil {
					fail(w, err)
					return
				}
				args = append(args, n)
			}
		}
		var b json.RawMessage
		if err := s.DB.QueryRowContext(r.Context(), q, args...).Scan(&b); err != nil {
			fail(w, err)
			return
		}
		send(w, b)
	}
}
func (s *server) events(w http.ResponseWriter, r *http.Request) {
	sub, err := s.NATS.SubscribeSync("runs.*.*")
	if err != nil {
		fail(w, err)
		return
	}
	defer sub.Unsubscribe()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	f := w.(http.Flusher)
	fmt.Fprint(w, ": ready\n\n")
	f.Flush()
	for {
		m, err := sub.NextMsgWithContext(r.Context())
		if err != nil {
			return
		}
		data, _ := json.Marshal(map[string]string{"subject": m.Subject, "data": string(m.Data)})
		if _, err = fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
			return
		}
		f.Flush()
	}
}
