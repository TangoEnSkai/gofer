# Spec: Routines (M2, v0.1.0)

- Issues: #20 runner · #21 fan-out · #22 limiter · #23 launchd · #24 history & notifications · #25 S1
- Decisions: [ADR-0002](../decisions/0002-gather-then-judge.md),
  [ADR-0003](../decisions/0003-read-only-routines-first.md),
  [ADR-0005](../decisions/0005-adopt-adk-workflow.md),
  [ADR-0007](../decisions/0007-gatherers-are-go-code.md),
  [ADR-0008](../decisions/0008-signals-only-digest.md)

## 1. Shape of a routine run

```
launchd ──> gofer routine run pr-digest
              │
              ▼
   ┌───────────── ADK workflow ─────────────────────────────────┐
   │ Start → list (Go) → ParallelWorker(detail (Go)) → signals   │
   │        (Go) → render prompt (Go) → judge (LLM, JSON schema) │
   └──────────────────────────────┬──────────────────────────────┘
                                  ▼
              deliver (Go): render Markdown → runs/<name>/<ts>.md,
              latest.md → macOS notification → run record
```

- Everything except `judge` is deterministic Go and testable without a model.
- **At most one model call per run.** The judge has **no tools** in v0.1.0.
- Without an API key, or when the model call fails (retries included, at most
  5 minutes), the gatherer's `Fallback` makes a **signals-only digest** instead
  ([ADR-0008](../decisions/0008-signals-only-digest.md)). A judge that calls a
  tool or returns invalid output fails the run.
- Per-item failures flow as data (ADR-0005); the digest lists them.

## 2. Routine spec (YAML)

Location: `$XDG_CONFIG_HOME/gofer/routines/<name>.yaml` (default
`~/.config/gofer/routines/`). Bundled routines are embedded in the binary and
installed with `gofer routine add <name>`.

```yaml
name: pr-digest                 # ^[a-z0-9][a-z0-9-]*$, unique
description: Morning digest of my open PRs
gatherer: github.my_open_prs    # registered Go gatherer (ADR-0007)
with:                           # gatherer parameters, validated by the gatherer
  limit: 300                    # max 1000; newest first, so a low limit drops the stalest PRs
  stale_after_days: 14
  send_private: false   # true lets the judge see private repositories (ADR-0010)
  watch_issues: [owner/repo#123]  # optional; reported by rules, never sent to the judge
schedule: "0 9 * * 1-5"         # 5-field cron subset, local time
model: gemini-flash-latest      # optional override
prompt: |                       # optional extra guidance appended to the judge instruction
  Prioritise PRs in databricks/* repos.
notify: always                  # always | on-failure | on-action | never
```

Validation is strict (unknown keys are errors). The spec never contains
secrets, commands, or templates.

## 3. Gatherers (Go)

```go
type Gatherer interface {
	Name() string                                        // "github.my_open_prs"
	Validate(with map[string]any) error
	// Build returns the deterministic part of the workflow: from Start to a node
	// whose output is the judge input (string) and the judge's output schema.
	Build(with map[string]any, deps Deps) (Pipeline, error)
}

type Pipeline struct {
	Edges        []workflow.Edge   // Start → ... → last
	Last         workflow.Node     // output: string (judge prompt)
	Instruction  string            // judge system instruction
	OutputSchema *genai.Schema     // judge must answer in this shape
	// Render is a closure over the run's gathered data (Build is called
	// once per run), so it only takes the judge's answer.
	Render       func(judged json.RawMessage) (Digest, error)
	// Fallback makes the digest without a model; reason says why.
	Fallback     func(reason string) (Digest, error)
}
```

The runner appends `AgentNode(judge)` after `Last` and runs the workflow via
`workflowagent` + an in-memory session.

### `github.my_open_prs` (S1)

