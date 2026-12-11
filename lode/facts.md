# hinge: the fact model

Every input to a decision is in `facts.Change` (`internal/facts`). The rule:
**a fact is something hinge fetched or derived; a claim is something the
author wrote.** Claims are not read, with one small, named exception at the
end of this page.

## Facts and their sources

| Fact | GitLab source | GitHub source | Used for |
|---|---|---|---|
| author account | MR `author.username` | PR `user.login` | identity and ceiling |
| head commit | MR `sha` | PR `head.sha` | pinning CI, approvals, the decision |
| target is default branch | MR target vs project default | PR base vs repo default | floor when it is not |
| draft | MR `draft` | PR `draft` | floor |
| changed files: path, old path, status | MR `/diffs` | PR `/files` | kinds, doors, blast, modules |
| added lines per file | the diff body | the `patch` | content rules of doors |
| additions and deletions | counted from the diff | from the API | size |
| diff complete? | `changes_count` ends in `+`, or the page cap | `changed_files` > files returned | floor when not |
| CI status and checks on the head commit | commit statuses (jobs and external), head pipeline verdict | check runs and commit statuses | CI proof, guardrail level |
| approvals | MR `/approvals` (no commit recorded) | latest review per user, with its commit | T2 approval |
| plan summary | trusted account's plan comment, or `--plan-json` | same | plan proof, destroy/replace door |
| review evidence | `--review-json` from a trusted account | same | credit, or floor on blockers |
| track record | `--record merged:reverted` (from the audit log or a ledger) | same | small score nudge |
| merged by, merged at | MR `merge_user` | PR `merged_by` | back-tests only |

## Derived facts

- **Kind per file**: the first `kinds` entry whose paths match; a path nothing
  matches is the `default_kind` (code). A renamed file takes the heavier kind
  of its old and new path.
- **Doors**: a file matches a door by path, by being deleted (or renamed out)
  under `deleted_paths`, or by an added line matching `content`. A plan
  matches by `destroy` or `replace` counts. Inert files are skipped.
- **Blast radius**: the heaviest `blast` class any non-inert file falls in.
- **Module boundaries**: the number of distinct modules (prefixes under
  `modules.roots`) touched, and whether a public contract path is touched.
  Staying inside one module adds nothing; each further module adds weight.
- **Novelty**: a component root with at least `novelty.min_added_files` new
  non-inert files in this change. It needs no history, and it is monotonic:
  adding files never removes it.
- **Dependency change**: lines added to a dependency manifest.
- **Guidance co-change**: for each `guidance.rules` entry, whether its area
  was touched without any of its docs.
- **Tests touched**: a code-kind file and a test-kind file in the same change.
- **Guardrail level**: the check names that ran green on the head commit are
  matched to categories (format, lint, types, architecture, dead code, unit
  and integration tests, secrets, advisories, licence); the level is the
  highest `guardrails.levels` entry whose categories are all green. The CI
  run is the source of truth for "did the repo's checks run on this commit";
  what hooks ran on the author's machine is not knowable and not asked.
- **Rollback path**: a change with no door is treated as revertible; a door
  is exactly the statement that a revert is not a rollback. Evidence of a
  rehearsed rollback is a human-recorded T3 item, not a computed fact (yet).

## Freshness

Proof counts only for the head commit. A green pipeline for an older commit,
a review of an older commit, or an approval recorded for an older commit is
ignored. Where the forge cannot say which commit an approval was for
(GitLab), the forge must be set to drop approvals on push
([architecture.md](architecture.md)). Plan comments carry no commit either:
today the latest trusted plan comment wins; pairing it with the plan tool's
commit status on the head commit is on the roadmap.

## What is never trusted

- The title, the description and the labels, as statements about risk
  ("docs only", "tested", "no functional change").
- Comments by the author, including pasted test output or plan output.
- Approvals by the author, by any agent or bot, or by an account the policy
  does not list as an approver.
- Reviews written by the author's own account.
- CI results of a change that edits the CI definition.
- Any file in the change that claims to be evidence.

## The one claim that is read

`guidance.confirm_trailer` (for example `Guidance-Unchanged: <why>`) in the
description removes the guidance weight, a few points that never cross a
floor. It exists because "the docs are still right" is a real, common answer
that only the author can give; a wrong claim costs little and is visible in
review. The decision shows it as a `guidance_confirmed` reason, marked as a
claim.

## Known gaps

- Content rules see added lines only, in files the forge returned a patch
  for. A destructive command in a binary, a generated file or a very large
  diff is not seen; `no_patch` files are marked.
- Novelty is counted from new files in the change. "First change to this
  path in N months" (novelty from history) is not computed yet.
- Licence and advisory checks are read as guardrail categories from CI check
  names; hinge does not scan dependencies itself.
