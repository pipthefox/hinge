// Package policy loads and validates a hinge policy file: the reviewed YAML
// that holds path classes, one-way-door rules, weights, proof rules and
// per-identity ceilings.
package policy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"time"

	"gopkg.in/yaml.v3"
)

// Tier is a risk tier. Lower is safer.
type Tier int

// Tiers. Propose is only valid as a ceiling: the identity may open changes
// and the gate never merges them without a human.
const (
	Propose Tier = iota - 1
	T0
	T1
	T2
	T3
)

func (t Tier) String() string {
	if t == Propose {
		return "propose"
	}
	return fmt.Sprintf("T%d", int(t))
}

// MarshalText renders a tier as "T0".."T3" or "propose".
func (t Tier) MarshalText() ([]byte, error) { return []byte(t.String()), nil }

// UnmarshalText parses a tier, so decisions round-trip through JSON.
func (t *Tier) UnmarshalText(b []byte) error {
	v, err := ParseTier(string(b))
	if err != nil {
		return err
	}
	*t = v
	return nil
}

// ParseTier parses "T0".."T3" or "propose".
func ParseTier(s string) (Tier, error) {
	switch s {
	case "propose":
		return Propose, nil
	case "T0":
		return T0, nil
	case "T1":
		return T1, nil
	case "T2":
		return T2, nil
	case "T3":
		return T3, nil
	}
	return 0, fmt.Errorf("unknown tier %q (want T0, T1, T2, T3 or propose)", s)
}

// UnmarshalYAML parses a tier.
func (t *Tier) UnmarshalYAML(n *yaml.Node) error {
	v, err := ParseTier(n.Value)
	if err != nil {
		return fmt.Errorf("line %d: %w", n.Line, err)
	}
	*t = v
	return nil
}

// Modes.
const (
	ModeEnforce    = "enforce"
	ModeHumansOnly = "humans_only" // kill switch: the gate merges nothing by itself
)

// Policy is one policy file.
type Policy struct {
	Version        int          `yaml:"version"`
	Mode           string       `yaml:"mode"`
	Tiers          Tiers        `yaml:"tiers"`
	DefaultKind    string       `yaml:"default_kind"`
	Kinds          []Kind       `yaml:"kinds"`
	Doors          []Door       `yaml:"doors"`
	Blast          []Blast      `yaml:"blast"`
	Modules        Modules      `yaml:"modules"`
	Novelty        Novelty      `yaml:"novelty"`
	Size           []SizeStep   `yaml:"size"`
	Dependencies   Dependencies `yaml:"dependencies"`
	Proof          Proof        `yaml:"proof"`
	Guardrails     Guardrails   `yaml:"guardrails"`
	Guidance       Guidance     `yaml:"guidance"`
	TrackRecord    TrackRecord  `yaml:"track_record"`
	Identities     []Identity   `yaml:"identities"`
	DefaultCeiling Tier         `yaml:"default_ceiling"`

	hash string
}

// Tiers maps a score to T0/T1/T2 and sets the T1 objection window.
type Tiers struct {
	T0MaxScore int      `yaml:"t0_max_score"`
	T1MaxScore int      `yaml:"t1_max_score"`
	T1Delay    Duration `yaml:"t1_delay"`
}

// Duration is a time.Duration in YAML ("4h").
type Duration time.Duration

// UnmarshalYAML parses a Go duration string.
func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	v, err := time.ParseDuration(n.Value)
	if err != nil {
		return fmt.Errorf("line %d: %w", n.Line, err)
	}
	*d = Duration(v)
	return nil
}

// Kind classifies files by path. The first kind whose paths match wins.
type Kind struct {
	Name   string   `yaml:"name"`
	Weight int      `yaml:"weight"`
	Paths  []string `yaml:"paths"`
	// Code kinds want tests touched and repo guardrails.
	Code bool `yaml:"code"`
	// Test kinds count as "tests touched".
	Test bool `yaml:"test"`
	// NeedsPlan kinds want an infrastructure plan as proof.
	NeedsPlan bool `yaml:"needs_plan"`
	// IgnoreSize keeps this kind's lines out of the size score.
	IgnoreSize bool `yaml:"ignore_size"`
	// Inert kinds cannot change what runs (plain docs). Door and blast
	// rules skip them, so a note about backups is not a backup change.
	// Files that steer agents (agent instructions, skills) are not inert.
	Inert bool `yaml:"inert"`
}

