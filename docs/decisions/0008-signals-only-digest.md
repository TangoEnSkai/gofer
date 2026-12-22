# ADR-0008: A digest falls back to signals when the model is unavailable

- Status: Accepted
- Date: 2026-12-22
- Extends: [ADR-0002](0002-gather-then-judge.md), [ADR-0007](0007-gatherers-are-go-code.md)

## Context

S1 was complete on 2026-09-27 and had not run once by 2026-12-22, because a
routine fails without a Gemini API key. The same would happen on any morning
when the key is revoked, the free-tier quota is used up, or Gemini is down.

ADR-0007 already has Go code compute the facts that decide most cases: failing
CI, requested changes, merge conflicts, days without activity, stale labels.
The model adds ranking, reasons, and the reading of comments.

## Decision

1. When no key is configured, or the judge call fails after its retries, the
   run delivers a **signals-only digest**: fixed rules in Go map the signals to
   the same categories the judge uses.
2. The digest, the notification, and the run record all say that the model was
   not used and why. A fallback is never presented as a judged digest.
3. The fallback covers an *unavailable* model only. A judge that calls a tool
   or returns invalid output still fails the run, so defects stay visible.
4. Gemini remains the default judge. Nothing is sent to another provider.

## Consequences

- v0.1.0 no longer depends on an API key; M1 still does.
- A signals-only digest cannot tell that a comment asks a question, so it can
  miss a PR that needs a reply. It says so.
- A gatherer must provide fallback rules as well as an instruction and a schema.
- The rules give a free baseline to compare the judge with in the M5 evals.
