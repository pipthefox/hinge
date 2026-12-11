// Package evaluate turns facts about a change plus a policy into a decision.
// It is pure: no I/O, no clock other than the one passed in, no globals. The
// same facts and policy always give the same decision.
package evaluate

import (
	"fmt"
	"sort"
	"strings"

	"github.com/jfryman/hinge/internal/facts"
	"github.com/jfryman/hinge/internal/policy"
)

// Actions.
const (
	ActionMerge        = "merge"             // the gate may merge now
	ActionMergeDelayed = "merge_after_delay" // the gate may merge after the objection window
	ActionWaitHuman    = "wait_for_human"    // a human approver must approve this head commit
	ActionHumanOnly    = "human_only"        // the gate never merges this; a human does
)

// Reason is one line of the explanation, in evaluation order.
type Reason struct {
	Code   string `json:"code"`
	Effect string `json:"effect"` // "+15", "-8", "floor T2", "ceiling propose", "info"
	Text   string `json:"text"`
}

// Item is one entry of the missing-proof checklist.
type Item struct {
	ID   string `json:"id"`
	Who  string `json:"who"` // agent | human | repo
	Text string `json:"text"`
	// Run is a command the author can run locally to check the item.
	Run   string   `json:"run,omitempty"`
	Files []string `json:"files,omitempty"`
	// WouldBe is the risk tier if only this item were fixed.
	WouldBe *policy.Tier `json:"would_be,omitempty"`
}

// Decision is the gate's answer for one head commit.
type Decision struct {
	Tier          policy.Tier `json:"tier"`      // what governs: risk tier raised by the ceiling
	RiskTier      policy.Tier `json:"risk_tier"` // the change itself, whoever wrote it
	Score         int         `json:"score"`
	Action        string      `json:"action"`
	MergeEligible bool        `json:"merge_eligible"` // the gate may merge without a new human step
	// ReachableTier is the risk tier once every agent item is done.
	ReachableTier policy.Tier `json:"reachable_tier"`
	Identity      string      `json:"identity"`
	Ceiling       policy.Tier `json:"ceiling"`
	Guardrails    string      `json:"guardrails,omitempty"` // repo guardrail level reached
	Kinds         []string    `json:"kinds"`
	Doors         []string    `json:"doors,omitempty"`
	HeadSHA       string      `json:"head_sha"`
	PolicyHash    string      `json:"policy_hash"`
	Reasons       []Reason    `json:"reasons"`
	Checklist     []Item      `json:"checklist"`
}

// assume grants proofs or drops files for counterfactual runs.
type assume struct {
	ci, tests, plan, guidance bool
	drop                      map[string]bool
}

type doorHit struct {
	door  *policy.Door
	files []string
	plan  bool
}

type analysis struct {
	score    int
	risk     policy.Tier
	reasons  []Reason
	kinds    []string
	code     bool
	codeFile []string
	tested   bool
	doors    []doorHit
	blastFl  []string // files under a blast class with a floor
	ciSelf   []string
	ciBad    string // "", or why CI does not count
	planMiss bool
	guidance []string // rule names missed
	green    map[string]bool
	level    int
	depsMiss []string
	nfiles   int
}

func (a *analysis) add(code string, w int, text string) {
	if w == 0 {
		return
	}
	a.score += w
	a.reasons = append(a.reasons, Reason{code, fmt.Sprintf("%+d", w), text})
}

func (a *analysis) floor(code string, t policy.Tier, text string) {
	if t > a.risk {
		a.risk = t
	}
	a.reasons = append(a.reasons, Reason{code, "floor " + t.String(), text})
}