// Door is a one-way-door rule. A match sets a tier floor that no proof,
// weight or track record can lower.
type Door struct {
	ID           string   `yaml:"id"`
	Class        string   `yaml:"class"`
	Floor        Tier     `yaml:"floor"`
	Paths        []string `yaml:"paths"`         // any change to these paths
	DeletedPaths []string `yaml:"deleted_paths"` // deleting a file under these paths
	Content      []string `yaml:"content"`       // regexps over added lines
	ContentPaths []string `yaml:"content_paths"` // limit content rules to these paths
	Plan         PlanRule `yaml:"plan"`
	Why          string   `yaml:"why"`
	Proof        string   `yaml:"proof"` // what a human should see before approving

	content []*regexp.Regexp
}

// PlanRule matches facts from an infrastructure plan.
type PlanRule struct {
	Destroy bool `yaml:"destroy"`
	Replace bool `yaml:"replace"`
}

// ContentRegexps returns the compiled content rules.
func (d *Door) ContentRegexps() []*regexp.Regexp { return d.content }

// Blast is a blast-radius class: paths whose breakage reaches far.
type Blast struct {
	Name   string   `yaml:"name"`
	Weight int      `yaml:"weight"`
	Floor  *Tier    `yaml:"floor"`
	Paths  []string `yaml:"paths"`
}

// Modules describes module boundaries and public contracts.
type Modules struct {
	Roots          []string `yaml:"roots"`
	CrossWeight    int      `yaml:"cross_weight"` // per module touched beyond the first
	MaxWeight      int      `yaml:"max_weight"`
	Contracts      []string `yaml:"contracts"`
	ContractWeight int      `yaml:"contract_weight"`
}

// Novelty adds weight when a change brings a new component: several new
// files under one root. New things break in ways a diff of old things
// does not, and nothing in the repo has run them yet.
type Novelty struct {
	Roots         []string `yaml:"roots"` // component = matched prefix, as in modules.roots
	MinAddedFiles int      `yaml:"min_added_files"`
	Weight        int      `yaml:"weight"`
}

// SizeStep adds weight once a change is larger than a threshold.
type SizeStep struct {
	OverLines int `yaml:"over_lines"`
	OverFiles int `yaml:"over_files"`
	Weight    int `yaml:"weight"`
}

// Dependencies describes dependency manifests.
type Dependencies struct {
	Paths  []string `yaml:"paths"`
	Weight int      `yaml:"weight"`
	// Guardrails names categories that must have run green when a manifest
	// is touched (for example advisories, licence).
	Guardrails []string `yaml:"guardrails"`
}

// Proof holds the proof rules.
type Proof struct {
	CI           CIProof     `yaml:"ci"`
	TestsTouched Credit      `yaml:"tests_touched"`
	Plan         PlanProof   `yaml:"plan"`
	Review       ReviewProof `yaml:"review"`
}

// CIProof says how CI counts.
type CIProof struct {
	Required bool `yaml:"required"`
	// SelfModifyPaths are the CI definitions. A change that edits them
	// cannot use its own green pipeline as proof.
	SelfModifyPaths []string `yaml:"self_modify_paths"`
	RequiredChecks  []string `yaml:"required_checks"`
}

// Credit lowers the score when a proof is present.
type Credit struct {
	Credit int `yaml:"credit"`
}

// PlanProof says how an infrastructure plan counts.
type PlanProof struct {
	Credit         int      `yaml:"credit"`          // plan present, nothing destroyed or replaced
	CommentAuthors []string `yaml:"comment_authors"` // accounts whose plan comments are trusted
}

// ReviewProof says how structured review evidence counts.
type ReviewProof struct {
	Credit         int      `yaml:"credit"`
	TrustedAuthors []string `yaml:"trusted_authors"`
}

// Guardrails scores which repo-defined checks ran green on the head commit.
type Guardrails struct {
	Categories map[string][]string `yaml:"categories"` // category -> check-name regexps
	Levels     []GuardrailLevel    `yaml:"levels"`     // weakest first
	Commands   map[string]string   `yaml:"commands"`   // category -> local command

	categories map[string][]*regexp.Regexp
}

// GuardrailLevel is reached when every needed category ran green.
type GuardrailLevel struct {
	Name string   `yaml:"name"`
	Need []string `yaml:"need"`
}

// CategoryRegexps returns the compiled check-name rules per category.
func (g *Guardrails) CategoryRegexps() map[string][]*regexp.Regexp { return g.categories }

// LevelIndex returns the position of a level name, or -1.
func (g *Guardrails) LevelIndex(name string) int {
	for i, l := range g.Levels {
		if l.Name == name {
			return i
		}
	}
	return -1
}

