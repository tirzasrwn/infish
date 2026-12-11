# infish

Read-only Infisical secrets from a cURL copied out of the Infisical web UI.

Built like `portsh`/`doksh`/`doklog`/`pinhole`: the tool replays a request you
copied from your own logged-in browser. It only sends `GET` to a fixed endpoint
allowlist on the host in that cURL, so it can read but never change anything.
Edits happen in the web UI.

## Usage

```sh
infish my-api              # all secrets of the bound target
infish my-api DATABASE_URL # one value
infish my-api --export     # dotenv
infish my-api --table
infish ui                         # human: services table, target + masking page
```

Output is JSON by default; add `--table` for humans. A read prints only its
result; set `INFISH_AUDIT=1` to also get the one-line JSON audit on stderr. `infish --help` prints the
full reference.

The CLI only knows a **service name**. Which project, environment and folder it
reads is bound by the human in `infish ui`; there is no argument to point it
elsewhere, and the audit line shows only the service name.

A stored service is **bound** to a project/environment/path in `infish ui`: the
services list is a table, and each row opens one page with the target selectors,
the secrets table and a mask checkbox per key. The CLI reads only that target.

Keys marked **masked** in the same UI show a prefix/suffix mask in every CLI
output (`sk-a****wxyz`, same length as the value); `export` writes that masked
form. The real value is visible only in `infish ui`.

## Read-only by construction

- Only `GET`, only the endpoints listed in the design doc, only the cURL's host.
- Redirects not followed.
- Token, cookies and `refreshToken` never printed and never written to the audit
  line on stderr.
- `infish ui` reads projects, environments, folders and secrets through a stored
  cURL using the same client and allowlist; it never renders the cURL and can
  only read.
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

## License

GNU General Public License v2.0. See [LICENSE](LICENSE).
