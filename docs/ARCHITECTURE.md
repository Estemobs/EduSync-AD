# Architecture — EduSync AD (Go version)

> Target of the migration described in `ROADMAP_GO_MIGRATION.md`.
> This document describes **what exists**. Any difference with the code is a
> bug to fix, here or in the code.

## 1. Principles

1. **A single AD operation = `Validate() → Simulate() → Execute() → Audit()`**.
   Simulation mode is the default path, not an option added afterwards: no AD
   write can bypass the preview.
2. **The core is UI-agnostic**: `internal/*` depends on no interface. The
   desktop application (Wails), the CLI and the API share the same packages.
3. **Compatibility with 1.x data (Python, removed)**: `config.json`,
   `secret.key` and `journal.db` keep their format, so that
   `edusync-cli migrate --from-python` works. Tests guarantee it.
4. **Append-only log**: undeniable traceability, no deletion API.
5. **No needless dependency**: stdlib first; `modernc.org/sqlite` (without CGO)
   and `wails/v3` are the main exceptions.

## 2. Flow of a UI request

```
Browser (Wails WebView)
   │  fetch / HTML + HTMX
   ▼
cmd/edusync-ad  ──►  internal/ui (http.Handler)
                        │  resolves the route, the session, the language
                        │  builds PageData
                        ▼
                   web/templates/*.html  (html/template, //go:embed)
                        │  {{tr .Langue "key"}}  → internal/ui/i18n.go
                        ▼
                   HTML (HTMX fragments for 422 errors)
   │
   ▼
internal/audit  ←  each significant action is logged
internal/config ←  theme / language persisted in config.json
```

Points worth noting:

- **Everything works without JavaScript**: plain HTML forms are usable; HTMX
  only brings inline errors and `HX-Redirect` redirects.
- **Two state mechanisms**: the authentication session (`edusync_sid` cookie,
  in memory, 12 h) and the display preferences (cookies + `config.json`,
  readable by Python).
- **Security**: `HttpOnly` + `SameSite=Strict` cookie, redirects reduced to the
  local path (no open redirect), systematic escaping (`html/template`), form
  input validated on the server.

## 3. Packages

| Package | Responsibility | Dependencies |
|---|---|---|
| `internal/models` | Domain types (User, Group, OU, policies, log entry) | — |
| `internal/config` | `config.json`, `platformdirs` paths, atomic write | `models` |
| `internal/crypto` | AES-256-GCM, `secret.key` 0600, same format as Python | — |
| `internal/audit` | Append-only SQLite, same schema as Python, filters | `models`, `config` |
| `internal/ui` | Routes, sessions, i18n, template rendering | `audit`, `config`, `models`, `web` |
| `web` | HTML templates + embedded assets (`//go:embed`) | — |
| `internal/ad` | LDAP/LDAPS/GSSAPI connection pool, reads and writes on the directory | — |
| `cmd/edusync-ad` | Wails window, mounting of the UI server | `internal/ui` |
| `cmd/edusync-cli` | Scripts, CI, AI: JSON output | `audit`, `config` |

## 4. Data formats inherited from Python

| Data | Format | Guarantee |
|---|---|---|
| `config.json` | UTF-8 JSON, French `snake_case` keys, indent 2, `ensure_ascii=False` | `internal/config`: round-trip test on a file produced by Python |
| `secret.key` | 32 raw bytes, mode 0600 | `internal/crypto`: Python → Go interoperability vector |
| Encryption | `base64(nonce(12) ‖ AES-256-GCM)` | same |
| `journal.db` | SQLite, tables `actions` + `pending_deletions`, same columns and same `ALTER TABLE` | `internal/audit`: schema test |

Path (`platformdirs` equivalent):

- Linux: `~/.config/EduSyncAD`, `~/.local/share/EduSyncAD`, `~/.cache/EduSyncAD`
- macOS: `~/Library/Application Support/EduSyncAD`, `~/Library/Caches/EduSyncAD`
- Windows: `%APPDATA%\EduSyncAD`, `%LOCALAPPDATA%\EduSyncAD`

## 5. Concurrency

- One `http.Handler` per application: requests arrive in goroutines; access to
  the session table is protected by a `sync.Mutex`.
- SQLite is opened on a **single connection** (`SetMaxOpenConns(1)`) with
  `busy_timeout(5000)`: same model as `sqlite3.connect` in Python, and
  compatible with a Python application still open on the same file.
- AD connections go through the pool of `internal/ad/pool.go`.

## 6. Extension points

| Need | Where |
|---|---|
| New page | `web/templates/x.html` + route in `internal/ui` + i18n keys |
| New CLI command | `cmd/edusync-cli/<file>.go` + `run()` |
| New AD action | `internal/ad` with `Validate → Simulate → Execute → Audit` |
| New module | dedicated package + page + CLI command + tests first |
| Go ⇄ JS calls | `wails3 generate bindings` (left out of the starter kit on purpose) |

## 7. Tests

- **Unit** (`go test ./...`): no external dependency, paths redirected to
  `t.TempDir()`.
- **HTTP** (`internal/ui`): `httptest` on the real `http.Handler`, in normal
  navigation **and** with HTMX requests.
- **AD integration**: `//go:build integration` + `internal/testutil` against the
  Samba container (`docs/AD_TEST_ENV.md`).
