package runtime

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-github/v88/github"
	"github.com/tbhb-dev/simhub"
)

func reviewRepo(t *testing.T) (func(...string) string, func(string, string) string) {
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := gitText(t.Context(), dir, args...)
		if err != nil {
			t.Fatal(args, err)
		}
		return strings.TrimSpace(out)
	}
	git("init", "-q", "--object-format=sha1")
	commit := func(parent, name string) string {
		t.Helper()
		args := []string{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.org", "commit-tree", "--no-gpg-sign"}
		if parent != "" {
			git("read-tree", parent)
			args = append(args, "-p", parent)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		git("add", "--", name)
		return git(append(args, "-m", name, git("write-tree"))...)
	}
	return git, commit
}

// The proposed review is about the three-dot diff. A separate integration
// check is about the tree that would land on main.
func TestReviewBase(t *testing.T) {
	git, commit := reviewRepo(t)
	base := commit("", "base")
	common := commit(base, "shared")
	head := commit(common, "topic")
	parallel := commit(base, "other")
	type evidence struct{ fork, patch, tree string }
	inspect := func(tip string) evidence {
		return evidence{git("merge-base", tip, head), git("diff", "--no-ext-diff", "--no-textconv", tip+"..."+head), git("merge-tree", "--write-tree", tip, head)}
	}
	reviewed := inspect(base)
	for _, tc := range []struct {
		name, tip                 string
		patchChanged, treeChanged bool
	}{
		{"unchanged", base, false, false},
		{"parallel", parallel, false, true},
		{"absorbed", common, true, false},
	} {
		current := inspect(tc.tip)
		if (current.patch != reviewed.patch) != tc.patchChanged || (current.fork != reviewed.fork) != tc.patchChanged || (current.tree != reviewed.tree) != tc.treeChanged {
			t.Fatal(tc, current, reviewed)
		}
		for _, order := range []string{"before", "held", "after"} {
			t.Run(tc.name+"/"+order, func(t *testing.T) {
				h, err := simhub.Run(simhub.Scenario{Repo: "org/repo", RepoID: 1, Installation: 1, Steps: []simhub.Step{
					{Op: "open", Number: 1, SHA: base}, {Op: "merge", Number: 1, SHA: base},
					{Op: "open", Number: 2, SHA: head}, {Op: "open", Number: 3, SHA: tc.tip},
				}})
				if err != nil {
					t.Fatal(err)
				}
				h.Drain()
				srv := httptest.NewServer(h)
				defer srv.Close()
				url := srv.URL + "/"
				gh, err := github.NewClient(github.WithHTTPClient(srv.Client()), github.WithURLs(&url, &url))
				if err != nil {
					t.Fatal(err)
				}
				apply := func(step simhub.Step) {
					t.Helper()
					if err := h.Apply(step); err != nil {
						t.Fatal(err)
					}
				}
				move := func() {
					if tc.tip != base {
						apply(simhub.Step{Op: "merge", Number: 3, SHA: tc.tip})
					}
				}
				if order == "held" {
					apply(simhub.Step{Op: "hold"})
				}
				if order != "after" {
					move()
				}
				pr, _, err := gh.PullRequests.Get(t.Context(), "org", "repo", 2)
				if err != nil || pr.GetHead().GetSHA() != head {
					t.Fatal(pr, err)
				}
				if order == "after" {
					move()
				}
				var id int64
				if pr.GetBase().GetSHA() == base {
					r, _, err := gh.PullRequests.CreateReview(t.Context(), "org", "repo", 2, &github.PullRequestReviewRequest{CommitID: &head, Event: github.Ptr("APPROVE"), Body: github.Ptr("fixture request 7")})
					if err != nil {
						t.Fatal(err)
					}
					id = r.GetID()
				}
				if order == "held" {
					apply(simhub.Step{Op: "sync"})
				}
				p, _, err := gh.PullRequests.Get(t.Context(), "org", "repo", 2)
				if err != nil || p.GetBase().GetSHA() != tc.tip || p.GetHead().GetSHA() != head {
					t.Fatal(p, err)
				}
				reviews, _, err := gh.PullRequests.ListReviews(t.Context(), "org", "repo", 2, nil)
				if err != nil {
					t.Fatal(err)
				}
				posted := tc.tip == base || order != "before"
				if posted {
					if len(reviews) != 1 || id == 0 || reviews[0].GetID() != id || reviews[0].GetCommitID() != head || reviews[0].GetState() != "APPROVED" {
						t.Fatal(id, reviews)
					}
				} else if id != 0 || len(reviews) != 0 {
					t.Fatal(id, reviews)
				}
				t.Logf("patch changed=%t integrated tree changed=%t review ID=%d", tc.patchChanged, tc.treeChanged, id)
			})
		}
	}
}

// Two independent merges of the same parents have identical trees.
// Both parents are best common ancestors of the resulting tips.
func TestReviewBaseCrissCross(t *testing.T) {
	git, commit := reviewRepo(t)
	root := commit("", "root")
	a, b := commit(root, "left"), commit(root, "right")
	tree := git("merge-tree", "--write-tree", a, b)
	record := func(tree string, parents ...string) string {
		args := []string{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.org", "commit-tree", "--no-gpg-sign", "-m", "fixture"}
		for _, parent := range parents {
			args = append(args, "-p", parent)
		}
		return git(append(args, tree)...)
	}
	main := record(tree, a, b)
	head := commit(record(tree, b, a), "topic")
	files := func(revs ...string) string {
		args := []string{"diff", "--name-only", "--no-ext-diff", "--no-textconv"}
		return strings.Join(strings.Fields(git(append(args, revs...)...)), ",")
	}
	check := func(head, left, right, direct string) {
		t.Helper()
		bases := strings.Fields(git("merge-base", "--all", main, head))
		if len(bases) != 2 || !(bases[0] == a && bases[1] == b || bases[0] == b && bases[1] == a) {
			t.Fatal(bases)
		}
		fromA, fromB := files(a, head), files(b, head)
		auto, tips := files(main+"..."+head), files(main, head)
		integrated := git("merge-tree", "--write-tree", main, head)
		landed := files(main, integrated)
		t.Logf("left=%s right=%s three-dot=%s tips=%s landed=%s", fromA, fromB, auto, tips, landed)
		if fromA != left || fromB != right || (auto != left && auto != right) || tips != direct || landed != direct || integrated != git("rev-parse", head+"^{tree}") {
			t.Fatal("unexpected review scope")
		}
	}
	check(head, "right,topic", "left,topic", "topic")
	// Build a descendant retaining only root and topic. Each candidate
	// ancestor lacks one of the two files deleted by this commit.
	git("read-tree", head)
	git("update-index", "--force-remove", "--", "left", "right")
	deleted := record(git("write-tree"), head)
	check(deleted, "left,topic", "right,topic", "left,right,topic")

	// Insert one tree-preserving commit per main parent. A shallow boundary
	// can now hide a single ancestry edge while both tips stay fixed.
	l := record(git("rev-parse", a+"^{tree}"), a)
	r := record(git("rev-parse", b+"^{tree}"), b)
	main = record(tree, l, r)
	check(deleted, "left,topic", "right,topic", "left,right,topic")
	for _, tc := range []struct{ cut, base, paths string }{
		{l, b, "right,topic"},
		{r, a, "left,topic"},
	} {
		boundary := filepath.Join(t.TempDir(), "shallow")
		if err := os.WriteFile(boundary, []byte(tc.cut+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		shallow := func(args ...string) string { return git(append([]string{"--shallow-file", boundary}, args...)...) }
		base := shallow("merge-base", "--all", main, deleted)
		patch := strings.Join(strings.Fields(shallow("diff", "--name-only", "--no-ext-diff", "--no-textconv", main+"..."+deleted)), ",")
		merged := shallow("merge-tree", "--write-tree", main, deleted)
		landed := files(main, merged)
		retained := strings.Join(strings.Fields(git("ls-tree", "--name-only", merged)), ",")
		want := "left,root,topic"
		if tc.cut == r {
			want = "right,root,topic"
		}
		t.Logf("shallow patch=%s landed=%s retained=%s", patch, landed, retained)
		if base != tc.base || patch != tc.paths || landed != tc.paths || retained != want {
			t.Fatal(base, tc)
		}
	}
}

// Recreate the same trees with controlled timestamps. Vary the ordering
// of the parents on main independently of the dates on the two bases.
func TestReviewBaseChoice(t *testing.T) {
	git, commit := reviewRepo(t)
	stamp := func(author, committer string) {
		const prefix = "2020-01-01T00:00:"
		t.Setenv("GIT_AUTHOR_DATE", prefix+author+"Z")
		t.Setenv("GIT_COMMITTER_DATE", prefix+committer+"Z")
	}
	stamp("00", "00")
	root := commit("", "root")
	var expectedTree string
	for _, dates := range []struct{ authorL, authorR, commitL, commitR string }{
		{"01", "01", "02", "02"},
		{"02", "01", "02", "02"},
		{"01", "02", "02", "02"},
		{"01", "01", "03", "02"},
		{"01", "01", "02", "03"},
	} {
		stamp(dates.authorL, dates.commitL)
		left := commit(root, "left")
		stamp(dates.authorR, dates.commitR)
		right := commit(root, "right")
		stamp("04", "04")
		tree := git("merge-tree", "--write-tree", left, right)
		join := func(name, a, b string) string {
			return git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.org", "commit-tree", "--no-gpg-sign", "-p", a, "-p", b, "-m", name, tree)
		}
		topic := join("branch", left, right)
		stamp("05", "05")
		head := commit(topic, "topic")
		for _, order := range []string{"LR", "RL"} {
			a, b := left, right
			if order == "RL" {
				a, b = b, a
			}
			main := join("main", a, b)
			bases := strings.Fields(git("merge-base", "--all", main, head))
			scope := strings.Fields(git("diff", "--name-only", "--no-ext-diff", "--no-textconv", main+"..."+head))
			merged := git("merge-tree", "--write-tree", main, head)
			if expectedTree == "" {
				expectedTree = merged
			}
			t.Logf("dates=%v order=%s main=%.10s head=%.10s paths=%v merged=%.10s", dates, order, main, head, scope, merged)
			if len(bases) != 2 || len(scope) != 2 || (scope[0] != "left" && scope[0] != "right") || scope[1] != "topic" || merged != expectedTree || merged != git("rev-parse", head+"^{tree}") {
				t.Fatal(bases, scope, merged)
			}
		}
	}
}
