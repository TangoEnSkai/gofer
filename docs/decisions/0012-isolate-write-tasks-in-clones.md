# ADR-0012: Write tasks run in their own clone, not in a git worktree

- Status: Accepted
- Date: 2026-12-29
- Replaces: the `git worktree` choice in [design.md](../design.md) §5
- Spec: [safe-writes.md](../specs/safe-writes.md)

## Context

The design gave every write task a linked git worktree and a sandbox that lets
it write only there. The two do not work together. Tested on macOS 26 with
`sandbox-exec` and git 2.36:

| Test, with writes allowed only in the task's directory | Result |
|---|---|
| Commit in a linked worktree | Fails: git writes to `.git/worktrees/` of the original repository |
| Commit in a clone, or in an APFS copy | Works |
| Write outside, directly, through a symlink, or from a child process | Blocked |
| Plant `.git/hooks/post-commit` in the clone, then commit outside the sandbox | **The hook runs outside the sandbox** |
| The same with `.git`, `.git/config` and `.git/hooks` protected | Blocked; commits still work |
| `gh auth token` | **Prints the GitHub token** |
| The same without the Keychain service and `~/.config/gh` | No token |

Allowing writes to the original `.git` would repair the worktree, but would
also let a task change the hooks and branches of the user's own checkout.

## Decision

1. A write task gets its own clone (`git clone --no-hardlinks`) under
   `~/.local/state/gofer/tasks/<id>/`. A clone has only committed files, so an
   untracked `.env` does not reach the task; an APFS copy would include it.
2. In the clone, `.git` itself, `.git/config` and `.git/hooks` are read-only.
3. The sandbox has no access to the Keychain or to `gh`'s configuration. gofer
   pushes and opens pull requests itself, outside the sandbox.
4. If the sandbox cannot be set up, the task does not run. There is no
   fallback to permissions alone, unlike the risk table assumed so far.

## Consequences

- The user's checkouts are never touched, so undo is deleting the clone.
- A clone takes more disk space and time than a worktree. For very large
  repositories a partial clone may be needed.
- `sandbox-exec` cannot be nested, so tools that start their own sandbox fail
  inside a task.
- `sandbox-exec` is deprecated. If macOS removes it, write tasks stop working
  until there is a replacement; read-only routines are not affected.
