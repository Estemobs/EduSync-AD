# EduSync AD — Context for the AI

> Context file: read it **before** any change. Conventions, commands, rules
> and reusable prompts.
> Roadmap: `ROADMAP_GO_MIGRATION.md` and `docs/ROADMAP_python_v1.md`
> (original functional scope).

## Overview

**Go / Wails v3** application: `cmd/`, `internal/`, `web/`.

The Python / PyQt6 version (1.x) was removed on 30/12/2026 and replaced by the
Go version. Last release: tag `v1.18.0`, where its code can still be read
(`git show v1.18.0:src/edusync_ad/...`). Comments and sheets that mention
`src/edusync_ad/` or `core/*.py` refer to that tag.

## Commands

```bash
task --list            # all commands
task dev               # starts the desktop application (Wails v3)
task test              # Go tests
task lint              # gofmt (read-only) + go vet
task fmt               # gofmt -w
task build             # local binaries in bin/
task build:all         # cross-build → dist/ (5 CLI targets + desktop)
task web:css           # rebuilds Tailwind (result committed)
task ad:start          # Samba test AD in a container (docs/AD_TEST_ENV.md)
task cli -- paths --json   # Go CLI
```

Without `task`: `go test ./...`, `go vet ./...`, `gofmt -l cmd internal web`.

## Golden rules (never break them)

1. **No data loss for 1.x users**: never break
   `edusync-cli migrate --from-python`.
2. **`Validate() → Simulate() → Execute() → Audit()`** for every AD write.
   Simulation mode is not an option: it is the default path.
3. **LDAPS first** (636); the LDAP fallback (389) must show an explicit
   warning.
4. **Append-only log**: `internal/audit` exposes neither deletion nor update,
   and the schema stays the 1.x one.
5. **No secret in clear text**: AD passwords never persisted, AES-256
   encrypted vault, key files in 0600.
6. **Strict compatibility with the 1.x (Python) files**:
   - JSON keys in **French** `snake_case` (identical to `AppConfig.to_dict()`);
   - identical encryption format: `base64(nonce(12) ‖ AES-256-GCM)` with a raw
     32-byte key in `secret.key` (`internal/crypto`);
   - paths identical to `platformdirs` (`internal/config`);
   - identical SQLite schema for the log (`internal/audit`).
7. **stdlib first**: a Go dependency must be justified (today:
   `modernc.org/sqlite` without CGO, `wails/v3` for the UI).
8. **Tests first**: write the test before the implementation, and make it
   impossible to satisfy without the real implementation (no test that only
   checks that a comment exists).
9. **Nothing is left red**: `gofmt` + `go vet` + `go test ./...` pass before
   every commit.

## Go architecture

```
cmd/edusync-ad/      desktop application (Wails v3, embedded HTML+HTMX UI)
cmd/edusync-cli/     CLI for scripts, CI and AI (JSON output)
internal/models/     domain types (mirror of the Python dataclasses)
internal/config/     config.json, platformdirs paths, atomic write
internal/crypto/     Python-compatible AES-256-GCM (secret.key)
internal/audit/      append-only SQLite log, schema shared with Python
internal/ui/         HTTP server, templates, fr/en i18n, sessions
web/                 HTMX templates + assets (embedded with //go:embed)
tests/integration/   AD integration tests (Samba container)
```

### Add a page (HTMX)

1. `web/templates/<page>.html` with `{{define "content"}} … {{end}}`;
2. route in `internal/ui/server.go` → `routes()` (`GET /x`, `POST /x`);
3. i18n keys in `internal/ui/i18n.go` (**French AND English**);
4. model in `PageData` if needed;
5. HTTP integration test in `internal/ui/server_test.go`
   (`demander(...)` simulates a form or an HTMX request).

Do not forget `task web:css` when new Tailwind classes are used.

### Add a log entry

```go
entree := nouvelleEntree("action", compte, resultat, detail)
entree.Utilisateur = operateur   // or empty → session context
entree.Domaine     = domaine
_ = s.journal.Record(entree)     // never a Delete nor an UPDATE
```

## Tests

- **Go**: `go test ./...` — packages `internal/*`, `cmd/*` (no network, no
  container needed, paths redirected to `t.TempDir()`).
- **Real AD**: `task ad:start` then `AD_TEST=1 go test ./internal/ad/...`
  (Samba AD DC container, `docs/AD_TEST_ENV.md`) — base delivered
  (`internal/testutil`, `tests/integration/`); the full campaign starts
  **after the alpha** (see priority 3 of the roadmap).
- **Benchmarks**: `go test -bench=. ./internal/...`.

## Status of the migration

The up-to-date status is in `docs/STATUS.md`; the history and the detailed
plan are in §0 of `ROADMAP_GO_MIGRATION.md`. The `task lint && task test` loop
stays mandatory for every delivery.

## Reusable prompts

Templates to paste into a session: `docs/prompts.md`.
