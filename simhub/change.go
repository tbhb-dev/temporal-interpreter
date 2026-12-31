package simhub

import (
	"fmt"
	"slices"
	"strings"
)

type object = map[string]any

// Validate before changing state. Webhooks are encoded at mutation time,
// including when the corresponding read projection is frozen.
func (h *Hub) change(s Step) (string, object, error) {
	st := &h.truth
	n := s.Number
	p, exists := st.Pulls[n]
	bad := func(why string) (string, object, error) { return "", nil, fmt.Errorf("%s", why) }
	switch s.Op {
	case "issue", "open":
		if n <= 0 || exists || st.Issues[n].Number != 0 {
			return bad("expected an unused positive number")
		}
		if s.Op == "issue" {
			if s.Title == "" {
				return bad("missing title")
			}
			issue := Issue{int64(n), n, s.Title, "open"}
			st.Issues[n] = issue
			return "issues", object{"action": "opened", "issue": issue}, nil
		}
		if !sha.MatchString(s.SHA) {
			return bad("expected a 40-character lowercase commit SHA")
		}
		if s.Branch == "" {
			s.Branch = fmt.Sprintf("pull/%d", n)
		}
		if _, used := st.Branches[s.Branch]; used {
			return bad("branch already exists")
		}
		p = Pull{Number: n, Title: s.Title, State: "open", Generation: 1, Base: Ref{"main", st.Branches["main"], h.repo}, Head: Ref{s.Branch, s.SHA, h.repo}}
		st.Pulls[n] = p
		st.Commits[n] = []string{s.SHA}
		st.Branches[s.Branch] = s.SHA
		return "pull_request", object{"action": "opened", "number": n, "pull_request": p.wire()}, nil
	case "job":
		if s.SHA == "" {
			s.SHA = p.Head.SHA
		}
		if !sha.MatchString(s.SHA) || s.ID <= 0 || s.Name == "" || s.Attempt < 0 || s.Run < 0 {
			return bad("job requires sha or pull number, positive id and name")
		}
		if s.Run == 0 {
			s.Run = s.ID
		}
		if s.Attempt == 0 {
			s.Attempt = 1
		}
		j := Job{s.ID, s.Run, s.Attempt, s.Name, s.SHA, "completed", s.State}
		switch s.State {
		case "queued", "in_progress":
			j.Status = s.State
			j.Conclusion = ""
		case "success", "failure", "cancelled", "skipped", "neutral", "timed_out":
		default:
			return bad("unknown job state")
		}
		i := slices.IndexFunc(st.Jobs, func(v Job) bool { return v.ID == s.ID })
		if i < 0 {
			st.Jobs = append(st.Jobs, j)
		} else {
			old := st.Jobs[i]
			if old.Status == "completed" || old.Run != j.Run || old.Attempt != j.Attempt || old.SHA != j.SHA || old.Name != j.Name || j.Status == "queued" {
				return bad("job identity or transition invalid")
			}
			st.Jobs[i] = j
		}
		return "workflow_job", object{"action": j.Status, "workflow_job": j}, nil
	}
	if !exists {
		return bad("unknown pull request")
	}
	payload := object{"number": n}
	switch s.Op {
	case "push":
		if p.State != "open" || !sha.MatchString(s.SHA) || s.SHA == p.Head.SHA {
			return bad("push requires an open pull and a different valid SHA")
		}
		payload["action"] = "synchronize"
		payload["before"], payload["after"] = p.Head.SHA, s.SHA
		p.Generation++
		p.Head.SHA = s.SHA
		st.Branches[p.Head.Ref] = s.SHA
		st.Commits[n] = append(st.Commits[n], s.SHA)
	case "close", "merge":
		if p.State != "open" {
			return bad("pull is closed")
		}
		if s.Op == "merge" {
			if s.SHA != p.Head.SHA {
				return bad("head changed")
			}
			p.Merged = true
			st.Branches[p.Base.Ref] = s.SHA
			for number, other := range st.Pulls {
				if number != n && other.State == "open" {
					other.Base.SHA = s.SHA
					st.Pulls[number] = other
				}
			}
		}
		p.State = "closed"
		payload["action"] = "closed"
	case "reopen":
		if p.State != "closed" || p.Merged {
			return bad("pull cannot reopen")
		}
		p.State = "open"
		p.Generation++
		p.Base.SHA = st.Branches["main"]
		payload["action"] = "reopened"
	case "review", "dismiss":
		if s.ID <= 0 {
			return bad("expected a positive review id")
		}
		rs := st.Reviews[n]
		i := slices.IndexFunc(rs, func(r Review) bool { return r.ID == s.ID })
		if s.Op == "dismiss" {
			if i < 0 || rs[i].State == "DISMISSED" {
				return bad("no active review")
			}
			rs[i].State = "DISMISSED"
			payload["action"] = "dismissed"
		} else {
			if s.SHA == "" {
				s.SHA = p.Head.SHA
			}
			if i >= 0 || s.Actor == "" || !slices.Contains(st.Commits[n], s.SHA) || !slices.Contains([]string{"approved", "changes_requested", "commented"}, s.State) {
				return bad("invalid review, commit or actor")
			}
			i = len(rs)
			rs = append(rs, Review{ID: s.ID, User: map[string]string{"login": s.Actor}, Commit: s.SHA, State: strings.ToUpper(s.State), Body: s.Text})
			st.Reviews[n] = rs
			payload["action"] = "submitted"
		}
		r := rs[i]
		r.State = strings.ToLower(r.State)
		payload["review"], payload["pull_request"] = r, p.wire()
		return "pull_request_review", payload, nil
	default:
		return bad("unknown operation")
	}
	st.Pulls[n] = p
	payload["pull_request"] = p.wire()
	return "pull_request", payload, nil
}
