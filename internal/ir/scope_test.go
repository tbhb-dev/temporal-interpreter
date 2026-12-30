package ir

import (
	"bytes"
	"os"
	"testing"
)

func TestScopedGraphContracts(t *testing.T) {
	for _, tc := range []struct{ name, from, to string }{
		{"batch", `"concurrency":2`, `"concurrency":0`},
		{"batch", `"concurrency":2`, `"concurrency":17`},
		{"batch", `"maxVisits":3`, `"maxVisits":0`},
		{"batch", `"failure":{"to":"empty"},`, ""},
		{"batch", `"release","hold"`, `"release","release"`},
		{"batch", `"ready","kind":"end","input":"Job"`, `"ready","kind":"end","input":"Batch"`},
		{"contest", `"compile","kind":"script"`, `"compile","kind":"approval"`},
		{"contest", `"east","kind":"script","input":"Builds","returns":"Mirror"`, `"east","kind":"script","input":"Builds","returns":"Builds"`},
	} {
		b, err := os.ReadFile("../../examples/" + tc.name + ".json")
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(b, []byte(tc.from)) {
			t.Fatal("fixture drift", tc)
		}
		if _, err = Compile(bytes.Replace(b, []byte(tc.from), []byte(tc.to), 1), Registry{}); err == nil {
			t.Fatal(tc)
		}
	}
}
