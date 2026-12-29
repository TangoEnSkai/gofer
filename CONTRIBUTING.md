# Contributing to gofer

Thank you for your interest. gofer is small on purpose, so please open an issue
before you write a larger change.

## Build and test

You need macOS and [Go](https://go.dev/dl/). The tests use a scripted model and
fake GitHub data. They need no API key, and they do not touch your schedules.

```sh
make build
make test
make vet
make fmt
```

`make build` writes `bin/gofer`, and `make test` includes the race detector.

To see what a routine would send to the model, without sending it:

```sh
bin/gofer routine run pr-digest --dry-run
```

## What fits

A feature has to serve one of the [scenarios](docs/toil-tasks.md): a chore that
comes back and that gofer can take over. An idea that serves none of them goes
to the backlog, however good it is. gofer does not try to become a full coding
agent.

These rules hold for every change:

- A routine cannot write anything before v0.2.0
  ([ADR-0003](docs/decisions/0003-read-only-routines-first.md)).
- Go code collects the facts, and the model only judges them, in one call at most
  ([ADR-0002](docs/decisions/0002-gather-then-judge.md)).
- A routine still delivers when the model is not available
  ([ADR-0008](docs/decisions/0008-signals-only-digest.md)).
- `exclude_owners` applies to every GitHub query
  ([ADR-0009](docs/decisions/0009-excluded-owners.md)).

Write a short [decision record](docs/decisions/README.md) when a change goes
against one of these, adds a dependency, or would be costly to reverse.

## Pull requests

- Every pull request belongs to an issue. The issue describes the problem, and
  the pull request describes the solution.
- Use the template: Context, What, Why, Completion Criteria.
- Add a test that fails without your change.
- Give it one label, `enhancement`, `bug` or `documentation`. The release notes
  are sorted by it.
- Do not use real private repositories, organisation names or digests in tests,
  issues or screenshots.

New here? Look for
[good first issues](https://github.com/TangoEnSkai/gofer/labels/good%20first%20issue).

Please do not describe a security problem in a public issue. The
[security policy](https://github.com/TangoEnSkai/gofer/security/policy) says how
to report it.
