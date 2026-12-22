# Releasing gofer

A release is a tag. Until v1.0.0 there are no binaries: users install with
`go install`, which builds the newest tag. Without a tag it builds the latest
commit on `main`.

## Before the tag

- The milestone's "done when" in the [roadmap](roadmap.md) is met. For v0.1.0
  that is goal G1: the digest ran unattended on three weekdays in a row
- No guardrail in the roadmap is broken
- CI is green on the commit to be tagged. It fails on a known vulnerability that
  gofer can reach
- The README is true for this version: the quick start, and the list of what
  works today

Find out whether users have to schedule their routines again. They do if the
launchd job has changed since the last release:

```sh
git diff --stat "$(git describe --tags --abbrev=0)" -- internal/launchd/testdata
```

Any output means yes. The first release has no earlier tag to compare with.

## The release

Versions follow [semantic versioning](https://semver.org). Before v1.0.0 a minor
version may break something, and its notes say what.

```sh
git switch main && git pull --ff-only
git tag -a v0.1.0 -m "gofer v0.1.0"
git push origin v0.1.0
gh release create v0.1.0 --generate-notes --draft
```

GitHub writes the notes from the merged pull requests and sorts them by label
(`.github/release.yml`). There is no separate changelog. Edit the draft and put
this at the top:

```markdown
**After upgrading:** nothing to do.
```

or, if the launchd job has changed:

```markdown
**After upgrading:** run `gofer routine add <name>` once for each routine.
```

For v0.1.0, also add the measurements that the
[routines spec](specs/routines.md#7-s1-acceptance-25) asks for: wall time, model
calls and tokens per run.

## After the release

Check it the way a user would get it, in an empty directory:

```sh
GOBIN="$(mktemp -d)" && export GOBIN
go install github.com/TangoEnSkai/gofer/cmd/gofer@v0.1.0
"$GOBIN/gofer" version
```

It must print the new version. Then publish the draft, close the milestone, and
update the release column in the roadmap.

A published tag is never moved: the Go module proxy keeps the first version it
saw. If a release is broken, fix it in the next patch version, and add a
`retract` line for the broken one to `go.mod`.
