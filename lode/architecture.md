# hinge: architecture

## The rule everything else follows from

**The author never holds the merge.** Agents get forge tokens that can push
branches and open changes, and nothing else. One identity, hinge's, can merge
into protected branches, and it merges only what the policy allows for that
author. A model cannot argue, mislabel or retry its way past a control it
has no credential for.

Three more rules keep that honest:

1. **Facts are fetched, not reported.** hinge reads paths, CI, plans and
   approvals from the forge and from trusted evidence. See [facts.md](facts.md).
2. **Fail closed, and say why.** An error, a truncated diff, an unknown path
   or an unknown author all end in "a human decides", with a checklist the
   author can act on.
3. **Every decision is pinned and logged.** A decision names the head commit
   and the policy hash. The merge call carries that commit, so a push after
   the decision makes the merge fail.

## Components

```mermaid
flowchart LR
  subgraph AG[Agents: push and open only]
    A1[frontier agent]
    A2[small or old model]
  end
  HU[Human approvers]
  F[(Forge: GitLab or GitHub)]
  A1 -->|push branch, open change| F
  A2 -->|push branch, open change| F
  HU -->|approve on head commit, merge T3, flip kill switch| F

  subgraph H[hinge]
    EP[entry point: sweep, webhook or protected CI job]
    AD[forge adapter: GET only]
    EV[evidence: CI statuses, plan, review JSON]
    FA[facts]
    PO[policy file and its hash]
    E[evaluator: pure]
    D[decision: tier, reasons, checklist]
    AU[(audit log: hash chained)]
    M[merger: the only merge credential]
    EP --> AD --> FA
    EV --> FA
    FA --> E
    PO --> E
    E --> D
    D --> AU
    D --> M
  end
  F -->|change opened or updated| EP
  D -->|status and one sticky comment with the checklist| F
  M -->|merge pinned to the head commit: T0, T1 after the window, approved T2| F
  KS[kill switch: humans_only] --> E
```

Built today: adapter, evidence parsers, facts, policy, evaluator, decision,
audit log, and the CLI around them. Not built: entry points other than the
CLI, the status/comment writer, the merger.

## Credentials

| Who | Can | Cannot |
|---|---|---|
| Agent accounts | push branches, open and update changes, comment | merge, approve, push to protected branches, edit branch protection |
| hinge reader | GET on the API | anything else (this is all the current build uses) |
| hinge merger | merge into protected branches; post a status and a comment; approve as "the gate" where a plan tool needs an approval | push commits, change settings |
| Human approvers | approve, merge (break-glass and T3), change the policy | - |

Forge settings that make the table true:

- **GitLab:** protected default branch with "allowed to merge" = the hinge
  merger account and maintainers, "allowed to push" = no one. Agents are
  Developers. Turn on "prevent approval by the author" and "remove approvals
  when commits are added", because GitLab does not record which commit an
  approval was for. Merge with the `sha` parameter.
- **GitHub:** branch protection on the default branch with "restrict who can
  push" = the hinge app and maintainers (this also restricts merging), a
  required status check `hinge` pinned to the hinge app as its source, and
  "dismiss stale approvals". Agents have write access. Merge with `sha`.

## Entry points

All three run the same evaluator; only the merger holds the merge credential.

| Entry | How | When to use |
|---|---|---|
| **Sweep** | a timer lists open changes and evaluates each | simplest; no inbound network; fine for small setups |
| **Webhook** | `hinge serve` receives change, pipeline and approval events | fast feedback; needs an inbound route and a webhook secret |
| **Protected CI job** | a pipeline the change cannot edit runs `hinge eval` | when the forge's own required-check machinery should carry the verdict |

A CI job defined in the change's own repository file is not an entry point:
the change could edit it. Use a pipeline the forge injects from outside the
repository (a compliance or required workflow).

## The two doors: merge and apply

Some infrastructure tools apply a plan *before* the merge, on a comment. For
those repositories the one-way door is the apply, not the merge. The gate
covers it through the approval the plan tool already asks for: configure the
tool to require an approval, let agents be unable to approve, and let hinge's
approval stand for "T0 or T1 under policy" while a human's stands for T2 and
up. hinge reads the plan from the tool's comment or status first, so a plan
that destroys or replaces is never approved by the gate.

## T1: the objection window

For T1 the gate posts a heads-up and waits `tiers.t1_delay`. A human
comment or label that says hold, a requested change, or a failed check stops
the merge. A new push restarts the evaluation and the clock.

## Kill switch

From gentlest to hardest:

1. `mode: humans_only` in the policy (a reviewed change): every non-human
   identity becomes propose-only.
2. `HINGE_HUMANS_ONLY=1` in hinge's environment (an operator action).
3. Remove the merger account from "allowed to merge", or revoke its token.

Humans keep their own merge rights throughout, so a stopped gate never blocks
an urgent human fix.

## Audit

One JSON line per decision: time, hinge version, the facts, the decision
(tier, reasons, checklist, head commit, policy hash), and the sha256 of the
previous line. `hinge audit verify` checks the chain. The log is the input
for tuning weights, for an identity's track record, and for any dashboard or
tracker that wants to show "three changes at T2 waiting for a human": other
tools consume hinge's records; hinge depends on none of them.

## Run modes

| Mode | Writes to the forge | State |
|---|---|---|
| `hinge eval` | nothing | built |
| `hinge backtest` | nothing | built |
| shadow (status and comment only) | status, one comment | planned |
| enforce (merger on) | merge, status, comment, gate approval | planned |

Tracing is OpenTelemetry, off unless the standard `OTEL_*` endpoint
variables are set.
