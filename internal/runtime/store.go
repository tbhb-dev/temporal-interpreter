package runtime

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/nats-io/nats.go"
	"github.com/pressly/goose/v3"
	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"go.temporal.io/sdk/activity"
)

const bucket = "workflow-io"

type Store struct {
	DB      *sql.DB
	NATS    *nats.Conn
	Objects *minio.Client
}

func Open(ctx context.Context, migrate bool) (*Store, error) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://postgres:interpreter@127.0.0.1:55432/interpreter?sslmode=disable"
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, err
	}
	if migrate {
		if err := goose.Up(db, "migrations"); err != nil {
			return nil, err
		}
	}
	nc, err := nats.Connect("nats://127.0.0.1:4222")
	if err != nil {
		return nil, err
	}
	objects, err := minio.New("127.0.0.1:19000", &minio.Options{Creds: credentials.NewStaticV4("interpreter", "interpreter-local", ""), Region: "us-east-1"})
	if err != nil {
		return nil, err
	}
	if !migrate {
		exists, err := objects.BucketExists(ctx, bucket)
		if err != nil {
			return nil, err
		}
		if !exists {
			if err := objects.MakeBucket(ctx, bucket, minio.MakeBucketOptions{}); err != nil {
				return nil, err
			}
		}
	}
	return &Store{db, nc, objects}, nil
}

type Event struct {
	TemporalRun string            `json:"temporalRun,omitempty"`
	Decisions   []ir.Decision     `json:"decisions,omitempty"`
	Exit        string            `json:"exit,omitempty"`
	Winner      string            `json:"winner,omitempty"`
	Route       string            `json:"route,omitempty"`
	Sources     map[string]int    `json:"sources,omitempty"`
	Run         string            `json:"run"`
	Call        engine.Invocation `json:"call"`
	Phase       string            `json:"phase"`
	Output      *engine.Value     `json:"output,omitempty"`
	Next        string            `json:"next,omitempty"`
	Detail      string            `json:"detail,omitempty"`
	Object      string            `json:"object,omitempty"`
}

func (e *Event) attachRun(ctx context.Context) {
	if activity.IsActivity(ctx) {
		e.TemporalRun = activity.GetInfo(ctx).WorkflowExecution.RunID
	}
}

// Record is idempotent across activity retries. The DB is the read model,
// and NATS is a low latency hint for clients that can always refetch it.
func (s *Store) Record(ctx context.Context, e Event) error {
	e.attachRun(ctx)
	if e.Call.Step > 0 {
		e.Object = fmt.Sprintf("%s/%04d-%s.json", e.Run, e.Call.Step, e.Phase)
	}
	body, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if e.Object != "" {
		_, err = s.Objects.PutObject(ctx, bucket, e.Object, bytes.NewReader(body), int64(len(body)), minio.PutObjectOptions{ContentType: "application/json"})
		if err != nil {
			return err
		}
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, "INSERT INTO events(run_id,step,phase,payload) VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING", e.Run, e.Call.Step, e.Phase, body)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE runs SET status=$2,detail=$3 WHERE id=$1 AND status NOT IN ('completed','failed','canceled','rejected')", e.Run, e.Phase, e.Detail)
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	return s.NATS.Publish("runs."+e.Run+".events", body)
}
