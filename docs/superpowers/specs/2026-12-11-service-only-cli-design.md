# infish — service-only CLI (design)

## Intent

An agent gets one thing from the human: a service name. The CLI resolves that
name to the target the human bound in `infish ui` and can read only that
project/environment/folder. Nothing in the CLI lets an agent name another
project, environment or folder.

## CLI surface (replaces the old command set)

```text
infish <service>              # all secrets of the bound target: JSON (default) or --table
infish <service> <KEY>        # one value as plain text (masked when the key is masked)
infish <service> --export     # dotenv lines of the bound target
infish ui [--addr ADDR] [--no-open]
infish --help
```

Flags: `--table`, `--no-values`, `--export` (with no key).

Removed: `projects`, `envs`, `folders`, `secrets`, `get`, `export` as commands;
`--curl`, `--curl-file`, `-s/--service`, stdin input, `--path`, `--recursive`.
There is no way to point the CLI at another target.

## Behaviour

- The service name must exist (`curls/infish/<service>.curl`) and be bound
  (`<service>.json` with project + environment). Otherwise exit 2 with a message
  telling the human to configure it in `infish ui` — not a hint about projects or
  environments.
- Target comes only from the config: project, environment, `path` default `/`.
- Values are masked per the existing rule: a prefix and suffix stay visible and
  the middle becomes one asterisk per hidden rune, so the masked text keeps the
  value's length. Applies to listing, single key and export.
- Unknown key: exit 1, `secret not found`.
- `--no-values`: listing without values; rejected with a key or `--export`.
- Audit line: `{"cmd":"read","service":"...","status":200,"ms":12}` — no project,
  environment, path or value. Keeps the target unreadable from stderr.
- Exit codes: 0 ok, 1 runtime/API/not found, 2 usage.

## Why

- Isolation: a bound service cannot be widened by arguments. Re-binding is a
  human action in the UI.
- Simplicity: an agent never needs to learn Infisical's project/environment
  vocabulary. It knows a name and keys.
- Masking stays enforced on every output path the CLI has.

## Non-goals

- Isolation from the raw cURL: the human can still copy one; that is their
  action, not an agent capability exposed by the CLI.
- Per-key access control beyond masking.
- Keeping the old command set for compatibility.

## Tests

- Listing and single-key reads use the bound target; request path and query
  assert the bound project/environment/path.
- Masked keys are masked in listing, single read and export; `--no-values` hides
  values; `--export` with a key, and `--no-values` with `--export`, are usage
  errors.
- Missing service, unbound service, corrupt config: exit 2 with the UI hint.
- Unknown key: exit 1.
- Audit line has service/status/ms only (no project, env, path, value).
- `ui` still delegates to `ui.Serve`.
