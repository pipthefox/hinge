# Security policy

hinge decides which changes merge without a human, so
security bugs here matter. Thanks for reporting them responsibly.

## Reporting a vulnerability

**Please don't open a public issue for a security problem.**

Use GitHub's private reporting: the repository's **Security** tab, then
**Report a vulnerability**. Only the maintainers can see it.

Please include:

- what you found and why it matters (a change rated lower than its facts
  allow, proof accepted from the author, a floor that can be lowered, a token
  in a log or an audit line, a request other than GET from the reader);
- the hinge version and the policy keys involved;
- steps to reproduce against a test repository.

Never include real secrets, tokens or hostnames from your environment.

## What to expect

- An acknowledgement within a few days.
- A fix and an advisory for confirmed issues, crediting you unless you
  prefer otherwise.

## Supported versions

hinge has no release yet. Until 1.0, only the latest release gets fixes.
