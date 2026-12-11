# hinge: the policy file

One reviewed YAML file. Unknown keys are errors, so a typo cannot silently
drop a rule. `hinge policy check <file>` validates it and prints its sha256;
every decision records that hash. Start from
[examples/starter/policy.yaml](../examples/starter/policy.yaml).

## How a tier is reached

```mermaid
flowchart TD
  F[facts] --> S[score = heaviest kind + heaviest blast + size + modules + contract + novelty + dependency + guidance, plus or minus track record, minus proof credits]
  S --> B{score}
  B -->|up to t0_max_score| T0
  B -->|up to t1_max_score| T1
  B -->|above| T2
  T0 --> FL[floors: doors, blast floors, missing or failed proof, incomplete facts]
  T1 --> FL
  T2 --> FL
  FL --> R[risk tier]
  R --> C{risk tier above the author's ceiling?}
  C -->|no| TI[tier = risk tier]
  C -->|yes| T2H[tier = T2 at least: a human decides]
```

Two layers, on purpose ([decisions.md](decisions.md) D1):

- **Weights** handle the two-way part: how much care does a revertible change
  deserve. They are tunable, and proof lowers them.
- **Floors** handle everything that must not be traded away. A floor only
  raises. No weight, credit, track record or approval lowers it.

## Keys

| Key | Meaning |
|---|---|
| `version` | `1` |
| `mode` | `enforce`, or `humans_only` (kill switch) |
| `tiers` | `t0_max_score`, `t1_max_score`, `t1_delay` |
| `kinds[]` | `name`, `weight`, `paths`; flags `code` (wants tests and guardrails), `test`, `needs_plan`, `ignore_size`, `inert`. First match wins |
| `default_kind` | the kind of a path no rule matches. Keep it a code kind |
| `doors[]` | `id`, `class`, `floor` (T2 or T3), any of `paths`, `deleted_paths`, `content` (+ `content_paths`), `plan: {destroy, replace}`; `why` and `proof` are shown to the human |
| `blast[]` | `name`, `weight`, optional `floor`, `paths` |
| `modules` | `roots` (module = matched prefix), `cross_weight` per extra module, `max_weight`, `contracts`, `contract_weight` |
| `novelty` | `roots`, `min_added_files`, `weight`: several new files under one component root |
| `size[]` | steps: `over_lines` or `over_files`, `weight`; the heaviest step passed counts |
| `dependencies` | manifest `paths`, `weight`, and `guardrails` categories that must be green when a manifest changes (else floor T2) |
| `proof.ci` | `required`, `required_checks`, `self_modify_paths` (CI definitions) |
| `proof.tests_touched` | `credit` when code and tests change together |
| `proof.plan` | `credit` for a plan with nothing destroyed or replaced; `comment_authors` whose plan comments are trusted |
| `proof.review` | `credit`; `trusted_authors` |
| `guardrails` | `categories` (check-name regexps), `levels` (weakest first), `commands` (what to run locally) |
| `guidance` | `weight`, `confirm_trailer`, `rules[]` of `area` and `docs` |
| `track_record` | `min_merged`, good and bad revert-rate thresholds, `good_credit`, `bad_weight` |
| `identities[]` | `name`, `kind` (human, agent, bot), `users`, `ceiling`, per-kind `ceilings`, `needs_guardrails`, `approver`, `model_class` (a label) |
| `default_ceiling` | ceiling for an account no identity lists; default `propose` |

Validation refuses a policy where a door's floor is below T2, a non-human has
a T2 ceiling, a non-human is an approver, a forge account is in two
identities, or a guardrail level names an undefined category.

## Floors

| Floor | Tier | Why it cannot be bought off |
|---|---|---|
| a door matched (path, delete, content, plan) | the door's `floor` | a revert does not undo it |
| blast class with `floor` | that floor | the gate, auth and similar are never routine |
| facts incomplete, or no files returned | T2 | what was not read cannot be judged |
| CI required and missing, failed, pending, for an older commit, or a required check not green | T2 | no proof the change runs |
| the change edits the CI definition | T2 | its own pipeline cannot vouch for it |
| a plan-needing kind with no plan, or a failed plan | T2 | nobody knows what would be applied |
| trusted review with a blocker, silent-drop risk, or failing tests | T2 | a known problem is on record |
| dependency manifest changed without the required guardrails | T2 | new outside code, unchecked |
| draft, or target is not the default branch | T2 | not what the gate is for |

## Ceilings

- The ceiling of a change is the lowest ceiling among the kinds it touches:
  an identity with `ceiling: T0` and `ceilings: {infra: propose}` is
  propose-only for any change that includes an infra file.
- `needs_guardrails: <level>`: the gate merges that identity's code changes
  by itself only where the repo's checks reach the level. Otherwise the
  ceiling for that change is `propose`, and the checklist names the missing
  check categories as items for the repo owner. A small model self-merges
  only where the repo itself can catch its mistakes.
- `mode: humans_only` makes every non-human propose-only.
- Only humans can hold `T2` or approve. T3 is nobody's ceiling.
- Ceilings are raised by a human editing the policy, with the audit log's
  record for that identity and area as the argument. hinge never promotes
  by itself.

## Decision output

`hinge eval --json` prints the facts and:

| Field | Meaning |
|---|---|
| `tier` | what governs: the risk tier, raised to T2 when above the ceiling |
| `risk_tier`, `score` | the change itself |
| `action` | `merge`, `merge_after_delay`, `wait_for_human`, `human_only` |
| `merge_eligible` | the gate may merge without a new human step |
| `reachable_tier` | the risk tier once every agent item is done |
| `identity`, `ceiling`, `guardrails`, `kinds`, `doors` | context |
| `head_sha`, `policy_hash` | what the decision is pinned to |
| `reasons[]` | `code`, `effect` (`+15`, `-6`, `floor T2`, `ceiling propose`, `info`), `text`, in evaluation order |
| `checklist[]` | `id`, `who` (agent, human, repo), `text`, `run`, `files`, `would_be` |

Exit codes of `hinge eval`: 0 merge-eligible, 10 a human is needed, 1 could
not decide (treat as "do not merge"), 2 usage.

## The checklist

Written for a model that cannot infer what the gate wants:

- One item per missing proof, in plain words, with the files concerned.
- `who` says who can fix it. An agent is never told to do a human's item.
- `run` is the repo's own command for the check (from `guardrails.commands`),
  so the author can loop locally before asking again.
- `would_be` is computed by re-running the evaluator with only that item
  fixed. An item that would not lower the tier alone, and whose whole group
  would not either, is left out: no busywork.
- A `split:` item appears when files that pin the tier (a door, a blast
  floor, a CI definition) share a change with files that would rate lower
  without them. Splitting is the honest way down, and it is the only one.

## Tuning

Change one thing, run [a back-test](backtest.md), read the cases that moved.
Weights are small integers so each reason line can be read as a sentence.
