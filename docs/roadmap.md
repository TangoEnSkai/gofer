# Roadmap

Milestones are vertical slices: each one ends with a scenario from
[toil-tasks.md](toil-tasks.md) running end to end. Only the current and next
milestone have task issues ([ADR-0001](decisions/0001-value-first-roadmap.md)).

| Milestone | Goal | Done when | Target | Release |
|---|---|---|---|---|
| [M0 Spike](https://github.com/TangoEnSkai/gofer/milestone/6) | Validate ADK for Go v2 | ✅ [Go](spikes/adk-v2.md): contract tests in CI; `workflow` adopted ([ADR-0005](decisions/0005-adopt-adk-workflow.md)); live check moved to #28 | done | — |
| [M1 First Errand](https://github.com/TangoEnSkai/gofer/milestone/1) | Interactive agent with core and `gh` read tools | `gofer -p "summarize my open PRs"` works against real Gemini | 2027-01-15 | — |
| [M2 Daily Driver](https://github.com/TangoEnSkai/gofer/milestone/2) | Read-only routines, parallel gather, launchd | ✅ S1 runs unattended every weekday: 7 of 7 scheduled runs delivered from 2026-12-24 to 2027-01-01 | done | [v0.1.0](https://github.com/TangoEnSkai/gofer/releases/tag/v0.1.0), 2027-01-01 |
| [M3 Safe Writes](https://github.com/TangoEnSkai/gofer/milestone/3) | Permissions, sandbox, a clone per task | S2 | 2027-02-26 | v0.2.0 |
| [M4 Hybrid](https://github.com/TangoEnSkai/gofer/milestone/4) | MCP server mode, delegation | S3 | 2027-03-31 | v0.3.0 |
| [M5 Polish](https://github.com/TangoEnSkai/gofer/milestone/5) | TUI, evals, distribution | Homebrew install + README demo | 2027-04-30 | v1.0.0 |

## Goals, January–April 2027

Set on 2026-12-22. All M1 and M2 code had been merged since 2026-09-27, but
gofer had never run for real: every remaining step waited for one API key. The
goals therefore measure chores removed, not features merged.

**North star: paid-agent runs spent on watching pull requests, per week.**
Baseline 35 (7 scheduled tasks × 5 weekdays); target 0. On the day the goals
were set, 10 of the 16 PRs those tasks follow were already closed or merged.
Their lists are written by hand; S1 finds PRs by searching, so its list cannot
go out of date.

| # | Goal | Measure | Target | By | Needs |
|---|---|---|---|---|---|
| G1 ✅ | gofer works every morning | Consecutive weekdays S1 ran unattended and delivered a digest | 3, then release v0.1.0 | 2027-01-15 | #51, #52, #25 |
| G2 | It replaces the paid watch tasks | Digests delivered over 10 weekdays; paid watch runs per week | ≥ 9 of 10; 35 → 0 | 2027-01-29 | #53 |
| G3 | It does chores, not only reports them | S2: forks synced by one command; one change opened as PRs in several repos; writes outside the task's clone | All forks cloned locally (13 at baseline); ≥ 3 repos; 0 | 2027-02-26 | #54, #55 |
| G4 | Paid agents hand work to it | S3: chores a paid agent ran through `gofer mcp serve` in one normal week | ≥ 5 | 2027-03-31 | epic #6 |
| G5 | Someone else can use it | Time from `brew install` to a first digest on a clean Mac account | ≤ 5 minutes, plus a README demo | 2027-04-30 | epics #7, #8 |

G1 and G2 are read from `gofer routine stats pr-digest --days 14`.

The dates leave room for the observation periods and for owner actions, which
take longer than the code.

**Guardrails** hold at every milestone; breaking one blocks the release:

- No request is made for an excluded owner's repositories ([ADR-0009](decisions/0009-excluded-owners.md)).
- The model is told nothing about private repositories unless the routine opts
  in ([ADR-0010](decisions/0010-private-repositories-stay-local.md)).
- Only an answer typed after the question approves a tool call.
- CI finds no known vulnerability that gofer's code can reach.
- Unattended runs write nothing before M3, and nothing outside the task's clone after it.
- The model costs $0, with at most one call per routine run.
- No single dependency stops a routine ([ADR-0008](decisions/0008-signals-only-digest.md)).
- ADK is brought up to date at the start of each milestone, in its own PR.

**Quality goals** come from a review of the whole project on 2026-12-23. They
keep the goals above honest: a digest that is late, wrong or unsafe does not
replace anything.

| # | View | Goal | Issue |
|---|---|---|---|
| Q1 | Security | What the README promises to keep from the model stays away from it, and an approval shows what will run | #61, #69 |
| Q2 | Supply chain | No known reachable vulnerability; CI says so without waiting for a Mac | #62 |
| Q3 | Reliability | Every scheduled run is delivered or explained | #63, #68 |
| Q4 | Privacy | Adding an API key does not send private repositories to the free tier | #64 |
| Q5 | Product | The digest reports what changed, and notifies only about news and work | #53 |
| Q6 | First use | From install to a first digest with the README alone | #65 |

**Checkpoints** say in advance what changes if a goal is missed:

| Date | If | Then |
|---|---|---|
| 2027-01-15 | There is still no Gemini API key | Release v0.1.0 with signals-only digests; M1 and #28 stay open |
| 2027-01-29 | A paid watch task is still needed | Do not start M3 features; close the gap in S1 first |
| 2027-03-31 | G4 is missed | Drop outbound delegation from v1.0.0 and go to M5 |

## Dependency order

```
M0 #17 spike ─┬─> M1 #9 agent loop ─┬─> #10 file/search ─┐
              │   #18 CLI/config ───┤   #11 shell ────────┼─> #12 headless/REPL ─> #13 sessions
              │                     └─> #19 gh read ──────┘
              └─> M2 #22 rate limit ─> #20 routine runner ─> #21 fan-out ─> #23 launchd ─> #24 history ─> #25 S1
```

## Risks

| Risk | Mitigation |
|---|---|
| ADK v2 API churn (on 2026-12-22 the pinned v2.4.0 was seven minor versions behind) | Pin the version; contract tests; upgrades in dedicated PRs, one at the start of each milestone |
| Waiting on one owner action (the API key stalled M1 and M2 for 86 days) | Signals-only digests ([ADR-0008](decisions/0008-signals-only-digest.md)); dated checkpoints |
| Reading or sending data that must stay out of reach | Excluded owners ([ADR-0009](decisions/0009-excluded-owners.md)); private repositories withheld ([ADR-0010](decisions/0010-private-repositories-stay-local.md)); directory deny list |
| Free-tier rate limits | Gather-then-judge ([ADR-0002](decisions/0002-gather-then-judge.md)); limiter + backoff (#22); Flash-Lite for sub-tasks |
| Free-tier data use | Directory deny list; no employer code |
| launchd environment (no PATH, no env secrets) | Explicit PATH in plist; Keychain credentials ([ADR-0004](decisions/0004-cli-and-credentials.md)); `gofer doctor` |
| `sandbox-exec` is deprecated | Still used by major agent CLIs on macOS; write tasks refuse to run without it ([ADR-0012](decisions/0012-isolate-write-tasks-in-clones.md)) |
| Scope creep toward a full coding agent | Scenario gate: features that serve no scenario go to the backlog |
