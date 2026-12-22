# ADR-0011: Muted pull requests are local state that events can end

- Status: Accepted
- Date: 2026-12-23
- Extends: [ADR-0003](0003-read-only-routines-first.md)

## Context

Some open pull requests stay in the digest for weeks although there is nothing
to do: a red CI that a maintainer has to fix, or a release that has to come
first. They hide the ones that matter (#75). There were three places to keep
"I know, not now":

- on GitHub, as a label or a draft state. Routines are read-only, and in
  somebody else's repository the author often cannot set labels;
- in the routine spec. A mute is short-lived, and gofer would have to rewrite a
  file that the user edits and comments;
- in gofer's state directory, next to the run history.

A mute without an end hides a pull request for good, and that is worse than a
long digest.

## Decision

1. `gofer routine mute <name> <pull request> [--days 14]` writes to
   `mutes.json` in the routine's directory under `~/.local/state/gofer/runs`.
   Nothing changes on GitHub or in the spec.
2. Every mute ends by itself: when its days are over, when somebody else
   comments or reviews, or when CI starts to fail that was not failing when it
   was muted. If the details cannot be read, the pull request is shown.
3. When a muted pull request comes back it is marked `was: Muted`, asks for a
   notification once, and the mute is deleted.
4. The judge is not told about muted pull requests. The digest says how many
   there are, and the run record lists them as `muted`, so that a later run can
   still report that one was merged or closed.

## Consequences

- Muting needs one look at GitHub, to know whether CI is failing already.
- A comment by a bot ends a mute too. That is on purpose: a stale bot's warning
  is such a comment.
- Mutes stay on one Mac and are lost with the state directory. They are
  short-lived, so nothing has to be migrated or backed up.