// Guidance says which docs travel with which code areas.
type Guidance struct {
	Weight         int            `yaml:"weight"`
	ConfirmTrailer string         `yaml:"confirm_trailer"`
	Rules          []GuidanceRule `yaml:"rules"`
}

// GuidanceRule ties an area to its guidance files.
type GuidanceRule struct {
	Name string   `yaml:"name"`
	Area []string `yaml:"area"`
	Docs []string `yaml:"docs"`
}

// TrackRecord is a small adjustment from an identity's history.
type TrackRecord struct {
	MinMerged         int     `yaml:"min_merged"`
	GoodMaxRevertRate float64 `yaml:"good_max_revert_rate"`
	GoodCredit        int     `yaml:"good_credit"`
	BadMinRevertRate  float64 `yaml:"bad_min_revert_rate"`
	BadWeight         int     `yaml:"bad_weight"`
}

// Identity kinds.
const (
	Human = "human"
	Agent = "agent"
	Bot   = "bot"
)

// Identity maps forge accounts to a ceiling: the highest tier the gate will
// merge for this identity without a human approval.
type Identity struct {
	Name       string          `yaml:"name"`
	Kind       string          `yaml:"kind"`
	ModelClass string          `yaml:"model_class"`
	Users      []string        `yaml:"users"`
	Ceiling    Tier            `yaml:"ceiling"`
	Ceilings   map[string]Tier `yaml:"ceilings"` // per kind name, overrides Ceiling
	// NeedsGuardrails is the guardrail level the repo must reach before the
	// gate merges this identity's code changes by itself.
	NeedsGuardrails string `yaml:"needs_guardrails"`
	// Approver identities' approvals count for T2.
	Approver bool `yaml:"approver"`
}

// Hash is the sha256 of the policy file bytes, recorded in every decision.
func (p *Policy) Hash() string { return p.hash }

// LoadFile reads and validates a policy file.
func LoadFile(name string) (*Policy, error) {
	b, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	return Load(b)
}

// Load parses and validates policy YAML. Unknown keys are errors, so a typo
// can never silently drop a rule.
func Load(b []byte) (*Policy, error) {
	var p Policy
	p.DefaultCeiling = Propose
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&p); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("policy: %w", err)
	}
	sum := sha256.Sum256(b)
	p.hash = hex.EncodeToString(sum[:])
	if err := p.validate(); err != nil {
		return nil, fmt.Errorf("policy: %w", err)
	}
	return &p, nil
}

