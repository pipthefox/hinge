package policy

import (
	"os"
	"strings"
	"testing"
)

func TestStarterPolicyLoads(t *testing.T) {
	p, err := LoadFile("../../examples/starter/policy.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Hash()) != 64 {
		t.Fatalf("hash = %q", p.Hash())
	}
	if got := p.KindOf("README.md").Name; got != "docs" {
		t.Errorf("README.md kind = %s", got)
	}
	if got := p.KindOf("some/unknown.bin").Name; got != "code" {
		t.Errorf("unknown path kind = %s, want the default kind", got)
	}
	if id := p.IdentityFor("agent-small"); id == nil || id.Ceiling != Propose {
		t.Errorf("agent-small = %+v", id)
	}
}

func TestLoadRejects(t *testing.T) {
	b, err := os.ReadFile("../../examples/starter/policy.yaml")
	if err != nil {
		t.Fatal(err)
	}
	base := string(b)
	cases := map[string][2]string{
		"unknown key":            {"mode: enforce", "mode: enforce\nmodee: x"},
		"door floor below T2":    {"floor: T3\n    paths: [\"**/migrations/**\"", "floor: T1\n    paths: [\"**/migrations/**\""},
		"agent with T2 ceiling":  {"model_class: frontier\n    ceiling: T1", "model_class: frontier\n    ceiling: T2"},
		"bad regexp":             {`'prevent_destroy\s*=\s*false'`, `'prevent_destroy(\s*=\s*false'`},
		"unknown guardrail need": {"need: [unit_tests]}", "need: [nope]}"},
		"unknown mode":           {"mode: enforce", "mode: yolo"},
		"unknown default kind":   {"default_kind: code", "default_kind: nope"},
	}
	for name, c := range cases {
		if !strings.Contains(base, c[0]) {
			t.Fatalf("%s: starter policy no longer contains %q", name, c[0])
		}
		if _, err := Load([]byte(strings.Replace(base, c[0], c[1], 1))); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestMatch(t *testing.T) {
	cases := []struct {
		pat, name string
		want      bool
	}{
		{"*.md", "README.md", true},
		{"*.md", "a/b/README.md", true},
		{"docs/**", "docs/a/b.txt", true},
		{"docs/**", "src/docs/a.txt", false},
		{"**/migrations/**", "migrations/001.sql", true},
		{"**/migrations/**", "app/db/migrations/001.sql", true},
		{"**/migrations/**", "app/migrationsx/001.sql", false},
		{".github/workflows/**", ".github/workflows/ci.yml", true},
		{"go.mod", "tools/go.mod", true},
		{"a/*/c", "a/b/c", true},
		{"a/*/c", "a/b/d/c", false},
	}
	for _, c := range cases {
		if got := Match(c.pat, c.name); got != c.want {
			t.Errorf("Match(%q, %q) = %v", c.pat, c.name, got)
		}
	}
	if got := ModuleOf([]string{"services/*", "internal/*"}, "services/billing/api/x.go"); got != "services/billing" {
		t.Errorf("ModuleOf = %q", got)
	}
	if got := ModuleOf([]string{"services/*"}, "services/README.md"); got != "" {
		t.Errorf("ModuleOf(file directly under root) = %q", got)
	}
}
