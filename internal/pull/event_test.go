package pull

import (
	"fmt"
	"strings"
	"testing"
)

func TestObservations(t *testing.T) {
	head := strings.Repeat("b", 40)
	old := strings.Repeat("a", 40)
	event := func(action, fields string) []byte {
		return []byte(fmt.Sprintf(`{"action":%q,"installation":{"id":99},"repository":{"id":42,"full_name":"%s"},"pull_request":{"number":7,"head":{"sha":"%s"}}%s}`, action, Repository, head, fields))
	}
	for _, tc := range []struct{ kind, action, fields, want string }{
		{"pull_request", "opened", "", "Pushed"},
		{"pull_request", "synchronize", "", "Pushed"},
		{"pull_request", "reopened", "", "Pushed"},
		{"pull_request", "closed", "", "SyncRequested"},
		{"pull_request_review", "dismissed", "", "SyncRequested"},
		{"pull_request_review", "submitted", `,"review":{"id":12,"state":"CHANGES_REQUESTED","commit_id":"` + old + `"}`, "ReviewSubmitted"},
		{"workflow_job", "completed", `,"workflow_job":{"id":8,"head_sha":"` + old + `","name":"slugify","conclusion":"failure"}`, "JobCompleted"},
		{"workflow_job", "in_progress", "", ""},
		{"issues", "opened", "", ""},
	} {
		o, err := Parse(tc.kind, "delivery", event(tc.action, tc.fields))
		if err != nil {
			t.Fatal(err)
		}
		v := o.Input(Snapshot{Number: 7, Head: head}, true)
		if v.Tag != tc.want {
			t.Fatalf("%s %s: %v", tc.kind, tc.action, v)
		}
		if v.Tag == "ReviewSubmitted" && (v.Data["state"] != "changes_requested" || v.Data["reviewed"] != old || v.Data["head"] != head) {
			t.Fatal(v)
		}
		if v.Tag == "JobCompleted" && (v.Data["checked"] != old || v.Data["failed"] != true || v.Data["required"] != true || v.Data["repairOpen"] != false) {
			t.Fatal(v)
		}
		if tc.action == "closed" && o.Input(Snapshot{Number: 7, Head: head, Closed: true}, false).Tag != "Closed" {
			t.Fatal(o)
		}
	}
	raw := event("opened", "")
	if _, err := Parse("pull_request", "", raw); err == nil {
		t.Fatal("missing delivery")
	}
	other := strings.Replace(string(raw), Repository, "tbhb-dev/temporal-interpreter", 1)
	if o, err := Parse("pull_request", "x", []byte(other)); o.Kind != "" || err != nil {
		t.Fatal("wrong repository")
	}
	if _, err := Parse("pull_request_review", "x", event("submitted", `,"review":{"id":12,"state":"changes_requested"}`)); err == nil {
		t.Fatal("missing reviewed commit")
	}
}
