<p align="center">
  <img src="docs/assets/banner.svg" alt="gofer: runs your morning errands before you sit down" width="100%">
</p>

<p align="center">
  <a href="https://github.com/TangoEnSkai/gofer/actions/workflows/ci.yml"><img src="https://github.com/TangoEnSkai/gofer/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI status"></a>
  <img src="https://img.shields.io/github/go-mod/go-version/TangoEnSkai/gofer?logo=go&logoColor=white&label=Go&color=00ADD8" alt="Go version">
  <img src="https://img.shields.io/badge/macOS-only-9A66F2?logo=apple&logoColor=white" alt="macOS only">
  <img src="https://img.shields.io/badge/Gemini-optional-FFB020?logo=googlegemini&logoColor=white" alt="Gemini is optional">
  <a href="LICENSE"><img src="https://img.shields.io/github/license/TangoEnSkai/gofer?color=2FC387&label=license" alt="Apache 2.0 license"></a>
</p>

<p align="center">
  <a href="#-quick-start">Quick start</a> ·
  <a href="#-how-it-works">How it works</a> ·
  <a href="#-what-works-today">What works today</a> ·
  <a href="#-configuration">Configuration</a> ·
  <a href="#-safety-and-privacy">Safety</a> ·
  <a href="docs/roadmap.md">Roadmap</a>
</p>

> *gofer* (n.): an assistant who runs errands. Also: **Go**, and a nod to the gopher.

**gofer** is a small command-line agent for macOS that takes over developer
*toil*: the repetitive chores that are too small for a heavyweight coding agent
but still eat your day. Its first errand checks every pull request you have open
on GitHub and tells you which ones need you.

<p align="center">
  <img src="docs/assets/demo.svg" alt="A macOS notification says 2 PRs need action. In the terminal, gofer routine show pr-digest lists eight pull requests in five groups: needs action, may need a reply, stale risk, ready to merge, and waiting on maintainer." width="100%">
</p>

<p align="center"><sub>Real output of <code>gofer</code> for eight made-up pull requests. Only the tinted boxes are added.</sub></p>

- 🌅 **Ready before you are.** launchd runs it every weekday at 09:00. No server, no open terminal.
- 🔑 **Works without an API key.** Fixed rules sort your pull requests. Add a Gemini key and a model reads the comments too.
- 🪶 **Cheap by design.** Go code collects the facts, so a run makes one model call at most.
- 🔒 **Read-only routines.** A scheduled run has no tool that could write to GitHub, edit a file, or start a shell.

