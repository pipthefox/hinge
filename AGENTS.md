# AGENTS.md

Start with [lode/lode-map.md](lode/lode-map.md). It indexes the design,
practices and plans.

- Update the lode in the **same commit** as the change it describes.
- `canon/` belongs to the maintainer: read and cite it, never edit it.
- hinge is public and environment-agnostic. No real hostnames, IPs, paths,
  account ids or organisation names in code, defaults, tests, docs or
  commit messages. Examples use made-up names.
- `internal/evaluate` is pure and `internal/forge` only sends GET. Keep both
  true; see lode/practices.md.
- Unknown means worst case: when a rule cannot tell, it picks the stricter answer.
- Never put a token anywhere: not in tests (use obviously fake strings), not
  in logs, errors or audit lines.
- Before pushing: `gofmt -l .` is empty, `go vet ./...` and `go test -race ./...` pass.
