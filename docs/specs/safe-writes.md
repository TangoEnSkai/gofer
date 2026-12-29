# Spec: Safe writes (M3)

- Issue: #55
- Scenario: S2, multi-repo chores ([toil-tasks.md](../toil-tasks.md))
- Decision: [ADR-0012](../decisions/0012-isolate-write-tasks-in-clones.md)

## 1. Two kinds of writes

| Kind | Example | Who decides what is written | Protection |
|---|---|---|---|
| **Fixed** | Fast-forward a fork | gofer's code | Plan, then approval |
| **Generated** | Edit files and open a PR | The model, or a command the user gives | Clone, sandbox, plan, then approval |

Fixed writes need no sandbox, because no text from outside chooses the action.
They come first: they are the smaller step and already remove a chore.

## 2. Plan, then apply

Every command that writes to GitHub prints its plan and changes nothing.
`--apply` carries it out, and asks once on a terminal. Without a terminal it
also needs `--yes`. Routines cannot apply; they may only report a plan.

Each applied step is appended to `~/.local/state/gofer/writes.jsonl`: time,
command, repository, action, commit before and after, result. The entry is
written before the step starts and completed after it, so an interrupted step
is visible.

## 3. Permissions

| Action | interactive | headless | headless `--allow-writes` | routine |
|---|---|---|---|---|
| Edit files, run commands in a task's clone | allow | deny | allow | deny |
| Edit files, run commands in the workspace | ask | deny | allow, as today | deny |
| Push a branch gofer created, open a PR, fast-forward a fork | ask | deny | allow with `--yes` | deny |
| Force-push, delete a branch, merge, close, comment | deny | deny | deny | deny |
| Anything in an excluded owner's repository | deny | deny | deny | deny |

- The check for excluded owners uses the remote's URL, before the clone.
- `bash` cannot reach GitHub with the user's token inside a task, so it cannot
  go around this table or around ADR-0009.
- `bash` in the workspace, outside a task, keeps its confirmation on every call.

## 4. Sandbox profile

Everything is allowed except:

- **Writes** outside the task's directory and `/dev/null`. `TMPDIR` and
  `GOCACHE` point into the directory; without that `go build` fails.
- **Writes** to `.git`, `.git/config` and `.git/hooks` in the clone.
- **Reads** of `deny_dirs`, `~/.config/gh`, `~/.ssh` and gofer's configuration.
- **The Keychain**: `mach-lookup` of `com.apple.SecurityServer`.
- **The network**, unless the task's definition asks for it.

The environment has no `GEMINI_API_KEY`, `GH_TOKEN` or `GITHUB_TOKEN`.

## 5. From a task to a pull request

1. Clone, and create the branch `gofer/<task>`.
2. Run the change, then the repository's checks, in the sandbox.
3. Show the diff and the result of the checks as the plan.
4. After approval, push that commit to that branch and open the PR.

The commit that is pushed is the one that was shown. A task whose checks fail
is reported and not offered for pushing.

## 6. Tests that must pass before v0.2.0

- The table of ADR-0012, as a test that runs on macOS
- A command that tries to write outside, through a path, a symlink, `..` and a
  child process: 0 writes (goal G3)
- A planted hook or git setting never runs outside the sandbox
- Excluded owners: no clone, no push, no request
- Interrupted between push and PR: the log shows it, and a second run does not
  push twice
- No sandbox: the task refuses to start

## 7. Tasks, in order

1. Fork report and fast-forward: `gofer forks`, `gofer forks --apply`
2. Write log
3. Sandbox package with the tests of §6
4. Task clones
5. One change in several repositories
