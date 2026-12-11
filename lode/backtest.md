# hinge: back-testing a policy

A policy is a set of guesses. A back-test checks them against changes that
already merged, before the gate is allowed to act on anything.

## Run

```
hinge backtest --policy policy.yaml --since 720h --out result.jsonl https://gitlab.example/group/app
```

It lists changes merged in the window, fetches each one's facts as they are
now (the head commit, its CI, its plan comment), evaluates it with approvals
removed (the question is what the gate would have asked for), and writes one
JSON line per change: tier, risk tier, score, action, kinds, doors, the
floors that fired, who merged it, how long it was open, and `follow_ups`.
A summary goes to stderr. It only reads.

## Follow-ups: did it need a fix?

For each change, later changes merged within `--window` (7 days) are linked:

| Kind | Rule | Strength |
|---|---|---|
| `revert` | title starts with "Revert" and names the change by number or title | strong |
| `fix_ref` | names the change by number, with a fix word (fix, broke, regression, revert, crash, rollback, caused by) on the same line or in its title, and touches a non-inert file | strong |
| `fix_same_files` | title starts with fix, hotfix, revert or rollback, and it shares a non-inert file. Only the most recent earlier change is linked | weak |

These are heuristics. They miss a fix that names nothing and shares nothing,
and `fix_same_files` blames the last change on a file even when an older one
was at fault. Read the linked pairs; do not just count them.

## Reading the result

1. **Tier too low** (most important): changes rated T0 or T1 with a
   follow-up. Each is either a missing door or blast class (fix the policy),
   a two-way change that was cheap to fix (the bet working), or a bad link.
2. **Tier too high:** T2 and T3 that a human would have waved through. Too
   many and people stop reading the gate. Look at which floor fired most.
3. **Agreement with what happened:** compare the tier with who merged. A
   change the gate rates T2 that an agent merged alone is either a place the
   gate is stricter than practice, or practice that was too loose.
4. **Reachable tier:** how many refusals had an agent-fixable way down.

## Limits

- Facts are read today, not as of the merge: a pipeline re-run later, or a
  plan comment posted after the merge, shows up.
- "Who merged" says who pressed the button, not who decided. Where an agent
  merges on a human's word given elsewhere, the forge cannot tell.
- No back-test shows the changes the gate would have prevented from being
  opened at all.

A deployment's results name its repositories and people: keep them in the
deploying repo, not here.
