// Package pull adapts signed GitHub observations to the pinned PullEvent graph.
package pull

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
)

const Repository = "tbhb-dev/temporal-interpreter-test"
const Subject = "github.pull.wake"

type Observation struct {
	Installation                                   int64
	Repository                                     int64
	Number                                         int
	Key, Kind, SHA, Job, Review, State, Conclusion string
	Failed                                         bool
}

type Snapshot struct {
	Number int
	Head   string
	Closed bool
}

var sha = regexp.MustCompile("^[a-f0-9]{40}$")

// Decode only the fields used for routing. Never persist webhook bodies,
// review prose, or user-supplied endpoints.
func Parse(kind, delivery string, raw []byte) (Observation, error) {
	var e struct {
		Action       string
		Installation struct{ ID int64 }
		Repository   struct {
			ID       int64
			FullName string `json:"full_name"`
		}
		Pull struct {
			Number int
			Head   struct{ SHA string }
		} `json:"pull_request"`
		Review struct {
			ID     int64
			State  string
			Commit string `json:"commit_id"`
		}
		Job struct {
			ID               int64
			Name, Conclusion string
			SHA              string `json:"head_sha"`
		} `json:"workflow_job"`
	}
	var zero Observation
	if err := json.Unmarshal(raw, &e); err != nil {
		return zero, err
	}
	if e.Repository.FullName != Repository {
		return zero, nil
	}
	o := Observation{Installation: e.Installation.ID, Repository: e.Repository.ID, Number: e.Pull.Number, SHA: e.Pull.Head.SHA, Key: "delivery/" + delivery}
	switch kind {
	case "pull_request":
		switch e.Action {
		case "opened", "reopened", "synchronize":
			o.Kind = "Pushed"
		case "closed":
			o.Kind = "Closed"
		default:
			return zero, nil
		}
	case "pull_request_review":
		if e.Action == "dismissed" {
			o.Kind = "SyncRequested"
			break
		}
		if e.Action != "submitted" {
			return zero, nil
		}
		o.Kind = "ReviewSubmitted"
		o.State = strings.ToLower(e.Review.State)
		if o.State != "approved" && o.State != "changes_requested" && o.State != "commented" {
			return zero, nil
		}
		if e.Review.ID <= 0 {
			return zero, fmt.Errorf("missing review")
		}
		o.SHA = e.Review.Commit
		o.Review = fmt.Sprint(e.Review.ID)
		o.Key = "review/" + o.Review
	case "workflow_job":
		if e.Action != "completed" {
			return zero, nil
		}
		if e.Job.ID <= 0 || e.Job.Name == "" || len(e.Job.Name) > 512 {
			return zero, fmt.Errorf("invalid job")
		}
		o.Kind = "JobCompleted"
		o.Number = 0 // GitHub jobs can be associated with multiple pulls.
		o.Job = e.Job.Name
		o.SHA = e.Job.SHA
		o.Conclusion = e.Job.Conclusion
		o.Failed = e.Job.Conclusion == "failure"
		o.Key = fmt.Sprintf("job/%d", e.Job.ID)
	default:
		return zero, nil
	}
	if delivery == "" || len(delivery) > 128 || o.Repository <= 0 || o.Installation <= 0 || (o.Number <= 0 && kind != "workflow_job") || !sha.MatchString(o.SHA) {
		return zero, fmt.Errorf("invalid delivery identity")
	}
	return o, nil
}

func (o Observation) Owner(number int) string { return fmt.Sprintf("pull-%d-%d", o.Repository, number) }

func (o Observation) Input(p Snapshot, required bool) ir.Value {
	d := map[string]any{"pull": fmt.Sprintf("%d/%d", o.Repository, p.Number)}
	tag := o.Kind
	switch tag {
	case "JobCompleted":
		d["head"], d["checked"], d["job"] = p.Head, o.SHA, o.Job
		d["failed"], d["required"], d["repairOpen"] = o.Failed, required, false
	case "ReviewSubmitted":
		d["head"], d["reviewed"], d["review"] = p.Head, o.SHA, o.Review
		d["state"], d["repairOpen"] = o.State, false
	case "Pushed", "Closed":
		// A delayed synchronize/close must not resurrect or close the owner.
		if p.Closed {
			tag = "Closed"
		} else if o.Kind == "Closed" || o.SHA != p.Head {
			tag = "SyncRequested"
		} else {
			d["head"] = p.Head
		}
	}
	return ir.Value{Tag: tag, Data: d}
}
