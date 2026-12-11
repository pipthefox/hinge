package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"sync"
	"time"

	"github.com/jfryman/hinge/internal/evaluate"
	"github.com/jfryman/hinge/internal/facts"
	"github.com/jfryman/hinge/internal/forge"
	"github.com/jfryman/hinge/internal/policy"
)

// FollowUp is a later change that looks like a fix or revert of this one.
type FollowUp struct {
	// Kind: "revert" (title says revert and names this change), "fix_ref"
	// (names this change and talks about a fix), or "fix_same_files" (a
	// fix-titled change touching the same files; weakest signal).
	Kind   string `json:"kind"`
	Number int    `json:"number"`
	Title  string `json:"title"`
	URL    string `json:"url"`
}

// BacktestRow is one line of backtest output.
type BacktestRow struct {
	Repo       string      `json:"repo"`
	Number     int         `json:"number"`
	URL        string      `json:"url"`
	Title      string      `json:"title"`
	Author     string      `json:"author"`
	MergedBy   string      `json:"merged_by"`
	MergerKind string      `json:"merger_kind"` // human | agent | bot | unknown, from the policy's identities
	MergedAt   time.Time   `json:"merged_at"`
	OpenHours  float64     `json:"open_hours"`
	Approvals  int         `json:"approvals"`
	Files      int         `json:"files"`
	CI         string      `json:"ci"`
	Tier       policy.Tier `json:"tier"`
	RiskTier   policy.Tier `json:"risk_tier"`
	Score      int         `json:"score"`
	Action     string      `json:"action"`
	Kinds      []string    `json:"kinds"`
	Doors      []string    `json:"doors,omitempty"`
	Floors     []string    `json:"floors,omitempty"` // reason codes that set a floor
	Reachable  policy.Tier `json:"reachable_tier"`
	FollowUps  []FollowUp  `json:"follow_ups,omitempty"`
	Error      string      `json:"error,omitempty"`

	paths []string
	text  string
}

var reFixTitle = regexp.MustCompile(`(?i)^\W*(fix|hotfix|revert|rollback|roll back)\b`)

// fixWords are the words that say a change repairs something.
const fixWords = `(?:fix\w*|broke\w*|regress\w*|revert\w*|crash\w*|hotfix\w*|roll(?:ed|s)? ?back|caused by|introduced (?:in|by))`

var reFixWords = regexp.MustCompile(`(?i)\b` + fixWords)
var reRevertTitle = regexp.MustCompile(`(?i)^\W*revert\b`)

func runBacktest(ctx context.Context, args []string, env Env) error {
	fs := flag.NewFlagSet("hinge backtest", flag.ContinueOnError)
	fs.SetOutput(env.Stderr)
	polPath := fs.String("policy", "", "policy file")
	forgeName := fs.String("forge", "", "gitlab or github (default: from the URL)")
	since := fs.Duration("since", 30*24*time.Hour, "evaluate changes merged within this long ago")
	window := fs.Duration("window", 7*24*time.Hour, "look for fixes and reverts this long after each merge")
	out := fs.String("out", "", "write one JSON line per change to this file (default: stdout)")
	workers := fs.Int("workers", 6, "parallel fetches")
	limit := fs.Int("limit", 0, "evaluate at most this many changes, newest first (0 = all)")
	if err := fs.Parse(args); err != nil {
		return usageError(err.Error())
	}
	if fs.NArg() != 1 {
		return usageError("backtest needs exactly one repository URL")
	}
	p, err := loadPolicy(*polPath, env)
	if err != nil {
		return err
	}
	ref, err := forge.ParseURL(fs.Arg(0), *forgeName)
	if err != nil {
		return err
	}
	ref.Number = 0
	cl, err := env.NewClient(ref, token(env, ref.Forge))
	if err != nil {
		return err
	}
	list, err := cl.ListMerged(ctx, ref, env.Now().Add(-*since))
	if err != nil {
		return err
	}
	if *limit > 0 && len(list) > *limit {
		list = list[len(list)-*limit:]
	}
	rows := make([]BacktestRow, len(list))
	opt := fetchOptions(p)
	var wg sync.WaitGroup
	jobs := make(chan int)
	for w := 0; w < max(1, *workers); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				s := list[i]
				r := ref
				r.Number = s.Number
				row := BacktestRow{Repo: ref.Repo, Number: s.Number, URL: s.URL, Title: s.Title, Author: s.Author,
					MergedBy: s.MergedBy, MergedAt: s.MergedAt, text: s.Title + "\n" + s.Description}
				c, err := cl.Fetch(ctx, r, opt)
				if err != nil {
					row.Error = err.Error()
					rows[i] = row
					continue
				}
				// Judge the change as it stood before a human approved it:
				// the question is what the gate would have asked for.
				approvals := c.Approvals
				c.Approvals = nil
				d := evaluate.Evaluate(p, c)
				fill(&row, p, c, d, len(approvals))
				rows[i] = row
			}
		}()
	}
	for i := range list {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	linkFollowUps(rows, ref.Forge, *window, p)

	var w io.Writer = env.Stdout
	if *out != "" {
		f, err := os.Create(*out)
		if err != nil {
			return err
		}
		defer f.Close()
		w = f
	}
	enc := json.NewEncoder(w)
	for _, r := range rows {
		if err := enc.Encode(r); err != nil {
			return err
		}
	}
	summarise(env.Stderr, rows)
	return nil
}

