package simhub

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
)

// Generate constructs a valid sequence on one pull. Use the saved JSON as
// the durable reproducer. A generator can evolve between releases.
func Generate(seed uint64, n int) Scenario {
	r := rand.New(rand.NewPCG(seed, 17))
	head := func(i int) string { return fmt.Sprintf("%040x", i) }
	sc := Scenario{Repo: "demo/orbit", RepoID: 101, Installation: 1, Steps: []Step{{Op: "open", Number: 7, Title: "Index release notes", SHA: head(1)}}}
	for i := 0; i < n; i++ {
		s := Step{Number: 7, ID: int64(i + 1)}
		switch r.IntN(7) {
		case 0, 1:
			s = Step{Op: "push", Number: 7, SHA: head(i + 2)}
		case 2:
			s = Step{Op: "advance", MS: int64(1+r.IntN(5)) * 1000}
		case 3:
			s.Op = "review"
			s.Actor = "alex"
			s.State = []string{"approved", "changes_requested"}[r.IntN(2)]
		default:
			s.Op = "job"
			s.Name = "test"
			s.State = []string{"success", "failure", "cancelled"}[r.IntN(3)]
		}
		if s.Op != "advance" {
			switch r.IntN(5) {
			case 0:
				s.Drop = true
			case 1:
				s.Duplicate = true
			case 2, 3:
				s.Delay = int64(1+r.IntN(4)) * 1000
			}
		}
		sc.Steps = append(sc.Steps, s)
	}
	sc.Steps = append(sc.Steps, Step{Op: "advance", MS: 5000})
	return sc
}

// Shrink keeps deleting steps while the same caller-defined failure survives.
// The result is one-deletion minimal, not necessarily globally shortest.
// The predicate must be deterministic and run each case in isolation.
func Shrink(sc Scenario, fails func(Scenario) bool) (Scenario, error) {
	if _, err := Run(sc); err != nil {
		return sc, err
	}
	if !fails(sc) {
		return sc, fmt.Errorf("initial scenario does not reproduce the failure")
	}
	for i := 0; i < len(sc.Steps); {
		next := sc
		next.Steps = slices.Delete(slices.Clone(sc.Steps), i, i+1)
		if _, err := Run(next); err == nil && fails(next) {
			sc = next
			i = 0
		} else {
			i++
		}
	}
	return sc, nil
}

// Finding shows where a deliberately naive consumer would accept an old
// green job. This is an example oracle, not a merge policy.
type Finding struct {
	Step     int    `json:"step"`
	Delivery string `json:"delivery"`
	Pull     int    `json:"pull"`
	Checked  string `json:"checked"`
	Head     string `json:"head"`
}

func StaleGreen(sc Scenario) *Finding {
	start := sc
	start.Steps = nil
	h, err := Run(start)
	if err != nil {
		return nil
	}
	for i, s := range sc.Steps {
		if err := h.Apply(s); err != nil {
			return nil
		}
		for _, d := range h.Drain() {
			if d.Event != "workflow_job" {
				continue
			}
			var data struct {
				Job Job `json:"workflow_job"`
			}
			if json.Unmarshal(d.Body, &data) != nil || data.Job.Conclusion != "success" {
				continue
			}
			for _, p := range listPulls(h.truth, data.Job.SHA) {
				if p.State == "open" && p.Head.SHA != data.Job.SHA {
					return &Finding{i + 1, d.ID, p.Number, data.Job.SHA, p.Head.SHA}
				}
			}
		}
	}
	return nil
}
