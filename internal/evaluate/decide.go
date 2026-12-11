package evaluate

import (
	"fmt"
	"sort"
	"strings"

	"github.com/jfryman/hinge/internal/facts"
	"github.com/jfryman/hinge/internal/policy"
)

// Evaluate computes the decision for one change under one policy.
func Evaluate(p *policy.Policy, c *facts.Change) Decision {
	a := assess(p, c, assume{})
	d := Decision{
		RiskTier:   a.risk,
		Score:      a.score,
		Kinds:      a.kinds,
		HeadSHA:    c.HeadSHA,
		PolicyHash: p.Hash(),
		Reasons:    a.reasons,
		Checklist:  []Item{},
	}
	for _, h := range a.doors {
		d.Doors = append(d.Doors, h.door.ID)
	}
	if a.level >= 0 {
		d.Guardrails = p.Guardrails.Levels[a.level].Name
	}

	// Who wrote it, and how far the gate will go for them.
	id := p.IdentityFor(c.Author)
	d.Identity, d.Ceiling = "unknown ("+c.Author+")", p.DefaultCeiling
	human := false
	if id != nil {
		d.Identity, d.Ceiling, human = id.Name, id.Ceiling, id.Kind == policy.Human
		// The ceiling of a change is the lowest ceiling among the kinds it touches.
		lowest, by := policy.T3, ""
		for _, k := range a.kinds {
			kc, ok := id.Ceilings[k]
			if !ok {
				kc = id.Ceiling
			}
			if kc < lowest {
				lowest, by = kc, k
			}
		}
		if by != "" && lowest != id.Ceiling {
			d.Ceiling = lowest
			d.Reasons = append(d.Reasons, Reason{"ceiling_kind", "ceiling " + lowest.String(),
				fmt.Sprintf("%s's ceiling for %s files is %s", id.Name, by, lowest)})
		}
	} else {
		d.Reasons = append(d.Reasons, Reason{"identity_unknown", "ceiling " + d.Ceiling.String(),
			"author " + c.Author + " is not in the policy's identities"})
	}
	var railItems []Item
	if id != nil && !human && id.NeedsGuardrails != "" && a.code && d.Ceiling > policy.Propose {
		need := p.Guardrails.LevelIndex(id.NeedsGuardrails)
		if a.level < need {
			d.Ceiling = policy.Propose
			var missing []string
			for i := 0; i <= need; i++ {
				for _, cat := range p.Guardrails.Levels[i].Need {
					if !a.green[cat] && !contains(missing, cat) {
						missing = append(missing, cat)
					}
				}
			}
			sort.Strings(missing)
			d.Reasons = append(d.Reasons, Reason{"guardrails", "ceiling propose", fmt.Sprintf(
				"%s may only self-merge code where the repo's guardrails reach %q; no green check for: %s",
				id.Name, id.NeedsGuardrails, strings.Join(missing, ", "))})
			for _, cat := range missing {
				railItems = append(railItems, Item{ID: "guardrail:" + cat, Who: "repo", Run: p.Guardrails.Commands[cat],
					Text: "No green " + cat + " check ran on the head commit. Add one to the repo's CI, or make the existing one pass."})
			}
		}
	}
	if p.Mode == policy.ModeHumansOnly && !human {
		d.Ceiling = policy.Propose
		d.Reasons = append(d.Reasons, Reason{"humans_only", "ceiling propose", "the gate is in humans-only mode"})
	}

	// Tier and action.
	approver := approvedBy(p, c)
	over := a.risk > d.Ceiling
	d.Tier = a.risk
	if over && d.Tier < policy.T2 {
		d.Tier = policy.T2
		d.Reasons = append(d.Reasons, Reason{"ceiling", "floor T2", fmt.Sprintf(
			"risk tier is %s and %s's ceiling is %s, so a human decides", a.risk, d.Identity, d.Ceiling)})
	}
	switch {
	case d.Tier == policy.T3:
		d.Action = ActionHumanOnly
	case d.Tier == policy.T2 && over && approver == "":
		d.Action = ActionWaitHuman
	case d.Tier == policy.T1:
		d.Action = ActionMergeDelayed
	default:
		d.Action = ActionMerge
		if d.Tier == policy.T2 && approver != "" {
			d.Reasons = append(d.Reasons, Reason{"approved", "info", "approved by " + approver + " on this commit"})
		}
	}
	d.MergeEligible = d.Action == ActionMerge || d.Action == ActionMergeDelayed

	// Checklist. Every agent item is re-evaluated as if it alone were fixed.
	try := func(as assume) *policy.Tier {
		t := assess(p, c, as).risk
		if t < a.risk {
			return &t
		}
		return nil
	}
	all := assume{ci: true, tests: true, plan: true, guidance: true}
	d.ReachableTier = assess(p, c, all).risk
	helps := d.ReachableTier < a.risk
	add := func(it Item) { d.Checklist = append(d.Checklist, it) }

	if c.Incomplete != "" || len(c.Files) == 0 {
		add(Item{ID: "incomplete", Who: "agent", Text: "The forge did not return the whole diff. Split the change into smaller ones so every file can be read."})
	}
	if c.Draft {
		add(Item{ID: "draft", Who: "agent", Text: "Mark the change ready when it is finished."})
	}
	if a.ciBad != "" {
		add(Item{ID: "ci", Who: "agent", WouldBe: try(assume{ci: true}), Run: ciCommand(p),
			Text: a.ciBad + " for head " + short(c.HeadSHA) + ". Get a passing pipeline on this exact commit; a claim that tests pass is not read."})
	}
	if a.planMiss {
		add(Item{ID: "plan", Who: "agent", WouldBe: try(assume{plan: true}),
			Text: "No successful plan found for this commit. Run the plan through the repo's plan automation so the gate can read what it creates, changes and destroys."})
	}
	if a.code && !a.tested && p.Proof.TestsTouched.Credit > 0 && helps {
		add(Item{ID: "tests", Who: "agent", WouldBe: try(assume{tests: true}), Files: head(a.codeFile, 5),
			Run:  p.Guardrails.Commands["unit_tests"],
			Text: "Code changed and no test file changed. Add or update a test that exercises the changed code."})
	}
	if len(a.guidance) > 0 && helps {
		txt := "Guidance for " + strings.Join(a.guidance, ", ") + " was not updated in this change. Update it in the same change"
		if p.Guidance.ConfirmTrailer != "" {
			txt += ", or add a line \"" + p.Guidance.ConfirmTrailer + ": <why>\" to the description if it is still correct"
		}
		add(Item{ID: "guidance", Who: "agent", WouldBe: try(assume{guidance: true}), Text: txt + "."})
	}
	// Splits: files that pin the tier whatever else is in the change.
	split := func(id string, files []string, why string) {
		if len(files) == 0 || len(files) >= a.nfiles {
			return
		}
		drop := map[string]bool{}
		for _, f := range files {
			drop[f] = true
		}
		if w := try(assume{drop: drop}); w != nil {
			add(Item{ID: "split:" + id, Who: "agent", Files: head(files, 5), WouldBe: w,
				Text: why + " Move these files to their own change so the rest can be judged without them."})
		}
	}
	for _, h := range a.doors {
		split(h.door.ID, h.files, "These files match the one-way door \""+h.door.ID+"\" and need a human whatever else is in the change.")
	}
	split("blast", a.blastFl, "These files are in a blast-radius class that always needs a human.")
	split("ci", a.ciSelf, "These files define CI, so this change's own pipeline cannot vouch for it.")
	for _, cat := range a.depsMiss {
		add(Item{ID: "dependency:" + cat, Who: "repo", Run: p.Guardrails.Commands[cat],
			Text: "A dependency manifest changed and no green " + cat + " check ran on the head commit."})
	}
	d.Checklist = append(d.Checklist, railItems...)
	for _, h := range a.doors {
		txt := "One-way door \"" + h.door.ID + "\""
		if h.door.Why != "" {
			txt += ": " + strings.TrimSpace(h.door.Why)
		}
		if h.door.Proof != "" {
			txt += " Before approving, check: " + strings.TrimSpace(h.door.Proof)
		}
		add(Item{ID: "door:" + h.door.ID, Who: "human", Files: head(h.files, 5), Text: txt})
	}
	switch d.Action {
	case ActionWaitHuman:
		add(Item{ID: "approval", Who: "human", Text: "Approval on head " + short(c.HeadSHA) +
			" from an approver in the policy who is not the author. The gate merges after that."})
	case ActionHumanOnly:
		add(Item{ID: "t3", Who: "human", Text: "T3: a human reviews the plan, records a rollback rehearsal and merges. The gate never merges T3."})
	}
	return d
}

// approvedBy returns the first approver identity that approved this head
// commit and is not the author.
func approvedBy(p *policy.Policy, c *facts.Change) string {
	for _, ap := range c.Approvals {
		if ap.User == c.Author || (ap.SHA != "" && c.HeadSHA != "" && ap.SHA != c.HeadSHA) {
			continue
		}
		if id := p.IdentityFor(ap.User); id != nil && id.Approver {
			return id.Name
		}
	}
	return ""
}

func ciCommand(p *policy.Policy) string {
	var cmds []string
	for _, cat := range []string{"format", "lint", "types", "unit_tests"} {
		if c := p.Guardrails.Commands[cat]; c != "" {
			cmds = append(cmds, c)
		}
	}
	return strings.Join(cmds, " && ")
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}