func assess(p *policy.Policy, c *facts.Change, as assume) *analysis {
	a := &analysis{green: map[string]bool{}, level: -1}
	var files []facts.File
	for _, f := range c.Files {
		if !as.drop[f.Path] {
			files = append(files, f)
		}
	}
	a.nfiles = len(files)

	// Kinds: the heaviest kind among the files sets the base score.
	var top *policy.Kind
	seen := map[string]bool{}
	needsPlan := false
	lines := 0
	kindOf := func(f facts.File) *policy.Kind {
		k := p.KindOf(f.Path)
		if f.OldPath != "" && f.OldPath != f.Path {
			if o := p.KindOf(f.OldPath); o.Weight > k.Weight {
				k = o
			}
		}
		return k
	}
	var live []facts.File // files that door and blast rules look at
	for _, f := range files {
		k := kindOf(f)
		if !k.Inert {
			live = append(live, f)
		}
		if !seen[k.Name] {
			seen[k.Name] = true
			a.kinds = append(a.kinds, k.Name)
		}
		if top == nil || k.Weight > top.Weight {
			top = k
		}
		if k.Code {
			a.code = true
			a.codeFile = append(a.codeFile, f.Path)
		}
		a.tested = a.tested || k.Test
		needsPlan = needsPlan || k.NeedsPlan
		if !k.IgnoreSize {
			lines += f.Additions + f.Deletions
		}
	}
	sort.Strings(a.kinds)
	if top != nil {
		a.score = top.Weight
		a.reasons = append(a.reasons, Reason{"kind", fmt.Sprintf("%+d", top.Weight),
			fmt.Sprintf("heaviest kind of file changed is %s (kinds: %s)", top.Name, strings.Join(a.kinds, ", "))})
	}

	// Blast radius: the heaviest class counts; a class may also set a floor.
	var blast *policy.Blast
	var blastFloor *policy.Blast
	for i := range p.Blast {
		b := &p.Blast[i]
		var hit []string
		for _, f := range live {
			if policy.MatchAny(b.Paths, f.Path) || (f.OldPath != "" && policy.MatchAny(b.Paths, f.OldPath)) {
				hit = append(hit, f.Path)
			}
		}
		if len(hit) == 0 {
			continue
		}
		if blast == nil || b.Weight > blast.Weight {
			blast = b
		}
		if b.Floor != nil {
			a.blastFl = append(a.blastFl, hit...)
			if blastFloor == nil || *b.Floor > *blastFloor.Floor {
				blastFloor = b
			}
		}
	}
	if blast != nil {
		a.add("blast", blast.Weight, "touches blast-radius class "+blast.Name)
	}

	// Module boundaries and public contracts.
	mods := map[string]bool{}
	contract := ""
	for _, f := range files {
		if m := policy.ModuleOf(p.Modules.Roots, f.Path); m != "" {
			mods[m] = true
		}
		if contract == "" && policy.MatchAny(p.Modules.Contracts, f.Path) {
			contract = f.Path
		}
	}
	if n := len(mods); n > 1 {
		w := p.Modules.CrossWeight * (n - 1)
		if p.Modules.MaxWeight > 0 && w > p.Modules.MaxWeight {
			w = p.Modules.MaxWeight
		}
		a.add("modules", w, fmt.Sprintf("crosses %d module boundaries", n))
	}
	if contract != "" {
		a.add("contract", p.Modules.ContractWeight, "changes a public contract ("+contract+")")
	}

	// Novelty: several new files under one component root.
	if p.Novelty.Weight > 0 {
		added := map[string]int{}
		for _, f := range live {
			if f.Status == "added" {
				if m := policy.ModuleOf(p.Novelty.Roots, f.Path); m != "" {
					added[m]++
				}
			}
		}
		var fresh []string
		for m, n := range added {
			if n >= max(1, p.Novelty.MinAddedFiles) {
				fresh = append(fresh, m)
			}
		}
		if len(fresh) > 0 {
			sort.Strings(fresh)
			a.add("novelty", p.Novelty.Weight, "new component or several new files in: "+strings.Join(head(fresh, 3), ", "))
		}
	}

	// Size.
	sw, sdesc := 0, ""
	for _, s := range p.Size {
		if (s.OverLines > 0 && lines > s.OverLines) || (s.OverFiles > 0 && len(files) > s.OverFiles) {
			if s.Weight > sw {
				sw, sdesc = s.Weight, fmt.Sprintf("%d lines in %d files", lines, len(files))
			}
		}
	}
	a.add("size", sw, "large change: "+sdesc)

	// Dependencies.
	deps := ""
	for _, f := range files {
		if f.Additions > 0 && policy.MatchAny(p.Dependencies.Paths, f.Path) {
			deps = f.Path
			break
		}
	}
	if deps != "" {
		a.add("dependency", p.Dependencies.Weight, "changes a dependency manifest ("+deps+")")
	}

	// Guidance travels with the code it describes.
	if !as.guidance {
		var missed []string
		for _, r := range p.Guidance.Rules {
			area, docs := false, false
			for _, f := range files {
				area = area || policy.MatchAny(r.Area, f.Path)
				docs = docs || policy.MatchAny(r.Docs, f.Path)
			}
			if area && !docs {
				missed = append(missed, r.Name)
			}
		}
		switch {
		case len(missed) == 0:
		case hasTrailer(c.Description, p.Guidance.ConfirmTrailer):
			// The one author claim hinge reads; it is worth a few points and shown.
			a.reasons = append(a.reasons, Reason{"guidance_confirmed", "info",
				"the author states guidance is unchanged for: " + strings.Join(missed, ", ") + " (a claim, not a fact)"})
		default:
			a.guidance = missed
			a.add("guidance", p.Guidance.Weight, "guidance not updated for: "+strings.Join(missed, ", "))
		}
	}

	// Track record: a small nudge, never a floor or a pass.
	if r, tr := c.Record, p.TrackRecord; r != nil && tr.MinMerged > 0 && r.Merged >= tr.MinMerged {
		rate := float64(r.Reverted) / float64(r.Merged)
		switch {
		case tr.BadWeight > 0 && rate >= tr.BadMinRevertRate:
			a.add("track_record", tr.BadWeight, fmt.Sprintf("author's revert rate is %.0f%% over %d merges", rate*100, r.Merged))
		case rate <= tr.GoodMaxRevertRate:
			a.add("track_record", -tr.GoodCredit, fmt.Sprintf("author's revert rate is %.0f%% over %d merges", rate*100, r.Merged))
		}
	}

	// Proof credits.
	if a.code && (a.tested || as.tests) {
		a.tested = true
		a.add("tests_touched", -p.Proof.TestsTouched.Credit, "tests changed along with the code")
	}
	planOK := c.Plan != nil && !c.Plan.Failed
	if needsPlan && (planOK || as.plan) {
		if !planOK || c.Plan.Destroy+c.Plan.Replace == 0 {
			a.add("plan", -p.Proof.Plan.Credit, "plan present with nothing destroyed or replaced")
		}
	}
	rev := trustedReview(p, c)
	if rev != nil && rev.Ready && rev.Blockers == 0 && rev.SilentDropRisk != "present" && rev.TestsResult != "fail" {
		a.add("review", -p.Proof.Review.Credit, "trusted review of this commit recommends it")
	}
	if a.score < 0 {
		a.score = 0
	}
	switch {
	case a.score <= p.Tiers.T0MaxScore:
		a.risk = policy.T0
	case a.score <= p.Tiers.T1MaxScore:
		a.risk = policy.T1
	default:
		a.risk = policy.T2
	}
	a.reasons = append(a.reasons, Reason{"score", "info", fmt.Sprintf("score %d gives %s (T0 up to %d, T1 up to %d)",
		a.score, a.risk, p.Tiers.T0MaxScore, p.Tiers.T1MaxScore)})

	// Floors. Nothing above can lower these.
	for i := range p.Doors {
		d := &p.Doors[i]
		var hit []string
		for _, f := range live {
			if doorMatchesFile(d, f) {
				hit = append(hit, f.Path)
			}
		}
		byPlan := c.Plan != nil && ((d.Plan.Destroy && c.Plan.Destroy > 0) || (d.Plan.Replace && c.Plan.Replace > 0))
		if len(hit) == 0 && !byPlan {
			continue
		}
		a.doors = append(a.doors, doorHit{d, hit, byPlan})
		what := strings.Join(head(hit, 3), ", ")
		if byPlan {
			what = strings.TrimPrefix(what+fmt.Sprintf(", plan destroys %d and replaces %d", c.Plan.Destroy, c.Plan.Replace), ", ")
		}
		a.floor("door:"+d.ID, d.Floor, fmt.Sprintf("one-way door (%s): %s", d.Class, what))
	}
	if blastFloor != nil {
		a.floor("blast_floor", *blastFloor.Floor, "blast-radius class "+blastFloor.Name+" always needs this tier")
	}
	if c.Incomplete != "" {
		a.floor("incomplete", policy.T2, "facts are incomplete: "+c.Incomplete)
	} else if len(c.Files) == 0 {
		a.floor("incomplete", policy.T2, "facts are incomplete: the forge returned no changed files")
	}
	if c.Draft {
		a.floor("draft", policy.T2, "the change is marked draft")
	}
	if !c.DefaultBase {
		a.floor("target", policy.T2, "target branch "+c.TargetBranch+" is not the default branch")
	}
	for _, f := range files {
		if policy.MatchAny(p.Proof.CI.SelfModifyPaths, f.Path) {
			a.ciSelf = append(a.ciSelf, f.Path)
		}
	}
	if len(a.ciSelf) > 0 {
		a.floor("ci_self_modified", policy.T2, "the change edits the CI definition, so its own green pipeline is not proof")
	}
	a.green = greenCategories(p, c)
	a.level = guardrailLevel(p, a.green)
	if p.Proof.CI.Required && !as.ci {
		switch {
		case c.CI.Status != facts.CISuccess:
			a.ciBad = "CI is " + orMissing(c.CI.Status)
		case c.CI.SHA != "" && c.HeadSHA != "" && c.CI.SHA != c.HeadSHA:
			a.ciBad = "the green pipeline is for an older commit"
		default:
			for _, want := range p.Proof.CI.RequiredChecks {
				if !checkGreen(c, want) {
					a.ciBad = "required check " + want + " did not pass"
					break
				}
			}
		}
		if a.ciBad != "" {
			a.floor("ci", policy.T2, a.ciBad+" for head "+short(c.HeadSHA))
		}
	}
	if needsPlan && !planOK && !as.plan {
		a.planMiss = true
		why := "no plan found for an infrastructure change"
		if c.Plan != nil && c.Plan.Failed {
			why = "the plan failed"
		}
		a.floor("plan", policy.T2, why)
	}
	if rev != nil && (rev.Blockers > 0 || rev.SilentDropRisk == "present" || rev.TestsResult == "fail") {
		a.floor("review", policy.T2, fmt.Sprintf("trusted review has %d blocker(s), silent-drop risk %q, tests %q",
			rev.Blockers, rev.SilentDropRisk, rev.TestsResult))
	}
	if deps != "" {
		for _, cat := range p.Dependencies.Guardrails {
			if !a.green[cat] {
				a.depsMiss = append(a.depsMiss, cat)
			}
		}
		if len(a.depsMiss) > 0 {
			a.floor("dependency_unchecked", policy.T2, "dependency change without a green check for: "+strings.Join(a.depsMiss, ", "))
		}
	}
	return a
}

