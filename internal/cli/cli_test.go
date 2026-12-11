package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jfryman/hinge/internal/facts"
	"github.com/jfryman/hinge/internal/forge"
)

const starterPolicy = "../../examples/starter/policy.yaml"

type fake struct {
	changes map[int]*facts.Change
	list    []forge.Summary
}

func (f *fake) Fetch(_ context.Context, ref forge.Ref, _ forge.Options) (*facts.Change, error) {
	c := *f.changes[ref.Number]
	return &c, nil
}

func (f *fake) ListMerged(context.Context, forge.Ref, time.Time) ([]forge.Summary, error) {
	return f.list, nil
}

func change(n int, author string, paths ...string) *facts.Change {
	c := &facts.Change{Forge: "gitlab", Repo: "group/app", Number: n, Title: "change", Author: author, HeadSHA: "abcdef0123456789",
		TargetBranch: "main", DefaultBase: true, CI: facts.CI{Status: "success", SHA: "abcdef0123456789"}}
	for _, p := range paths {
		c.Files = append(c.Files, facts.File{Path: p, Status: "modified", Additions: 3})
	}
	return c
}

func run(t *testing.T, f *fake, getenv map[string]string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := Run(context.Background(), args, Env{Stdout: &out, Stderr: &errb,
		Getenv:    func(k string) string { return getenv[k] },
		NewClient: func(forge.Ref, string) (forge.Client, error) { return f, nil },
		Now:       func() time.Time { return time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC) }})
	return code, out.String(), errb.String()
}

func TestEval(t *testing.T) {
	f := &fake{changes: map[int]*facts.Change{
		1: change(1, "agent-frontier", "README.md"),
		2: change(2, "agent-frontier", "db/migrations/1.sql", "README.md"),
	}}
	code, out, _ := run(t, f, nil, "eval", "--policy", starterPolicy, "https://gitlab.example/group/app/-/merge_requests/1")
	if code != ExitOK || !strings.Contains(out, "tier:      T0") || !strings.Contains(out, "dry run") || !strings.Contains(out, "checklist: nothing missing") {
		t.Errorf("docs change: code %d\n%s", code, out)
	}
	audit := filepath.Join(t.TempDir(), "audit.jsonl")
	code, out, _ = run(t, f, nil, "eval", "--policy", starterPolicy, "--audit", audit, "https://gitlab.example/group/app/-/merge_requests/2")
	if code != ExitNeedsHuman || !strings.Contains(out, "tier:      T3") || !strings.Contains(out, "[agent] split:schema-migration") || !strings.Contains(out, "[human] t3") {
		t.Errorf("migration: code %d\n%s", code, out)
	}
	if code, out, _ = run(t, f, nil, "audit", "verify", audit); code != ExitOK || !strings.Contains(out, "1 records") {
		t.Errorf("audit verify: %d %s", code, out)
	}
	// The kill switch from the environment.
	code, out, _ = run(t, f, map[string]string{"HINGE_HUMANS_ONLY": "1"}, "eval", "--policy", starterPolicy, "--json", "https://gitlab.example/group/app/-/merge_requests/1")
	var got struct {
		DryRun   bool `json:"dry_run"`
		Decision struct {
			Tier          string `json:"tier"`
			MergeEligible bool   `json:"merge_eligible"`
		} `json:"decision"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || code != ExitNeedsHuman || !got.DryRun || got.Decision.Tier != "T2" || got.Decision.MergeEligible {
		t.Errorf("humans-only: code %d err %v\n%s", code, err, out)
	}
	for _, args := range [][]string{{}, {"eval"}, {"eval", "https://gitlab.example/group/app/-/merge_requests/1"}, {"nope"},
		{"eval", "--policy", starterPolicy, "https://gitlab.example/group/app"}} {
		if code, _, _ := run(t, f, nil, args...); code != ExitUsage {
			t.Errorf("%v: code %d, want usage", args, code)
		}
	}
}

func TestBacktest(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 1, d, 0, 0, 0, 0, time.UTC) }
	f := &fake{
		changes: map[int]*facts.Change{
			1: change(1, "agent-frontier", "deploy/app.yaml"),
			2: change(2, "agent-frontier", "README.md"),
			3: change(3, "agent-frontier", "deploy/app.yaml"),
			4: change(4, "agent-frontier", "internal/a/a.go"),
			5: change(5, "agent-frontier", "internal/a/a.go"),
		},
		list: []forge.Summary{
			{Number: 1, Title: "Raise memory limit", Author: "agent-frontier", MergedBy: "alice", MergedAt: day(1)},
			{Number: 2, Title: "Docs", Author: "agent-frontier", MergedBy: "agent-frontier", MergedAt: day(2)},
			{Number: 3, Title: `Revert "Raise memory limit"`, Author: "agent-frontier", MergedBy: "alice", MergedAt: day(3)},
			{Number: 4, Title: "Add parser", Author: "agent-frontier", MergedBy: "alice", MergedAt: day(4)},
			{Number: 5, Title: "fix: parser crash", Description: "follow-up", Author: "agent-frontier", MergedBy: "alice", MergedAt: day(5)},
		},
	}
	code, out, errOut := run(t, f, nil, "backtest", "--policy", starterPolicy, "https://gitlab.example/group/app")
	if code != ExitOK {
		t.Fatalf("code %d: %s", code, errOut)
	}
	rows := map[int]BacktestRow{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		var r BacktestRow
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatal(err)
		}
		rows[r.Number] = r
	}
	if len(rows) != 5 || rows[1].MergerKind != "human" || rows[2].MergerKind != "agent" {
		t.Fatalf("rows: %+v", rows)
	}
	if fu := rows[1].FollowUps; len(fu) != 1 || fu[0].Kind != "revert" || fu[0].Number != 3 {
		t.Errorf("revert not linked: %+v", fu)
	}
	if fu := rows[4].FollowUps; len(fu) != 1 || fu[0].Kind != "fix_same_files" || fu[0].Number != 5 {
		t.Errorf("fix not linked: %+v", fu)
	}
	if len(rows[2].FollowUps) != 0 || !strings.Contains(errOut, "evaluated 5 merged changes") {
		t.Errorf("docs change has follow-ups, or no summary: %+v\n%s", rows[2].FollowUps, errOut)
	}
}
