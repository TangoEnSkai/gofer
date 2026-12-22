# ADR-0009: Excluded owners are left out of the query, not filtered afterwards

- Status: Accepted
- Date: 2026-12-22

## Context

A GitHub account can often see organisations whose data must not be read on
this machine or sent to a free-tier model, such as an employer's. S1 searches
`--author=@me` across all of GitHub, so it returns their pull requests too.
`deny_dirs` protects local directories only.

Filtering the results would be too late: the data has already been fetched.

## Decision

1. `config.toml` gets a global `exclude_owners` list, compared without regard
   to case. It applies to every run mode, not to one routine.
2. Searches carry the exclusion **in the query**, so GitHub never returns those
   items. Calls for a named repository are refused before `gh` is started when
   its owner is excluded.
3. `gofer doctor` prints the list. Digests state that owners were excluded,
   without naming them.
4. S1 is not scheduled on the owner's Mac until this is in place.

## Consequences

- The check lives in `internal/tools/gh`, below both the model-facing tools and
  the gatherers, so neither can go around it.
- The `bash` tool can still run `gh` directly. It is never registered for
  routines and needs confirmation in interactive runs. M3's permission engine
  must cover it before write-capable routines ship.
- Fewer PRs reach the judge, which also makes its prompt smaller (#48).
