# ADR-0010: The judge is not told about private repositories

- Status: Accepted
- Date: 2026-12-23
- Extends: [ADR-0008](0008-signals-only-digest.md), [ADR-0009](0009-excluded-owners.md)

## Context

A routine sends the title, labels, body and latest comments of every open pull
request to Gemini. On the free tier, prompts may be used to improve Google's
products. Until now only a warning in the README and `exclude_owners` stood
between a private repository and that. The day an API key is added (#28), the
next scheduled run would send everything.

Issue #64 asked to send only the computed signals for private repositories.
Two facts led further than that. Without the text, the judge knows no more than
the fixed rules of ADR-0008, so asking it adds nothing. And the name of a
private repository can itself be confidential.

## Decision

1. Pull requests of private repositories are left out of the judge's input
   completely. The fixed rules of ADR-0008 sort them, and the digest, which
   stays on the Mac, shows them with their titles and says how many there are.
2. gofer asks GitHub which of the pull requests are in **public** repositories
   and withholds the rest. If that query fails, it withholds all of them and
   says so. A new kind of visibility is therefore withheld by default.
3. `send_private: true` in the routine's `with:` block sends them after all,
   for example with a paid key whose terms exclude training.

## Consequences

- One more GitHub search per run.
- A question in a comment on a private pull request can be missed. The digest
  says that nobody read those comments.
- This covers routines. In the REPL and with `-p`, the user asks about a
  repository themselves, and what the `github` tool returns goes to the model.
- A new gatherer that sends text to the judge has to make the same distinction.