func doorMatchesFile(d *policy.Door, f facts.File) bool {
	if policy.MatchAny(d.Paths, f.Path) || (f.OldPath != "" && policy.MatchAny(d.Paths, f.OldPath)) {
		return true
	}
	if f.Status == "deleted" && policy.MatchAny(d.DeletedPaths, f.Path) {
		return true
	}
	if f.Status == "renamed" && f.OldPath != "" && policy.MatchAny(d.DeletedPaths, f.OldPath) && !policy.MatchAny(d.DeletedPaths, f.Path) {
		return true
	}
	if len(d.ContentRegexps()) == 0 || (len(d.ContentPaths) > 0 && !policy.MatchAny(d.ContentPaths, f.Path)) {
		return false
	}
	for _, line := range f.Added {
		for _, re := range d.ContentRegexps() {
			if re.MatchString(line) {
				return true
			}
		}
	}
	return false
}

func trustedReview(p *policy.Policy, c *facts.Change) *facts.Review {
	r := c.Review
	if r == nil {
		return nil
	}
	if r.SHA != "" && c.HeadSHA != "" && r.SHA != c.HeadSHA {
		return nil // a review of an older commit says nothing about this one
	}
	for _, u := range p.Proof.Review.TrustedAuthors {
		if u == r.Author && r.Author != c.Author {
			return r
		}
	}
	return nil
}

