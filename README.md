# infish

Read-only Infisical secrets from a cURL copied out of the Infisical web UI.

Built like `portsh`/`doksh`/`doklog`/`pinhole`: the tool replays a request you
copied from your own logged-in browser. It only sends `GET` to a fixed endpoint
allowlist on the host in that cURL, so it can read but never change anything.
Edits happen in the web UI.

## Usage

```sh
xclip -selection clipboard -o | infish projects
xclip -selection clipboard -o | infish secrets <project> prod
xclip -selection clipboard -o | infish get <project> prod DB_URL

infish --curl-file request.curl envs <project>
infish -s api secrets <project> prod   # stored curls/infish/api.curl
infish ui                          # loopback editor + read-only secret browser
```

Output is JSON by default; add `--table` for humans. `infish --help` prints the
full reference (input modes, commands, flags, output, exit codes, agent notes).

A stored service can be **bound** to a project/environment/path in `infish ui`
(dropdowns fetched through its cURL), so the CLI can omit them:

```sh
infish -s api secrets
infish -s api get DB_HOST
```

Keys marked **masked** in the same UI show a prefix/suffix mask in every CLI
output (`sk-a***wxyz`, or `***` for short values); `export` writes that masked
form. The real value is visible only in `infish ui`. Explicit arguments and
`--path` still override the binding.

## Read-only by construction

- Only `GET`, only the endpoints listed in the design doc, only the cURL's host.
- Redirects not followed.
- Token, cookies and `refreshToken` never printed and never written to the audit
  line on stderr.
- `infish ui` browses projects, environments, folders and secrets through a
  stored cURL using the same client and allowlist; it never renders the cURL and
  can only read.
- This is accident prevention, not a security boundary. The copied session has
  your account's privileges. Use an Infisical account with a Viewer role if the
  boundary matters.

Agent skill: `skills/infish/SKILL.md`. Install with
`cp -r skills/infish ~/.config/opencode/skills/`.

Design: `docs/superpowers/specs/2026-12-11-infisical-readonly-cli-design.md`.

## Build

```sh
make build   # bin/infish
make test
```
