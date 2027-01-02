# Status — EduSync AD (Go migration)

> **Updated: 1 January 2027**, checked against the code (routes in
> `internal/ui/server.go`, templates in `web/templates/`, commands in
> `cmd/edusync-cli/`).
>
> - **Every M1→M30 page has its routes and template** in the Wails/HTMX UI,
>   and is reachable from the module menu. "Wired" does not mean "validated
>   on a real AD": see the 01/01 entry for what was.
> - 5/12: M32 backup/restore delivered (backend fixes, CLI, UI with restores
>   applied at the next start) and `edusync-cli migrate --from-python`.
> - 13/12: **M31 is out of scope** (product decision: the Python version only
>   had a stub, so there is nothing to port).
> - 30/12: **the Python version is removed** from the repository; the Go version
>   replaces it. Last Python release: tag `v1.18.0`.
> - 01/01: AD test suite passed on a Windows Server 2025 test domain; sign-in,
>   departures and the update tried by hand there. First stable Go release:
>   `v2.0.0`. What comes next is in the [roadmap](ROADMAP.md).

---

## Overview

| Component | Python version (removed, tag `v1.18.0`) | Go version |
|-----------|-----------------------------|------------------------|
| **Core v1.x (M1-M11)** | ✅ Deployed (1.17.1) | ✅ Wired (UI + backend), AD tests passed on Windows Server 2025 |
| **Advanced modules (M12-M24)** | ✅ Deployed | ✅ Backend + CLI + UI pages |
| **v4.0 modules (M25-M32)** | 🚧 M32 in progress | ✅ M25-M30, M32 · ➖ M31 out of scope |
| **Foundations (T0-T2)** | ✅ Delivered | ✅ Config, crypto, models, audit, AD pool, CLI, Wails UI, AD cache |

---

## Core v1.x (batch A)

| Module | Feature | Go status (UI routes) |
|--------|---------|-----------------------|
| **M1** | Account creation / arrivals | ✅ `/app/users` import · simulate · execute |
| **M2** | Migration / restructuring | ✅ `/app/migration` plan · simulate · execute |
| **M3** | Departures | ✅ `/app/departs` simulate · execute · archive OU · confirmed planned deletions |
| **M4** | Password reset | ✅ `/app/password` simulate · execute |
| **M5** | AD explorer | ✅ `/app/explorer` search · tree · actions on accounts |
| **M6** | CSV/PDF export | ✅ `/app/export` csv · pdf · photo board |
| **M7** | Action log | ✅ `/app/audit` + filters |
| **M8** | Global settings | ✅ `/app/parametres` accounts · passwords · appearance |
| **M9** | LDAPS/LDAP connection | ✅ BindPassword, LDAP fallback, UI errors |
| **M10** | Built-in updates | ✅ `/app/updater` check · install |
| **M11** | Simulation mode | ✅ simulate before execute on write modules |

**Legend**: ✅ Wired · 🔨 Partial · ⬜ Missing

---

## Advanced modules (M12-M24), batch B

All have an `internal/…` backend, a tested CLI command and a UI page:
photos (M12), profiles (M13), logon scripts (M15),
logon hours (M16), home folders (M17), class spaces (M18), m365 (M19),
exchange (M20), rds (M21), advanced I/O (M22), group templates (M23),
labels (M24).

Disk quotas (M14) were removed: they live on the file server (FSRM), and
Active Directory refuses a quota attribute on a user account.

A group template can save a roaming profile and a home folder for its OU (or a
general home folder). They are written on every account created there, from the
UI, the REST API or the portal. The home folder itself is not created: that is
up to the file server.

---

## v4.0 modules (M25-M32), batch C

| Module | Python status | Go status |
|--------|---------------|-----------|
| M25 Multisite | ✅ | ✅ Backend + CLI + UI |
| M26 RBAC (delegation) | ✅ | ✅ Backend + CLI + UI |
| M27 Self-service portal | ✅ | ✅ Backend + CLI + UI |
| M28 REST API + webhooks | ✅ | ✅ Backend + CLI + UI |
| M29 AI assistant | ✅ | ✅ Backend + CLI + UI |
| M30 Compliance & security | ✅ | ✅ Backend + CLI + UI |
| M31 DFS/IIS/WebDAV/FTP | ⚠️ Skeleton only (`core/dfs/topology.py` returns fixed values, `TODO`s) | ➖ Out of scope |
| M32 Backup/restore | 🚧 In progress | ✅ Backend + CLI + UI (`/app/backup`) |

The Python code of M31 was a stub: there is no behaviour to port.

---

## Cross-cutting

| Item | Go status | Note |
|------|-----------|------|
| Encrypted multi-profile config | ✅ | Python ↔ Go round trip tested |
| AES-256-GCM compatible crypto | ✅ | Interoperability vector OK |
| Domain models + SQLite audit | ✅ | Same schema as Python |
| AD pool (TLS, SASL/GSSAPI) | ✅ | `internal/ad/pool.go` |
| CLI (5 cross-compiled targets) | ✅ | 9.5 MB stripped |
| Wails v3 UI + HTMX/Alpine/Tailwind | ✅ | Login, dashboard, module menu, theme, fr/en i18n |
| Samba AD testutil (container) | ✅ | `task ad:start`, manual |
| Python → Go data migration | ✅ | `edusync-cli migrate --from-python` (read-only validation, encrypted safety backup, migrations, `--dry-run`) |
| SQLite AD cache (T2) | ✅ | `/app/ad-cache`, CLI `ad-cache` |
| Role checks (RBAC) on UI routes | ✅ | Every admin route is wrapped in `exiger` (#34) |

---

## Build metrics (Linux amd64, Go 1.27.2)

| Criterion | Target | Actual (14/10) |
|-----------|--------|----------------|
| `gofmt -l cmd internal web` | Empty | ✅ Empty |
| `go vet ./...` | Green | ✅ Green |
| `go test ./...` | Green | ✅ Green (13/12) |
| CLI cross-build | 5 targets | ✅ 5 targets in one command |
| CLI size | 8-12 MB | ✅ 9.5 MB |
| Desktop size (Windows) | No target (#117) | 23 MB, 9 MB installer |
| CI (Go) | Green | ✅ |

---

## Next steps

Latest alpha: `v0.1.0-alpha.9`. What is left is in [`ROADMAP.md`](ROADMAP.md).

---

## Links

- [Roadmap](ROADMAP.md)
- [Go architecture](ARCHITECTURE.md)
- [AD test environment](AD_TEST_ENV.md)
