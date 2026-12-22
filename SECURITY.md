# Security

## Reporting a problem

Please do not open a public issue for a vulnerability. Use
[Report a vulnerability](https://github.com/TangoEnSkai/gofer/security/advisories/new)
on the Security tab. If that page is not available, open an issue that only
says you have a security report, without details, and you will be contacted.

gofer is maintained by one person in their spare time. Expect a first answer
within a week. Only the latest release gets fixes; before v0.1.0, that is
`main`.

## What gofer tries to guarantee

- Unattended routines only read. No write or shell tool exists in them.
- In the REPL, every file change and shell command is shown in full and needs
  your confirmation. `--allow-writes` turns that off for one headless run.
- The Gemini key is read from the environment or the macOS Keychain. It is not
  logged, stored, or passed to commands gofer runs.
- Repositories of `exclude_owners` are never requested, and the file tools do
  not read `deny_dirs`.

## What it does not protect against

- **Shell commands you approve.** There is no sandbox yet; it is planned for
  milestone M3. An approved command can do anything your user account can.
- **Prompt injection as such.** Pull requests, comments and files can contain
  text that tries to steer the model. gofer limits what the model can do
  rather than trying to detect such text.
- **What the model provider does with the data.** See the README on the
  Gemini free tier.
