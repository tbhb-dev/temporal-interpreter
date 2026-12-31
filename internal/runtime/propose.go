package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
)

// Only the local CLI calls this. A lost ACP response leaves the claim in
// place so redelivery, a restart or an operator retry cannot buy a second turn.
func (s *Store) ProposeSlugify(ctx context.Context, repair, head string) (string, error) {
	ref, err := exec.CommandContext(ctx, "git", "-C", testRepo(), "rev-parse", "--verify", "HEAD^{commit}").Output()
	if err != nil || strings.TrimSpace(string(ref)) != head {
		return "", fmt.Errorf("expected exact test checkout HEAD")
	}
	var run string
	var reason []byte
	err = s.DB.QueryRowContext(ctx, `UPDATE pull_repairs r SET proposal='{"status":"started"}'
 FROM pull_owners o,pull_inbox i WHERE r.id=$1 AND r.head=$2 AND r.status='prepared' AND r.proposal IS NULL
 AND o.run_id=r.run_id AND o.generation=r.generation AND NOT o.closed
 AND i.repair_id=r.id AND i.reason->'data'->'job'->>'job'='slugify'
 RETURNING r.run_id,i.reason`, repair, head).Scan(&run, &reason)
	if err != nil {
		return "", fmt.Errorf("need unclaimed current slugify repair: %w", err)
	}
	r, err := review.New(ir.Value{Tag: "FactoryIssue", Data: map[string]any{"number": 1}}, "factory-acp")
	if err != nil {
		return "", err
	}
	r.Head = head
	r.Factory.Body = "The PR check named slugify fails because slugify.mjs is missing. Implement the module to pass the acceptance tests. Recorded job: " + string(reason)
	call := ir.Call{Activity: "FixPatch"}
	call.ID = "fix"
	ev, err := s.factory(run, call)(ctx, r)
	if err != nil {
		return "", err
	}
	path := ".local/" + repair + ".patch"
	if err = os.WriteFile(path, []byte(ev.Patch), 0600); err != nil {
		return "", err
	}
	tests, passed, err := runAcceptance(ctx, head, ev.Round)
	if err != nil {
		return path, err
	}
	status := "failed"
	if passed {
		status = "passed"
	}
	result, _ := json.Marshal(map[string]string{"agentRun": ev.AgentRun, "status": status, "digest": ev.Digest, "tests": tests})
	if _, err = s.DB.ExecContext(ctx, "UPDATE pull_repairs SET proposal=$2 WHERE id=$1", repair, result); err != nil {
		return path, err
	}
	if !passed {
		return path, fmt.Errorf("see %s: %s", path, tests)
	}
	return path, nil
}