func fill(row *BacktestRow, p *policy.Policy, c *facts.Change, d evaluate.Decision, approvals int) {
	if c.Merged != nil {
		if c.Merged.By != "" {
			row.MergedBy = c.Merged.By
		}
		row.OpenHours = float64(int(c.Merged.At.Sub(c.CreatedAt).Hours()*10)) / 10
	}
	row.MergerKind = "unknown"
	if id := p.IdentityFor(row.MergedBy); id != nil {
		row.MergerKind = id.Kind
	}
	row.Approvals, row.Files, row.CI = approvals, len(c.Files), c.CI.Status
	row.Tier, row.RiskTier, row.Score, row.Action = d.Tier, d.RiskTier, d.Score, d.Action
	row.Kinds, row.Doors, row.Reachable = d.Kinds, d.Doors, d.ReachableTier
	for _, r := range d.Reasons {
		if len(r.Effect) > 5 && r.Effect[:5] == "floor" {
			row.Floors = append(row.Floors, r.Code)
		}
	}
	for _, f := range c.Files {
		if !p.KindOf(f.Path).Inert {
			row.paths = append(row.paths, f.Path)
		}
	}
}

// linkFollowUps marks changes that a later change reverted or fixed.
func linkFollowUps(rows []BacktestRow, forgeName string, window time.Duration, p *policy.Policy) {
	sigil := "!"
	if forgeName == forge.GitHub {
		sigil = "#"
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].MergedAt.Before(rows[j].MergedAt) })
	for j := range rows {
		b := &rows[j]
		fixTitle := reFixTitle.MatchString(b.Title)
		weak := -1
		for i := j - 1; i >= 0; i-- {
			a := &rows[i]
			if b.MergedAt.Sub(a.MergedAt) > window {
				break
			}
			ref := regexp.QuoteMeta(sigil) + fmt.Sprintf(`%d\b`, a.Number)
			names := regexp.MustCompile(ref).MatchString(b.text)
			// "fix" and the reference on one line, or a fix-worded title: a
			// changelog or a "step 2 of !N" note names a change without fixing it.
			near := names && (reFixWords.MatchString(b.Title) ||
				regexp.MustCompile(`(?i)\b`+fixWords+`[^\n]{0,80}`+ref+`|`+ref+`[^\n]{0,80}\b`+fixWords).MatchString(b.text))
			fu := FollowUp{Number: b.Number, Title: b.Title, URL: b.URL}
			switch {
			case reRevertTitle.MatchString(b.Title) && (names || (len(a.Title) > 8 && containsFold(b.Title, a.Title))):
				fu.Kind = "revert"
			case near && len(b.paths) > 0: // a docs-only change is not a fix
				fu.Kind = "fix_ref"
			case fixTitle && weak < 0 && shares(a.paths, b.paths):
				weak = i // only the most recent earlier change sharing a file
				continue
			default:
				continue
			}
			a.FollowUps = append(a.FollowUps, fu)
		}
		if weak >= 0 && !hasFollowUp(rows[weak].FollowUps, b.Number) {
			rows[weak].FollowUps = append(rows[weak].FollowUps, FollowUp{Kind: "fix_same_files", Number: b.Number, Title: b.Title, URL: b.URL})
		}
	}
}

func hasFollowUp(fus []FollowUp, n int) bool {
	for _, f := range fus {
		if f.Number == n {
			return true
		}
	}
	return false
}

func shares(a, b []string) bool {
	set := map[string]bool{}
	for _, x := range a {
		set[x] = true
	}
	for _, x := range b {
		if set[x] {
			return true
		}
	}
	return false
}

func containsFold(s, sub string) bool {
	return regexp.MustCompile(`(?i)` + regexp.QuoteMeta(sub)).MatchString(s)
}

func summarise(w io.Writer, rows []BacktestRow) {
	tiers := map[policy.Tier]int{}
	later := map[policy.Tier]int{}
	errs := 0
	for _, r := range rows {
		if r.Error != "" {
			errs++
			continue
		}
		tiers[r.Tier]++
		if len(r.FollowUps) > 0 {
			later[r.Tier]++
		}
	}
	fmt.Fprintf(w, "evaluated %d merged changes (%d could not be read)\n", len(rows)-errs, errs)
	for t := policy.T0; t <= policy.T3; t++ {
		fmt.Fprintf(w, "  %s: %4d   later fixed or reverted: %d\n", t, tiers[t], later[t])
	}
}