> [!NOTE]
> gofer is in early development: before v1.0.0, a minor version may break
> something. The pull request digest is ready for daily use; see
> [what works today](#-what-works-today) for the rest.

## 🚀 Quick start

You need macOS, [Go](https://go.dev/dl/) 1.21 or newer, and the
[GitHub CLI](https://cli.github.com), logged in with `gh auth login`.

**1. Install gofer**, and make sure that your shell finds it:

```sh
go install github.com/TangoEnSkai/gofer/cmd/gofer@latest
export PATH="$PATH:$(go env GOPATH)/bin"
```

Add the second line to `~/.zshrc` to keep it.

**2. Let it lead you to a first digest:**

```sh
gofer init
```

It asks which organisations gofer must **never** query, such as your employer's,
before it reads any repository. Then it shows your digest and offers to run it at
09:00 on weekdays. If your Mac is asleep at that time, it runs when the Mac wakes
up.

<details>
<summary>Without questions, for a script or a dotfiles repository</summary>

```sh
mkdir -p ~/.config/gofer
echo 'exclude_owners = ["example-corp"]' > ~/.config/gofer/config.toml
gofer routine run pr-digest --bundled
gofer routine add pr-digest --from-bundled
gofer doctor
```

`run --bundled` tries the digest without installing anything, `add` schedules it,
and `doctor` checks the setup.

</details>

`gofer routine remove pr-digest` stops it. After an upgrade, `gofer doctor` says
whether anything has to be updated.

## 📬 Reading the digest

| | Group | What puts a pull request there | What to do |
|:-:|---|---|---|
| 🔴 | **Needs action** | CI is failing or was cancelled, changes were requested, or it has conflicts | Fix it today |
| 🟡 | **May need a reply** | Someone else spoke last (only without a model, which reads the comments itself) | Check whether they asked you something |
| 🟠 | **Stale risk** | A stale label, or no activity for 14 days | Comment, ping, or close it |
| 🟢 | **Ready to merge** | Approved, and no check is failing | Merge it, or ask a maintainer to |
| 🔵 | **Waiting on maintainer** | You have done your part | Nothing |
| ⚪ | **FYI** | Drafts, and anything that could not be checked | Have a look when you have time |

It also marks what is `new` since the last digest, and says once when a pull
request was merged or closed. You get a notification when something needs action,
may need a reply, newly risks going stale, or failed.

| Command | |
|---|---|
| `gofer routine show pr-digest` | The latest digest, in colour and with links |
| `gofer routine open pr-digest` | Opens everything under "Needs action" in the browser |
| `gofer routine mute pr-digest octo-org/widgets#42` | Hides one pull request until something happens |
| `gofer routine logs pr-digest` | Recent runs. Pass a run ID to `show` to read an older digest |
| `gofer routine stats pr-digest` | Whether every scheduled run was delivered |
| `gofer routine list` | Every routine with its schedule, launchd state and last run |

A muted pull request comes back after 14 days, or as soon as someone else
comments or its CI starts to fail. Nothing changes on GitHub.

To change the time, the 14 days, or when you are notified, edit
`~/.config/gofer/routines/pr-digest.yaml` and run `gofer routine add pr-digest`
again.

### Friday review

```sh
gofer routine run weekly-review --bundled
gofer routine add weekly-review --from-bundled
```

The first command tries it, the second one schedules it for Fridays at 17:00. It
lists what was merged, opened and closed in the last seven days, and how long
merging took. Give it targets, such as 10 merged pull requests in one repository
since a date, and it counts them for you.

### For scripts and other agents

`run`, `show`, `logs`, `list` and `doctor` take `--output json`. The format has a
version and is [documented](docs/specs/json-output.md).

```sh
gofer routine show pr-digest --output json |
  jq -r '.run.items[]? | select(.category == "needs_action") | .url'
```

## 🧭 How it works

<p align="center">
  <img src="docs/assets/pipeline.svg" alt="launchd starts the routine; Go code gathers pull requests and computes signals; Gemini judges them in one call without tools, or fixed rules sort them; the result is a Markdown digest and a notification." width="100%">
</p>

Most chores are dozens of lookups and one judgement. gofer does the lookups in
plain Go, where they are fast, free and testable, and asks a model only for the
judgement. If there is no model, the digest still arrives, and says so. The
reasons are written down in [ADR-0002](docs/decisions/0002-gather-then-judge.md)
and [ADR-0008](docs/decisions/0008-signals-only-digest.md).

## 🧰 What works today

| | Feature | Status |
|:-:|---|---|
| 📬 | Scheduled digest of your open pull requests | ✅ Works, with or without a key |
| 📅 | Weekly review of what was merged, opened and closed | ✅ Works, with or without a key |
| 🧩 | JSON output of routines and `gofer doctor` | ✅ Works |
| 💬 | Interactive chat with file, search, GitHub, edit and `bash` tools; it asks before every edit and command | 🧪 Built, not yet tested with live Gemini |
| 🤖 | One-shot prompts for scripts: `gofer -p "..."`, with text or JSON output | 🧪 Built, not yet tested with live Gemini |
| 💾 | Saved sessions: `--continue` and `--resume <id>` | 🧪 Built, not yet tested with live Gemini |
| 🛠️ | Chores across many repositories, each in its own git clone, in a sandbox | 🔜 v0.2.0 |
| 🤝 | Taking chores from Claude Code or Codex as an MCP server, and handing heavy work to them | 🔜 v0.3.0 |
| 🍺 | Homebrew install and a full-screen terminal UI | 🔜 v1.0.0 |

gofer does **not** try to replace a full coding agent. It works next to one, on
the jobs that are too small for it. Dates and goals are in the
[roadmap](docs/roadmap.md).

With an API key, you can also ask it things directly:

```sh
gofer -p "summarize my open PRs"
git diff | gofer -p "write a commit message for this diff"
```

Without `-p`, `gofer` starts a chat.

## 🔧 Configuration

### API key

gofer uses the Gemini API via [Google AI Studio](https://aistudio.google.com/apikey).
The key is looked up in this order: `GEMINI_API_KEY`, `GOOGLE_API_KEY`, then the
macOS Keychain. The Keychain is recommended because scheduled routines run under
launchd, which does not load your shell profile:

```sh
security add-generic-password -s gofer -a gemini -w
gofer doctor
```

The first command asks for the key. The second one shows where gofer found it,
and never the key itself.

### Config file

Optional, at `~/.config/gofer/config.toml` (or `$XDG_CONFIG_HOME/gofer/config.toml`).
Unknown keys are rejected so that a typo cannot silently disable a setting.

```toml
model = "gemini-flash-latest"

# Directories whose contents must never be sent to the model. gofer refuses to
# start inside one, and its file tools skip them when started above one.
deny_dirs = ["~/work"]

# GitHub organisations and users whose repositories gofer must never query.
exclude_owners = ["example-corp"]

[limits]
requests_per_minute = 10
```

`deny_dirs` does not restrict commands run through the `bash` tool. Those
commands do not get gofer's API key: `GEMINI_API_KEY` and `GOOGLE_API_KEY` are
removed from their environment.

`exclude_owners` applies to searches, to every repository the `github` tool or a
routine asks for, and to responses that turn out to contain such a repository.
While it is set, `api_get` only accepts endpoints that name their owner. It does
**not** cover local clones (list those in `deny_dirs`) or commands run through
the `bash` tool: read each one before you confirm it, and remember that
`--allow-writes` runs them without asking.
`gofer doctor` shows the list in effect.

## 🔒 Safety and privacy

| Mode | Can it change anything? |
|---|---|
| Scheduled routine | No. The tools that write files or run commands are not part of the run |
| `gofer -p` | No, unless you add `--allow-writes`, which then runs edits and commands **without asking** |
| `gofer` (chat) | Yes, after you approve each edit and command |

> [!CAUTION]
> There is no sandbox yet; it is planned for v0.2.0. A command that you approve,
> or that `--allow-writes` lets through, runs with all of your own permissions.

> [!WARNING]
> With an API key, a digest sends the titles, labels, descriptions and latest
> comments of your open pull requests in **public** repositories to Gemini. The
> free tier may use them to improve Google products. Private repositories stay on
> your Mac unless you set `send_private: true` in the routine's spec
> ([ADR-0010](docs/decisions/0010-private-repositories-stay-local.md)). Without a
> key, nothing is sent to a model.

## 📚 More

- [Roadmap](docs/roadmap.md): goals, dates, and what decides whether they are met
- [The chores gofer is built for](docs/toil-tasks.md)
- [System design](docs/design.md) and [decision records](docs/decisions/README.md)
- [Contributing](CONTRIBUTING.md), and [how a release is made](docs/releasing.md)
- [Milestones](https://github.com/TangoEnSkai/gofer/milestones) and [open issues](https://github.com/TangoEnSkai/gofer/issues)

To work on gofer itself, clone the repository and run `make test`. The tests use
a scripted model and fake GitHub data, so they need no API key.

## License

[Apache License 2.0](LICENSE). gofer is built on
[Google ADK for Go](https://github.com/google/adk-go).

The runner in the banner is inspired by the
[Go gopher](https://go.dev/blog/gopher), designed by
[Renée French](https://reneefrench.blogspot.com) and licensed under
[CC BY 4.0](https://creativecommons.org/licenses/by/4.0/).