1. **list** — `gh.Client.SearchMyOpenPRs(limit)` (#19). Hard error if `gh` is
   missing or unauthenticated (pointless to continue). The config's
   `exclude_owners` are left out by the query itself
   ([ADR-0009](../decisions/0009-excluded-owners.md)); the digest says so
   without naming them. `add`, `run`, and `run --dry-run` all load the config
   first, so an invalid one stops them before GitHub is queried.
   - **follow_up** — looks up the PRs that the previous delivered run listed and
     the search does not, and reports them once as merged or closed. Also reads
     the `watch_issues` and counts comments by others since the previous run.
     The search index can lag, so a listed PR whose details say it is merged or
     closed is reported the same way. None of this goes to the judge.
2. **detail** — `ParallelWorker`, `maxConcurrency` 4: per PR,
   `PRView` + `PRChecks`. Transient failures retried inside the function
   (3 attempts, backoff); final failure → `{ok:false, error}`.
3. **signals** — deterministic facts per PR, so the model does not have to
   derive them:

   | Signal | Source |
   |---|---|
   | `ci` = failing / cancelled / pending / passing / none | check buckets; `cancelled` = a check stopped without a result and none failed |
   | `review` = changes_requested / approved / review_required / none | `reviewDecision` |
   | `mergeable` | `mergeable` |
   | `days_since_activity` | `updatedAt` |
   | `last_comment_by_me` | latest comment/review author == viewer |
   | `stale_label` | labels matching `stale`, `lifecycle/stale`, `no-activity` |
   | `draft` | `isDraft` |

   Plus the latest 3 comments/reviews, each trimmed to 500 chars.
4. **render prompt** — compact JSON of signals + comments; PR text is quoted
   as data inside a delimited block with an instruction that it is untrusted
   content (prompt-injection hygiene).
5. **judge** — output schema:

   ```json
   {"headline": "string (<= 80 chars)",
    "items": [{"url": "string", "category": "needs_action|waiting_on_maintainer|stale_risk|ready_to_merge|fyi",
               "reason": "string", "next_action": "string"}]}
   ```

   `Render` validates that every `url` exists in the gathered set (drops and
   logs hallucinated ones) and that every gathered PR appears once (missing →
   `fyi` with "not classified").
6. **fallback** — fixed rules put each PR in the first category of the judge's
   instruction that the signals decide. They cannot tell whether a comment asks
   a question, so a waiting PR somebody else spoke on last goes to its own
   section, `needs_reply`, with who and when. Reports of known bots and one-line
   commands such as `/review` do not count. An approved PR that GitHub
   blocks (`mergeStateStatus`) is waiting on a maintainer, not ready. The digest
   starts with a note that no model was used and why.
7. **changes** — an open PR that the previous run did not list, or listed in
   another category, is marked `new` or `was: <category>`.
8. **mutes** (#75, [ADR-0011](../decisions/0011-mutes-are-local-state.md)) —
   the signals step drops muted PRs, so neither the judge nor the counts and the
   notification include them; the last line of the digest says how many there
   are. They come back when the time is over, somebody else comments or reviews,
   or CI starts to fail.
9. **layout** (#73) — under "Waiting on maintainer", PRs without news share one
   line per repository. One that is marked, has a next step, or where somebody
   else spoke last (the judge may put such a PR here) keeps its own entry.

### `github.my_week` (S4, #77)

- `with`: `days` (1–90, default 7), `send_private` (default false, ADR-0010),
  `merged_targets` (up to 10 of `{merged: 10, since: 2026-12-22, repo:
  owner/name}`; without `repo`, all repositories count).
- Gather: `gh search prs --author=@me` with `--closed`, `--created` and, for each
  target, `--merged-at`. The same searches with `--visibility=public` tell which
  pull requests the judge may see. If the list of merged or new pull requests
  cannot be read, the run fails: wrong numbers are worse than none.
- Go computes the counts, the median time from opening to merging (apart for the
  author's own repositories, where nobody has to be waited for), the target
  counts and the lists by repository. The judge only writes a summary of two or
  three sentences, so the fallback digest (ADR-0008) lacks nothing else.
- Bundled as `weekly-review`: Fridays at 17:00, `notify: always`.

## 4. Rate limiting (#22)

- Gemini model built with `genai.HTTPOptions.RetryOptions` (spike Q5 finding).
- `ratelimit.Wrap(llm, limiter)` — token bucket (`golang.org/x/time/rate`)
  from `ratelimit.NewLimiter(Limits.RequestsPerMinute)` (config default 10;
  revisit after #28).
- The limiter is shared process-wide, so parallel judges (future) and
  interactive use cannot exceed it together.

## 5. launchd (#23)

- `gofer routine add <name> [--from-bundled]` → writes the YAML (if bundled),
  then `~/Library/LaunchAgents/dev.gofer.<name>.plist` and runs
  `launchctl bootstrap gui/$UID <plist>`. `remove` → `bootout` + delete.
  `list` → specs + loaded state + last run.
- Plist:
  - `ProgramArguments`: absolute path of the running gofer binary as invoked,
    symlinks kept (Homebrew's `/opt/homebrew/bin/gofer` survives `brew
    upgrade`; the Cellar path it points to does not) + `routine run <name>
    --scheduled`.
    The symlink-resolved path is only used to refuse a binary in a temp/build
    cache dir (`go run`), with a hint to `go install`.
  - `StartCalendarInterval`: cron subset → array of dicts. Supported: numbers,
    `*`, lists `a,b`, ranges `a-b`; `*/n` steps expanded. Other syntax is a
    validation error. If the Mac is asleep at the scheduled time, launchd runs
    the job once on wake (coalesced) — acceptable for digests.
  - `--scheduled` makes the run wait up to 10 minutes for GitHub to be
    reachable, because the network may not be up yet after a wake, and marks
    the run record. On SIGTERM (logout, `routine add`) the run is recorded as
    failed, without a notification.
  - `EnvironmentVariables.PATH`: `/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin`.
  - `StandardOutPath` / `StandardErrorPath`: `~/.local/state/gofer/logs/<name>.log`.
  - No secrets: the key comes from Keychain (ADR-0004).
- `gofer doctor` adds: binary path stable, each plist loaded, Keychain key
  readable, `gh auth status` OK.
  - Every line starts with `ok`, `warn` or `error`. The exit code is 1 only for
    an `error`: something that stops gofer from doing what is set up, such as an
    agent that is not loaded, a scheduled routine without a spec, or no `gh`
    while a routine is scheduled.
  - No API key is an `error` only while no routine is scheduled. Routines deliver
    without a key (ADR-0008), so it is a `warn` once one is.
  - Each installed plist is compared with the one this version and the spec would
    give. If they differ, doctor prints the `gofer routine add` command that
    updates it. The binary path, `--config` and XDG directories an agent was
    installed with are taken as intended.

### First run (#71)

- `gofer routine run <name> --bundled` runs the spec shipped with gofer. It
  writes no spec and schedules nothing; the run is recorded like any other.
- `gofer init` leads a new user from no setup to a scheduled digest:
  1. It checks `gh`, lists the organisations of the account
     (`gh api user/orgs`, which returns names and no repositories), and asks
     which owners to exclude. The answer goes into `exclude_owners` before any
     pull request is queried. Comments and other settings in an existing config
     file are kept; a file that cannot be changed with certainty is left alone,
     and init prints the line to add.
  2. It runs `pr-digest` once and shows the digest.
  3. It offers to schedule it. Only a yes installs an agent.
- Without a terminal, `gofer init` changes nothing, exits with code 2 and prints
  the three commands that do the same.

## 6. Run history & notifications (#24)

- Directory: `~/.local/state/gofer/runs/<name>/`
  - `<run-id>.md` — rendered digest
  - `<run-id>.json` — run record: status, duration, model, token usage,
    item counts per category, per-item errors, gofer version, `trigger`
    (`schedule` or `manual`), the listed `items`, and `fallback`,
    the reason a digest is signals-only (such a run is `partial`, exit code 0)
  - The run ID is the UTC start time as `20260926T090000Z` (no colons, so it
    is a safe file name), with a `-N` suffix if that second is taken.
  - `latest.md` — copy of the newest digest
- Keep the newest 60 runs per routine.
- `gofer routine logs <name> [-n 5]` lists runs with their local start time;
  `gofer routine show <name> [<run-id>]` prints the newest digest, or that run's.
  On a terminal the digest has colours, links and wrapped lines (`NO_COLOR` and
  `TERM=dumb` are respected); a pipe or file gets the saved Markdown.
- `gofer routine run` shows `checked 12 of 28 pull requests` while it gathers,
  when standard error is a terminal.
- `gofer routine open <name>` opens the PRs under "Needs action" in the newest
  digest in the browser, and asks first when there are more than five. An
  address from the run record is only opened if it is the https page of that PR.
- `gofer routine mute <name> [<pr>] [--days 14]` and `unmute <name> <pr>` keep
  `mutes.json` in this directory; without a PR, `mute` lists them.
- `run`, `show`, `logs` and `list` take `--output json`
  ([json-output.md](json-output.md)).
- `gofer routine stats <name> [--days 7]` lists every scheduled time with the
  run that served it: delivered (`ok`, `partial`), `failed`, or `no run`.
- A run typed by a person for a name without a spec exits with code 2 and
  leaves no record. A scheduled one is recorded and notified.
- Notification via `osascript -e 'display notification ...'` (no extra
  dependency). Title `gofer · <name>`, subtitle = headline, body = counts
  (`3 need action · 1 stale risk`). `notify` policy: `on-action` fires when a
  PR needs action, when one is newly at risk of going stale, when one was
  merged or closed in somebody else's repository, or when a watched issue has
  news. The same stale PR does not notify every day. A signals-only digest adds
  `signals only, no model` to the body. The body ends with the command that
  shows the digest, because such a notification cannot be clicked.

## 7. S1 acceptance (#25)

- `gofer routine add pr-digest --from-bundled` on the owner's Mac, and it runs
  at 09:00 on weekdays for three consecutive working days without manual help.
- Digest correctly flags at least: a PR with failing CI, one with changes
  requested, one untouched for ≥ `stale_after_days`.
- Measured: model calls per run ≤ 1, wall time, tokens; recorded in the run
  records and summarised in the v0.1.0 release notes.
- The existing paid-agent scheduled PR-watch tasks can be switched off.

## 8. Test plan

- Cron → `StartCalendarInterval` table tests; plist golden file.
- Gatherer: fake `gh.Runner` fixtures → signals golden output; partial failure
  → item with error; unauthenticated gh → hard error.
- Judge: `llmtest.Scripted` returns JSON; `Render` drops hallucinated URLs and
  fills unclassified PRs.
- Runner end-to-end with fakes: history files written, notification command
  invoked with the right text (injectable notifier), exactly one model call.
- Limiter: N concurrent calls with rpm=60 observe ≥ 1s spacing (fake clock).
