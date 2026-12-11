package evaluate

import (
	"math/rand"
	"os"
	"strings"
	"testing"

	"github.com/jfryman/hinge/internal/facts"
	"github.com/jfryman/hinge/internal/policy"
)

const sha = "1111111111111111111111111111111111111111"

func starter(t testing.TB, edits ...string) *policy.Policy {
	t.Helper()
	b, err := os.ReadFile("../../examples/starter/policy.yaml")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for i := 0; i+1 < len(edits); i += 2 {
		if !strings.Contains(s, edits[i]) {
			t.Fatalf("starter policy does not contain %q", edits[i])
		}
		s = strings.Replace(s, edits[i], edits[i+1], 1)
	}
	p, err := policy.Load([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func green() facts.CI {
	return facts.CI{Status: facts.CISuccess, SHA: sha, Checks: []facts.Check{
		{Name: "test", Status: facts.CISuccess}, {Name: "lint", Status: facts.CISuccess}, {Name: "gitleaks", Status: facts.CISuccess}}}
}

// change builds a ready change by an author with green CI on the head commit.
func change(author string, paths ...string) *facts.Change {
	c := &facts.Change{Forge: "gitlab", Repo: "group/app", Number: 7, Author: author, HeadSHA: sha,
		TargetBranch: "main", DefaultBase: true, CI: green()}
	for _, p := range paths {
		c.Files = append(c.Files, facts.File{Path: p, Status: "modified", Additions: 10, Deletions: 2})
	}
	return c
}

func item(d Decision, id string) *Item {
	for i := range d.Checklist {
		if d.Checklist[i].ID == id {
			return &d.Checklist[i]
		}
	}
	return nil
}

func hasReason(d Decision, code string) bool {
	for _, r := range d.Reasons {
		if r.Code == code {
			return true
		}
	}
	return false
}

func TestDocsOnlyIsT0(t *testing.T) {
	p := starter(t)
	// "backup" in a docs path must not trip the backup door: docs are inert.
	d := Evaluate(p, change("agent-frontier", "README.md", "docs/design.md", "runbooks/backup-restore.md"))
	if d.Tier != policy.T0 || d.Action != ActionMerge || !d.MergeEligible || len(d.Checklist) != 0 {
		t.Fatalf("docs-only: %+v", d)
	}
}

func TestMigrationIsAtLeastT2WhateverTheProof(t *testing.T) {
	p := starter(t)
	c := change("agent-frontier", "app/db/migrations/0042_add_index.sql", "app/db/migrations_test.go")
	c.Review = &facts.Review{Author: "review-bot", SHA: sha, Ready: true, TestsResult: "pass", SilentDropRisk: "none"}
	c.Record = &facts.Record{Merged: 500}
	c.Approvals = []facts.Approval{{User: "alice", SHA: sha}}
	c.Plan = &facts.Plan{Source: "json", Add: 1}
	d := Evaluate(p, c)
	if d.Tier < policy.T2 || d.RiskTier < policy.T2 || d.MergeEligible {
		t.Fatalf("migration with every proof: tier %s risk %s eligible %v", d.Tier, d.RiskTier, d.MergeEligible)
	}
	if d.Tier != policy.T3 || d.Action != ActionHumanOnly {
		t.Errorf("starter policy puts migrations at T3/human_only, got %s/%s", d.Tier, d.Action)
	}
	// The same holds for a human author: a door is about the change, not who wrote it.
	if h := Evaluate(p, change("alice", "app/db/migrations/0042_add_index.sql")); h.Tier < policy.T2 || h.MergeEligible {
		t.Errorf("human migration: %s eligible %v", h.Tier, h.MergeEligible)
	}
}

func TestPlanWithAnyDestroyIsAtLeastT2(t *testing.T) {
	p := starter(t, "ceilings: {infra: propose}\n    needs_guardrails: basic", "needs_guardrails: basic")
	c := change("agent-frontier", "main.tf")
	c.Plan = &facts.Plan{Source: "json", Add: 3, Change: 1}
	if d := Evaluate(p, c); d.RiskTier != policy.T1 {
		t.Fatalf("clean plan: risk %s, want T1 (%+v)", d.RiskTier, d.Reasons)
	}
	for _, pl := range []*facts.Plan{{Destroy: 1}, {Replace: 1}, {Add: 9, Destroy: 1}} {
		c.Plan = pl
		d := Evaluate(p, c)
		if d.RiskTier < policy.T2 || d.MergeEligible || !hasReason(d, "door:infra-destroy") {
			t.Errorf("plan %+v: risk %s eligible %v", *pl, d.RiskTier, d.MergeEligible)
		}
	}
	c.Plan = nil
	d := Evaluate(p, c)
	if d.RiskTier < policy.T2 || item(d, "plan") == nil {
		t.Errorf("no plan: risk %s, checklist %+v", d.RiskTier, d.Checklist)
	}
}

func TestMissingCICaps(t *testing.T) {
	p := starter(t)
	for _, ci := range []facts.CI{
		{}, {Status: facts.CIMissing}, {Status: facts.CIPending, SHA: sha}, {Status: facts.CIFailed, SHA: sha},
		{Status: facts.CISuccess, SHA: "2222222222222222222222222222222222222222"}, // green, but for an older commit
	} {
		c := change("agent-frontier", "README.md")
		c.CI = ci
		d := Evaluate(p, c)
		if d.Tier != policy.T2 || d.MergeEligible || d.Action != ActionWaitHuman {
			t.Errorf("ci %+v on a docs change: tier %s action %s", ci, d.Tier, d.Action)
		}
		it := item(d, "ci")
		if it == nil || it.Who != "agent" || it.WouldBe == nil || *it.WouldBe != policy.T0 {
			t.Errorf("ci %+v: checklist item %+v", ci, it)
		}
	}
}

func TestProposeOnlyNeverMergeEligible(t *testing.T) {
	p := starter(t)
	for _, author := range []string{"agent-small", "someone-unknown"} {
		for _, paths := range [][]string{
			{"README.md"}, {"docs/a.md", "lode/b.md"}, {"internal/x/x.go", "internal/x/x_test.go", "docs/x.md"},
			{"deploy/app.yaml"}, {"main.tf"}, {"db/migrations/1.sql"}, {},
		} {
			c := change(author, paths...)
			c.Review = &facts.Review{Author: "review-bot", SHA: sha, Ready: true}
			c.Record = &facts.Record{Merged: 1000}
			c.Approvals = []facts.Approval{{User: author, SHA: sha}, {User: "agent-frontier", SHA: sha}}
			d := Evaluate(p, c)
			if d.MergeEligible || d.Tier < policy.T2 || d.Ceiling != policy.Propose {
				t.Errorf("%s %v: tier %s eligible %v ceiling %s", author, paths, d.Tier, d.MergeEligible, d.Ceiling)
			}
		}
	}
	// Its docs change is still T0 as a risk: only the ceiling holds it.
	d := Evaluate(p, change("agent-small", "README.md"))
	if d.RiskTier != policy.T0 || !hasReason(d, "ceiling") || item(d, "approval") == nil {
		t.Errorf("propose-only docs: %+v", d)
	}
}

func TestRefusalChecklist(t *testing.T) {
	p := starter(t)
	c := change("agent-frontier", "internal/billing/charge.go", "internal/billing/migrations/0007.sql", ".github/workflows/ci.yml")
	c.CI = facts.CI{Status: facts.CIFailed, SHA: sha}
	d := Evaluate(p, c)
	if d.Tier != policy.T3 || d.MergeEligible {
		t.Fatalf("tier %s", d.Tier)
	}
	want := map[string]string{ // id -> who
		"ci": "agent", "split:schema-migration": "agent", "door:schema-migration": "human", "t3": "human",
	}
	for id, who := range want {
		it := item(d, id)
		if it == nil {
			t.Errorf("checklist lacks %q: %+v", id, d.Checklist)
			continue
		}
		if it.Who != who || it.Text == "" {
			t.Errorf("%s: %+v", id, it)
		}
	}
	sp := item(d, "split:schema-migration")
	if sp == nil || sp.WouldBe == nil || *sp.WouldBe != policy.T2 || len(sp.Files) != 1 || sp.Files[0] != "internal/billing/migrations/0007.sql" {
		t.Errorf("split item: %+v", sp)
	}
	if ci := item(d, "ci"); ci == nil || ci.Run != "make fmt && make lint && make test" || !strings.Contains(ci.Text, "CI is failed for head 11111111") {
		t.Errorf("ci item: %+v", ci)
	}
	if dr := item(d, "door:schema-migration"); dr == nil || !strings.Contains(dr.Text, "down-migration") {
		t.Errorf("door item should carry the policy's proof text: %+v", dr)
	}
	// Code without tests or docs: both rank-up items, each with what it buys.
	d = Evaluate(p, change("agent-frontier", "internal/billing/charge.go"))
	if d.Tier != policy.T1 || d.ReachableTier != policy.T0 || item(d, "tests") == nil || item(d, "guidance") == nil {
		t.Fatalf("code only: tier %s reachable %s checklist %+v", d.Tier, d.ReachableTier, d.Checklist)
	}
	if it := item(d, "tests"); it.Run != "make test" || len(it.Files) != 1 {
		t.Errorf("tests item: %+v", it)
	}
	c = change("agent-frontier", "internal/billing/charge.go", "internal/billing/charge_test.go")
	c.Description = "Fix rounding.\n\nGuidance-Unchanged: behaviour documented in docs/billing.md is the same"
	if d = Evaluate(p, c); d.Tier != policy.T0 || len(d.Checklist) != 0 {
		t.Errorf("code + tests + trailer: tier %s checklist %+v", d.Tier, d.Checklist)
	}
}

func TestCeilingsAndApprovals(t *testing.T) {
	p := starter(t)
	c := change("agent-mid", "deploy/app.yaml")
	d := Evaluate(p, c)
	if d.Ceiling != policy.Propose || d.Action != ActionWaitHuman || !hasReason(d, "ceiling_kind") {
		t.Fatalf("agent-mid manifests: %+v", d)
	}
	for _, ap := range []facts.Approval{{User: "agent-mid", SHA: sha}, {User: "agent-frontier", SHA: sha}, {User: "alice", SHA: "old"}} {
		c.Approvals = []facts.Approval{ap}
		if d = Evaluate(p, c); d.MergeEligible {
			t.Errorf("approval %+v must not count", ap)
		}
	}
	c.Approvals = []facts.Approval{{User: "alice", SHA: sha}}
	if d = Evaluate(p, c); d.Action != ActionMerge || d.Tier != policy.T2 || !hasReason(d, "approved") {
		t.Errorf("human approval on head: %+v", d)
	}
	// A human author at T2 needs nobody else; at T1 the delay still applies.
	if d = Evaluate(p, change("alice", "auth/rbac/roles.yaml")); d.Tier != policy.T2 || d.Action != ActionMerge {
		t.Errorf("human T2: %s %s", d.Tier, d.Action)
	}
	if d = Evaluate(p, change("agent-frontier", "deploy/app.yaml")); d.Tier != policy.T1 || d.Action != ActionMergeDelayed {
		t.Errorf("frontier manifests: %s %s", d.Tier, d.Action)
	}
}

func TestKillSwitch(t *testing.T) {
	p := starter(t, "mode: enforce", "mode: humans_only")
	d := Evaluate(p, change("agent-frontier", "README.md"))
	if d.MergeEligible || d.Tier != policy.T2 || !hasReason(d, "humans_only") {
		t.Errorf("humans_only: %+v", d)
	}
	if d = Evaluate(p, change("alice", "README.md")); !d.MergeEligible {
		t.Errorf("humans still merge in humans_only mode: %+v", d)
	}
}

func TestGuardrailsLowerTheCeiling(t *testing.T) {
	p := starter(t)
	c := change("agent-mid", "internal/x/x.go", "internal/x/x_test.go", "docs/x.md")
	if d := Evaluate(p, c); d.Tier != policy.T0 || d.Guardrails != "solid" {
		t.Fatalf("with lint+tests+secrets: tier %s guardrails %q %+v", d.Tier, d.Guardrails, d.Reasons)
	}
	c.CI.Checks = c.CI.Checks[:1] // only tests ran
	d := Evaluate(p, c)
	if d.MergeEligible || d.Ceiling != policy.Propose || item(d, "guardrail:lint") == nil || item(d, "guardrail:lint").Run != "make lint" {
		t.Errorf("weak guardrails: %+v", d)
	}
	// Docs need no guardrails.
	c = change("agent-mid", "docs/x.md")
	c.CI.Checks = nil
	if d = Evaluate(p, c); d.Tier != policy.T0 {
		t.Errorf("docs with no checks: %s", d.Tier)
	}
}

func TestOtherFloors(t *testing.T) {
	p := starter(t)
	cases := map[string]func(c *facts.Change){
		"ci_self_modified": func(c *facts.Change) {
			c.Files = append(c.Files, facts.File{Path: ".github/workflows/ci.yml", Status: "modified"})
		},
		"incomplete":  func(c *facts.Change) { c.Incomplete = "diff truncated at 1000 files" },
		"draft":       func(c *facts.Change) { c.Draft = true },
		"target":      func(c *facts.Change) { c.DefaultBase = false; c.TargetBranch = "feature" },
		"blast_floor": func(c *facts.Change) { c.Files = append(c.Files, facts.File{Path: "CODEOWNERS", Status: "modified"}) },
		"review": func(c *facts.Change) {
			c.Review = &facts.Review{Author: "review-bot", SHA: sha, Blockers: 1}
		},
		"door:destructive-sql": func(c *facts.Change) {
			c.Files = append(c.Files, facts.File{Path: "cmd/tool/main.go", Status: "modified", Added: []string{`db.Exec("DROP TABLE users")`}})
		},
		"door:data-delete": func(c *facts.Change) {
			c.Files = append(c.Files, facts.File{Path: "data/customers.csv", Status: "deleted"})
		},
		"door:secrets": func(c *facts.Change) {
			c.Files = append(c.Files, facts.File{Path: "conf/new.txt", OldPath: "conf/secrets/old.txt", Status: "renamed"})
		},
	}
	for code, mut := range cases {
		c := change("agent-frontier", "README.md")
		mut(c)
		d := Evaluate(p, c)
		if d.RiskTier < policy.T2 || d.MergeEligible || !hasReason(d, code) {
			t.Errorf("%s: risk %s eligible %v reasons %+v", code, d.RiskTier, d.MergeEligible, d.Reasons)
		}
	}
	// A review by the author, or of an older commit, is not evidence either way.
	c := change("agent-frontier", "README.md")
	c.Review = &facts.Review{Author: "agent-frontier", SHA: sha, Blockers: 3}
	if d := Evaluate(p, c); hasReason(d, "review") {
		t.Errorf("self-review counted")
	}
}

func TestWeights(t *testing.T) {
	p := starter(t)
	base := Evaluate(p, change("alice", "internal/a/a.go", "internal/a/a_test.go", "docs/a.md")).Score
	c := change("alice", "internal/a/a.go", "internal/a/a_test.go", "docs/a.md", "internal/b/b.go", "internal/c/c.go")
	if got := Evaluate(p, c).Score; got != base+8 {
		t.Errorf("three modules: score %d, want %d", got, base+8)
	}
	c = change("alice", "internal/a/a.go", "internal/a/a_test.go", "docs/a.md", "go.mod")
	if d := Evaluate(p, c); !hasReason(d, "dependency") || d.Score != base+8 {
		t.Errorf("dependency: score %d reasons %+v", d.Score, d.Reasons)
	}
	c = change("alice", "internal/a/a.go", "internal/a/a_test.go", "docs/a.md")
	c.Files[0].Additions = 2000
	if d := Evaluate(p, c); d.Score != base+15 {
		t.Errorf("size: score %d", d.Score)
	}
	c = change("alice", "internal/a/a.go", "internal/a/a_test.go", "docs/a.md", "internal/a/b.go")
	c.Files[0].Status, c.Files[3].Status = "added", "added"
	if d := Evaluate(p, c); !hasReason(d, "novelty") || d.Score != base+6 {
		t.Errorf("novelty: score %d reasons %+v", d.Score, d.Reasons)
	}
	c = change("alice", "internal/a/a.go", "internal/a/a_test.go", "docs/a.md")
	c.Record = &facts.Record{Merged: 50, Reverted: 10}
	if d := Evaluate(p, c); d.Score != base+10 {
		t.Errorf("bad track record: score %d", d.Score)
	}
}

// Adding a file never lowers the risk tier unless the file is itself proof
// (a test, or a doc that a guidance rule asks for), and taking proof away never lowers it.
func TestMonotonic(t *testing.T) {
	p := starter(t)
	pool := []string{"README.md", "docs/a.md", "internal/a/a.go", "internal/b/b.go", "internal/a/a_test.go", "deploy/app.yaml",
		"main.tf", "db/migrations/1.sql", "go.mod", ".github/workflows/ci.yml", "auth/rbac/x.yaml", "conf/app.toml", "AGENTS.md",
		"scripts/backup.sh", "api/v1.proto", "CODEOWNERS"}
	proofy := func(path string) bool {
		k := p.KindOf(path)
		return k.Test || k.Inert || policy.MatchAny(p.Guidance.Rules[0].Docs, path)
	}
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 1500; i++ {
		var paths []string
		for _, f := range pool {
			if rng.Intn(4) == 0 {
				paths = append(paths, f)
			}
		}
		if len(paths) == 0 {
			continue // an empty change is "incomplete" (T2); any real file makes it readable
		}
		c := change("agent-frontier", paths...)
		for j := range c.Files {
			if rng.Intn(3) == 0 {
				c.Files[j].Status = "added"
			}
		}
		if rng.Intn(3) == 0 {
			c.Plan = &facts.Plan{Add: 1, Destroy: rng.Intn(2)}
		}
		before := Evaluate(p, c).RiskTier
		extra := pool[rng.Intn(len(pool))]
		if !proofy(extra) && !strings.Contains(strings.Join(paths, " "), extra) {
			c2 := change("agent-frontier", append(append([]string{}, paths...), extra)...)
			copy(c2.Files, c.Files)
			c2.Plan = c.Plan
			if after := Evaluate(p, c2).RiskTier; after < before {
				t.Fatalf("adding %s to %v lowered the tier from %s to %s", extra, paths, before, after)
			}
		}
		c.CI = facts.CI{}
		if after := Evaluate(p, c).RiskTier; after < before {
			t.Fatalf("removing CI from %v lowered the tier from %s to %s", paths, before, after)
		}
	}
}