func (p *Policy) validate() error {
	var errs []error
	bad := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	if p.Version != 1 {
		bad("version must be 1")
	}
	if p.Mode == "" {
		p.Mode = ModeEnforce
	}
	if p.Mode != ModeEnforce && p.Mode != ModeHumansOnly {
		bad("mode must be %q or %q", ModeEnforce, ModeHumansOnly)
	}
	if p.Tiers.T1MaxScore < p.Tiers.T0MaxScore {
		bad("tiers.t1_max_score must be >= tiers.t0_max_score")
	}
	if p.DefaultCeiling > T2 {
		bad("default_ceiling must be propose, T0, T1 or T2")
	}
	kinds := map[string]bool{}
	for _, k := range p.Kinds {
		if k.Name == "" || kinds[k.Name] {
			bad("kinds: name %q is empty or repeated", k.Name)
		}
		if k.Weight < 0 {
			bad("kinds.%s: weight must be >= 0", k.Name)
		}
		kinds[k.Name] = true
	}
	if !kinds[p.DefaultKind] {
		bad("default_kind %q is not one of kinds", p.DefaultKind)
	}
	ids := map[string]bool{}
	for i := range p.Doors {
		d := &p.Doors[i]
		if d.ID == "" || ids[d.ID] {
			bad("doors: id %q is empty or repeated", d.ID)
		}
		ids[d.ID] = true
		if d.Floor < T2 {
			bad("doors.%s: floor must be T2 or T3 (a one-way door always needs a human)", d.ID)
		}
		if len(d.Paths)+len(d.DeletedPaths)+len(d.Content) == 0 && !d.Plan.Destroy && !d.Plan.Replace {
			bad("doors.%s: needs paths, deleted_paths, content or plan", d.ID)
		}
		d.content = d.content[:0]
		for _, c := range d.Content {
			re, err := regexp.Compile(c)
			if err != nil {
				bad("doors.%s: content %q: %v", d.ID, c, err)
				continue
			}
			d.content = append(d.content, re)
		}
	}
	for _, b := range p.Blast {
		if b.Name == "" || b.Weight < 0 {
			bad("blast: needs a name and weight >= 0")
		}
		if b.Floor != nil && (*b.Floor < T0 || *b.Floor > T3) {
			bad("blast.%s: floor must be T0..T3", b.Name)
		}
	}
	for _, s := range p.Size {
		if s.Weight < 0 || (s.OverLines == 0 && s.OverFiles == 0) {
			bad("size: each step needs over_lines or over_files and weight >= 0")
		}
	}
	if p.Novelty.Weight < 0 || p.Novelty.MinAddedFiles < 0 || (p.Novelty.Weight > 0 && len(p.Novelty.Roots) == 0) {
		bad("novelty: needs roots, and weight and min_added_files >= 0")
	}
	if p.Modules.CrossWeight < 0 || p.Modules.ContractWeight < 0 || p.Dependencies.Weight < 0 || p.Guidance.Weight < 0 {
		bad("weights must be >= 0")
	}
	if p.Proof.TestsTouched.Credit < 0 || p.Proof.Plan.Credit < 0 || p.Proof.Review.Credit < 0 || p.TrackRecord.GoodCredit < 0 || p.TrackRecord.BadWeight < 0 {
		bad("credits must be >= 0")
	}
	p.Guardrails.categories = map[string][]*regexp.Regexp{}
	for cat, res := range p.Guardrails.Categories {
		for _, c := range res {
			re, err := regexp.Compile(c)
			if err != nil {
				bad("guardrails.categories.%s: %q: %v", cat, c, err)
				continue
			}
			p.Guardrails.categories[cat] = append(p.Guardrails.categories[cat], re)
		}
	}
	needCat := func(where, cat string) {
		if _, ok := p.Guardrails.Categories[cat]; !ok {
			bad("%s: guardrail category %q is not defined", where, cat)
		}
	}
	for _, l := range p.Guardrails.Levels {
		for _, c := range l.Need {
			needCat("guardrails.levels."+l.Name, c)
		}
	}
	for _, c := range p.Dependencies.Guardrails {
		needCat("dependencies.guardrails", c)
	}
	for cat := range p.Guardrails.Commands {
		needCat("guardrails.commands", cat)
	}
	names := map[string]bool{}
	users := map[string]string{}
	for _, id := range p.Identities {
		if id.Name == "" || names[id.Name] {
			bad("identities: name %q is empty or repeated", id.Name)
		}
		names[id.Name] = true
		switch id.Kind {
		case Human, Agent, Bot:
		default:
			bad("identities.%s: kind must be human, agent or bot", id.Name)
		}
		if id.Ceiling > T2 {
			bad("identities.%s: ceiling must be propose, T0, T1 or T2 (T3 always needs its own proof)", id.Name)
		}
		if id.Kind != Human && id.Ceiling > T1 {
			bad("identities.%s: only humans may have ceiling T2", id.Name)
		}
		if id.Approver && id.Kind != Human {
			bad("identities.%s: only humans can be approvers", id.Name)
		}
		for k, c := range id.Ceilings {
			if !kinds[k] {
				bad("identities.%s.ceilings: unknown kind %q", id.Name, k)
			}
			if c > T2 || (id.Kind != Human && c > T1) {
				bad("identities.%s.ceilings.%s: too high", id.Name, k)
			}
		}
		if id.NeedsGuardrails != "" && p.Guardrails.LevelIndex(id.NeedsGuardrails) < 0 {
			bad("identities.%s: needs_guardrails %q is not a guardrail level", id.Name, id.NeedsGuardrails)
		}
		for _, u := range id.Users {
			if prev, ok := users[u]; ok {
				bad("identities: user %q is in both %s and %s", u, prev, id.Name)
			}
			users[u] = id.Name
		}
	}
	return errors.Join(errs...)
}

// IdentityFor returns the identity a forge user maps to, or nil.
func (p *Policy) IdentityFor(user string) *Identity {
	for i := range p.Identities {
		for _, u := range p.Identities[i].Users {
			if u == user {
				return &p.Identities[i]
			}
		}
	}
	return nil
}

// KindOf returns the kind of a path.
func (p *Policy) KindOf(name string) *Kind {
	var def *Kind
	for i := range p.Kinds {
		k := &p.Kinds[i]
		if MatchAny(k.Paths, name) {
			return k
		}
		if k.Name == p.DefaultKind {
			def = k
		}
	}
	return def
}
