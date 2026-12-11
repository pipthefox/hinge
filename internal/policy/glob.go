package policy

import (
	"path"
	"strings"
)

// Match reports whether a slash-separated file path matches a glob.
// "*" and "?" match within one path segment, "**" matches any number of
// segments (including none). A pattern without a slash matches the base
// name at any depth, like a .gitignore entry.
func Match(pattern, name string) bool {
	if !strings.Contains(pattern, "/") {
		pattern = "**/" + pattern
	}
	return matchSegs(strings.Split(pattern, "/"), strings.Split(name, "/"))
}

// MatchAny reports whether any pattern matches.
func MatchAny(patterns []string, name string) bool {
	for _, p := range patterns {
		if Match(p, name) {
			return true
		}
	}
	return false
}

func matchSegs(pat, segs []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			if len(pat) == 1 {
				return true
			}
			for i := 0; i <= len(segs); i++ {
				if matchSegs(pat[1:], segs[i:]) {
					return true
				}
			}
			return false
		}
		if len(segs) == 0 {
			return false
		}
		if ok, err := path.Match(pat[0], segs[0]); err != nil || !ok {
			return false
		}
		pat, segs = pat[1:], segs[1:]
	}
	return len(segs) == 0
}

// ModuleOf returns the module a path belongs to under one of the roots, or
// "". A root is a glob over leading path segments ("services/*",
// "internal/*"); the module is the matched prefix.
func ModuleOf(roots []string, name string) string {
	segs := strings.Split(name, "/")
	for _, r := range roots {
		rs := strings.Split(r, "/")
		if len(segs) <= len(rs) { // a module is a directory, so a file must sit below it
			continue
		}
		ok := true
		for i, p := range rs {
			if m, err := path.Match(p, segs[i]); err != nil || !m {
				ok = false
				break
			}
		}
		if ok {
			return strings.Join(segs[:len(rs)], "/")
		}
	}
	return ""
}
