// Package review reads structured review evidence: a JSON document with a
// recommendation, findings by severity, a behavioural sweep and a test
// result, as written by review bots.
package review

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jfryman/hinge/internal/facts"
)

type doc struct {
	Recommendation *string `json:"recommendation"`
	Findings       []struct {
		Severity string `json:"severity"`
	} `json:"findings"`
	BehavioralSweep struct {
		SilentDropRisk string `json:"silentDropRisk"`
	} `json:"behavioralSweep"`
	Tests struct {
		Result string `json:"result"`
	} `json:"tests"`
	HeadSHA string `json:"headSha"`
}

// Parse reads review JSON. author is the account that produced it, as
// established by the caller (the forge comment's author, or the operator);
// sha is the commit it reviewed when the document does not say.
func Parse(b []byte, author, sha string) (*facts.Review, error) {
	var d doc
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, fmt.Errorf("review: %w", err)
	}
	if d.Recommendation == nil {
		return nil, fmt.Errorf("review: no recommendation field")
	}
	r := &facts.Review{Author: author, SHA: sha,
		Ready:          strings.HasPrefix(strings.ToUpper(*d.Recommendation), "READY"),
		SilentDropRisk: d.BehavioralSweep.SilentDropRisk, TestsResult: d.Tests.Result}
	if d.HeadSHA != "" {
		r.SHA = d.HeadSHA
	}
	for _, f := range d.Findings {
		switch strings.ToUpper(f.Severity) {
		case "BLOCKER":
			r.Blockers++
		case "IMPORTANT":
			r.Important++
		}
	}
	return r, nil
}
