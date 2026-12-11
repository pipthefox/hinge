# Changelog

## Unreleased

- Design in `lode/`: architecture, fact model, policy file, threat model for
  small and old models, back-testing, decisions.
- Policy file: strict YAML, validation, `hinge policy check`.
- Evaluator: floors (doors, blast, missing proof), weights, identity
  ceilings, guardrail levels, counterfactual checklist.
- GitLab and GitHub read adapters; Terraform plan JSON and plan-comment
  parsers; structured review JSON.
- `hinge eval` (dry run), `hinge backtest`, hash-chained audit log.