func greenCategories(p *policy.Policy, c *facts.Change) map[string]bool {
	green := map[string]bool{}
	if c.CI.SHA != "" && c.HeadSHA != "" && c.CI.SHA != c.HeadSHA {
		return green
	}
	for cat, res := range p.Guardrails.CategoryRegexps() {
		for _, ch := range c.CI.Checks {
			if ch.Status != facts.CISuccess {
				continue
			}
			for _, re := range res {
				if re.MatchString(ch.Name) {
					green[cat] = true
				}
			}
		}
	}
	return green
}

func guardrailLevel(p *policy.Policy, green map[string]bool) int {
	level := -1
	for i, l := range p.Guardrails.Levels {
		ok := true
		for _, cat := range l.Need {
			ok = ok && green[cat]
		}
		if ok {
			level = i
		}
	}
	return level
}

func checkGreen(c *facts.Change, name string) bool {
	for _, ch := range c.CI.Checks {
		if ch.Name == name && ch.Status == facts.CISuccess {
			return true
		}
	}
	return false
}

func hasTrailer(desc, trailer string) bool {
	if trailer == "" {
		return false
	}
	for _, l := range strings.Split(desc, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), trailer+":") {
			return true
		}
	}
	return false
}

func orMissing(s string) string {
	if s == "" {
		return facts.CIMissing
	}
	return s
}

func short(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}

func head(s []string, n int) []string {
	if len(s) <= n {
		return s
	}
	return append(append([]string{}, s[:n]...), fmt.Sprintf("and %d more", len(s)-n))
}
