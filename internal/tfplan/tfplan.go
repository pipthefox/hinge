// Package tfplan reads Terraform/OpenTofu plans: the JSON from
// `terraform show -json <planfile>`, or the text summary that plan
// automation posts as a comment.
package tfplan

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/jfryman/hinge/internal/facts"
)

type planJSON struct {
	FormatVersion   string `json:"format_version"`
	Errored         bool   `json:"errored"`
	ResourceChanges []struct {
		Address string `json:"address"`
		Change  struct {
			Actions   []string        `json:"actions"`
			Importing json.RawMessage `json:"importing"`
		} `json:"change"`
	} `json:"resource_changes"`
}

// ParseJSON summarises a plan in Terraform's JSON plan format.
func ParseJSON(b []byte) (*facts.Plan, error) {
	var pj planJSON
	if err := json.Unmarshal(b, &pj); err != nil {
		return nil, fmt.Errorf("tfplan: %w", err)
	}
	if pj.FormatVersion == "" {
		return nil, fmt.Errorf("tfplan: no format_version: not a `terraform show -json` plan")
	}
	p := &facts.Plan{Source: "json", Failed: pj.Errored}
	for _, rc := range pj.ResourceChanges {
		acts := strings.Join(rc.Change.Actions, ",")
		switch acts {
		case "create":
			p.Add++
		case "update":
			p.Change++
		case "delete":
			p.Destroy++
			p.Destroyed = append(p.Destroyed, rc.Address)
		case "delete,create", "create,delete":
			p.Replace++
			p.Destroyed = append(p.Destroyed, rc.Address)
		case "forget":
			p.Forget++
		case "no-op", "read", "":
		default:
			// An action this parser does not know is treated as the worst case.
			p.Destroy++
			p.Destroyed = append(p.Destroyed, rc.Address+" (unknown action "+acts+")")
		}
		if len(rc.Change.Importing) > 0 && string(rc.Change.Importing) != "null" {
			p.Import++
		}
	}
	return p, nil
}

var (
	reSummary  = regexp.MustCompile(`Plan: (?:(\d+) to import, )?(\d+) to add, (\d+) to change, (\d+) to destroy`)
	reNoChange = regexp.MustCompile(`(?m)^\W*(No changes\.|Your infrastructure matches the configuration)`)
	reReplace  = regexp.MustCompile(`(?m)^\s*(?:[#~+-]/?[+-]?\s+)?#?\s*(\S+) (?:must be replaced|is tainted, so must be replaced)`)
	reDestroy  = regexp.MustCompile(`(?m)^\s*#\s*(\S+) will be destroyed`)
	reError    = regexp.MustCompile(`(?m)^\W*(Plan Error|Plan Failed)`)
	rePlanErr  = regexp.MustCompile(`(?m)^\W*Error: `)
	reIsPlan   = regexp.MustCompile(`(?i)\bplan\b`)
	reIsApply  = regexp.MustCompile(`(?i)\bappl(y|ied)\b`)
)

// ParseText summarises plan output as posted in a comment. It adds up every
// "Plan: ..." line (one per project) and returns nil when the text holds no
// plan result at all.
func ParseText(s string) *facts.Plan {
	p := &facts.Plan{Source: "comment"}
	found := false
	for _, m := range reSummary.FindAllStringSubmatch(s, -1) {
		found = true
		n := func(i int) int { v, _ := strconv.Atoi(m[i]); return v }
		p.Import += n(1)
		p.Add += n(2)
		p.Change += n(3)
		p.Destroy += n(4)
	}
	for _, m := range reReplace.FindAllStringSubmatch(s, -1) {
		p.Replace++
		p.Destroyed = append(p.Destroyed, m[1])
	}
	for _, m := range reDestroy.FindAllStringSubmatch(s, -1) {
		p.Destroyed = append(p.Destroyed, m[1])
	}
	// A text summary counts a replace as one add and one destroy.
	if p.Replace > 0 && p.Destroy >= p.Replace {
		p.Destroy -= p.Replace
		p.Add -= min(p.Add, p.Replace)
	}
	// "Error:" alone also appears in apply output and chatter, so it only
	// counts in a comment that talks about a plan and shows no result.
	if reError.MatchString(s) || (!found && rePlanErr.MatchString(s) && reIsPlan.MatchString(s) && !reIsApply.MatchString(s)) {
		p.Failed, found = true, true
	}
	if !found && !reNoChange.MatchString(s) {
		return nil
	}
	return p
}
