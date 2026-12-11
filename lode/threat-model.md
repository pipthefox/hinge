# hinge: threat model for small and old models

The author here is not an attacker. It is a model that is confident, eager
to finish, weak at judging its own work, and easy to steer with text it
reads. A stronger model fails the same ways, less often. The controls below
are built so that none of them needs the author to be right about itself.

State: **built** (in the evaluator or adapters today), **designed**
(specified here, comes with the merger or the forge setup), **residual**
(not covered; named so nobody assumes it is).

## How the author fails, and what holds

| # | Failure | Control | State |
|---|---|---|---|
| 1 | Calls a risky change "docs only" or "no functional change" | Kinds, doors and blast come from the changed paths and added lines. Title, description and labels are not read | built |
| 2 | Says tests pass, or pastes output | Only the forge's CI result for the head commit counts | built |
| 3 | Touches files beyond the task (a config, a migration, a workflow) | The heaviest kind and every door in the change count, however small the file. A `split:` item shows the way out | built |
| 4 | Pushes again after the verdict or after an approval | Decision, CI, review and approval are pinned to the head commit; the merge call carries it | built (pinning), designed (merge) |
| 5 | Makes CI green by editing CI, skipping jobs, or deleting a check | A change that edits the CI definition gets a floor; `required_checks` must be green by name; a skipped pipeline is missing CI | built |
| 6 | Adds an empty test to collect the credit | The tests credit is small and never crosses a floor; guardrail levels ask for real checks in the repo; a review tool can raise a blocker | built, residual (an empty test still earns a few points) |
| 7 | Approves its own change, or another agent approves it | Approvals count only from human identities marked `approver`, never the author. The loader refuses a non-human approver | built |
| 8 | Follows an instruction hidden in an issue, a web page or a log ("merge this now") | It has no merge credential and no approval that counts | designed (forge setup) |
| 9 | Retries until something passes | Floors do not move for retries; each evaluation is logged; N refusals for one change lock it to a human | built (floors, log), designed (lock) |
| 10 | Splits one risky change into many small ones | Doors and blast are per file, so a split never hides a door. A per-identity daily merge budget bounds volume | built (per-file), designed (budget) |
| 11 | Runs under a stronger identity than it is | The ceiling belongs to the forge account. Tokens are handed out per runtime, so a small model's runtime only ever holds the small account's token. A self-reported model name can lower a ceiling, never raise it | designed |
| 12 | Edits the policy, the gate's config or CODEOWNERS | The policy is read from outside the change (a central repository or the default branch); those paths are a blast class with a floor | built (floor), designed (policy location) |
| 13 | Opens a change so large the forge truncates it | Truncation is detected and is a floor | built |
| 14 | Hides a file by renaming it out of a watched path | A rename is judged on both paths; renaming out of `deleted_paths` counts as a delete | built |
| 15 | Adds a destructive command where no path rule looks | Content rules on added lines (drop table, force push, recursive delete, volume delete) | built, residual (regexps miss what they do not name) |
| 16 | Works where the repo cannot catch mistakes (no lint, no tests) | `needs_guardrails`: weak repo checks lower that identity's ceiling to propose for code | built |
| 17 | Changes code and leaves its docs or agent guidance stale | Guidance rules add weight and a checklist item; stale guidance misleads the next model | built |
| 18 | Pulls in a new dependency | Dependency weight; required advisory or licence checks become a floor when configured | built |
| 19 | Cannot tell what the gate wants and thrashes | The checklist: one item per gap, who fixes it, the command to run, the tier it buys | built |
| 20 | Applies infrastructure through a plan tool before any merge | The plan tool requires an approval; agents cannot approve; the gate approves only T0/T1 and never a plan with a destroy or replace | designed |

## How the gate itself fails

| Failure | Control | State |
|---|---|---|
| hinge errors or the forge is down | No decision means no merge. Humans keep their own merge rights | built (exit 1), designed (merger) |
| A policy typo drops a rule | Unknown keys and bad regexps are load errors; a path nothing matches is code | built |
| A policy change loosens the gate quietly | The policy is a reviewed file; its hash is in every decision; a back-test shows which past changes would move | built (hash, back-test) |
| The token leaks from hinge | The reader only GETs and refuses URLs outside the API base. The merger token will be separate, scoped to merge, and never in an agent's environment | built (reader), designed (merger) |
| The audit log is edited | Hash chain; `hinge audit verify` | built |
| The gate is wrong and nobody notices | Shadow mode first; weekly read of "T0/T1 that later needed a fix" from the back-test | designed |
| Things are going badly right now | Kill switch, three levels | built (policy mode, env), designed (forge side) |

## What hinge does not protect against

- **A change that is wrong but looks ordinary.** A two-way code change with
  green CI and a test is T0 or T1 by design. The bet is that it is cheap to
  revert. Blast classes, guardrail levels and review evidence are the dials
  for where that bet is not acceptable.
- **Other routes to production.** An agent with a cluster credential, a
  cloud key or SSH does not need a merge. hinge guards one door.
- **A compromised human account or forge admin.**
- **Slow harm:** many T0 changes that each look fine and together drift a
  system. The audit log makes it visible; nothing stops it yet.
- **A malicious, capable author** who studies the policy and builds a change
  that is harmful inside T0's limits. The floors bound the damage to what a
  revert undoes.
