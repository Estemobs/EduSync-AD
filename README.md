<div align="center">

<img src="docs/images/logo.png" alt="EduSync AD" width="120">

# EduSync AD

**Active Directory lifecycle management — without ever opening a Microsoft console.**

CSV import → accounts created. Restructuring → accounts moved. Departure → account archived.
In a few clicks, not in PowerShell.

📖 [User guide](docs/guide_utilisateur.md) · 📥 [Download the latest version](../../releases/latest) · 🗺️ [Go roadmap](ROADMAP_GO_MIGRATION.md) · 📊 [Status](docs/STATUS.md)

</div>

---

## What it looks like

**1. Import a CSV file and check every account before anything is written.** An account that already exists is flagged and left out.

<img src="docs/images/csv-import.png" alt="Import simulation: five rows read from a CSV file with editable usernames, emails, passwords and groups, one flagged as already existing" width="800">

**2. Create the accounts and read the result line by line.**

<img src="docs/images/import-result.png" alt="Import result: four accounts created, one failure with its reason" width="700">

**3. Browse and search the directory.**

<img src="docs/images/ad-explorer.png" alt="AD Explorer: tree of organisational units on the left, search results on the right" width="800">

**4. Every action is logged.**

<img src="docs/images/dashboard.png" alt="Dashboard: connection state, number of log entries and recent actions" width="800">

Pictures taken on a test domain with made-up accounts.

---

## Who is it for?

| Profile | Typical use cases |
|--------|---------------------|
| **School network admin** | Start of the school year with 1,500 students, class changes at year end, one-off departures, password reset for a whole class |
| **Small business / local authority admin** | Staff onboarding and offboarding, OUs per department or team, helpdesk delegation, GDPR compliance |
| **MSSP / integrator** | Several customers (multisite), standard deployment, central audit, reusable templates |

> **Not only for education**: the "first name / last name / team" logic applies to any
> hierarchical structure (department, team, project, site): just rename "class" to "team" in the UI.

---

## Key features

### Full lifecycle (v1.x — deployed)

| Module | Description |
|--------|-------------|
| **Account creation / arrivals** | CSV import, automatic username/password/mail generation, duplicate resolution, check of existing AD accounts, CSV export ready to print as labels |
| **Migration (restructuring)** | From CSV (first name/last name/team) or from the interface (OU selection), AD move + automatic groups, lookup by first and last name |
| **Departures** | Immediate disable, or archiving + scheduled purge (configurable delay, 30 days by default) |
| **Password reset** | By OU, AD group or CSV, separate policies (students/staff), forced change at next sign-in |
| **AD Explorer** | OU/group tree, single central panel (users + groups + sub-OUs), full right-click menu (edit, move, password, groups, delete), live search |
| **Export (CSV / PDF labels)** | OU selection with or without sub-OUs, selectable fields (including remembered passwords), Avery L7160/L7163 PDF, QR codes, pastel colours |
| **Action log** | Filters by date/type/result/domain/operator, CSV export, local SQLite storage (append-only) |
| **Simulation mode** | Every AD write = a preview that can be edited before validation |

### Security and operations

- **LDAPS by default** (port 636), explicit LDAP fallback with a warning, custom CA certificate
- **Local AES-256 password vault** (admin machines), never on the AD
- **Built-in updates**: check, download, installation, automatic restart, checksum verification
- **Encrypted configuration** (domain, user) through `platformdirs` + AES

### Available (v4.0 — delivered)

- **Advanced labels**: WYSIWYG editor, badges/cards, A4/A3 photo directory, sending a label by mail
- **Multisite**: several AD domains/forests managed from one instance (encrypted profiles, site selector, log per domain)
- **Delegated administration (RBAC)**: 5 roles, scopes per OU/group, a guard on each AD write, log filtered by operator
- **Self-service portal for students and parents**: password reset with a mailed code, username/mail lookup, account request with admin approval (stdlib web server, no external dependency)
- **REST API + webhooks**: integration with school information systems (PRONOTE, etc.), external notifications (Teams, Slack, mail, GIS), two-way synchronisation
- **AI / assistant**: anomaly detection (duplicates, orphan accounts), year-end clean-up suggestions, "smart" username generation, log analysis → security recommendations
- **GDPR compliance** (report, right to erasure, encrypted exports)
- **Admin MFA, single session, fine-grained password policies (PSO), signed exports**
- **Backup and restore** (ZIP backup, 1-click restore, vN→vN+1 migration)

---

## Requirements

- A reachable Active Directory (Windows Server 2012 → 2025)
- An account allowed to create and change users (targeted OU delegation recommended)
- Nothing to install on the admin workstation (Windows/Linux binaries provided)

---

## Quick installation

```bash
# Windows 10/11
EduSyncAD-Setup.exe
# → Start menu/desktop shortcuts, standard uninstall from Windows Settings

# Linux (GTK 4 and WebKitGTK 6.0 required)
tar -xzf edusync-ad-linux-amd64.tar.gz && ./edusync-ad
```

---

## Connection

| Field | Example |
|-------|---------|
| Domain | `entreprise.local` or `lycee-victor-hugo.fr` |
| Controller | `dc01.entreprise.local` or `10.0.0.5` |
| User | `admin` (or `ENTREPRISE\admin`) |
| Password | *Never stored* |

The **encrypted LDAPS** connection is tried first, with an automatic fallback to LDAP (port 389) when it is not available.
If the controller uses a certificate issued by an internal authority (the usual case), see the [troubleshooting section of the guide](docs/guide_utilisateur.md#11-troubleshooting--ldaps-certificate-error).

---

## CSV format

```csv
first_name;last_name;class;ou;email
Sophie;Adams;Year 7A;OU=Year 7A,OU=Students,OU=School,DC=school,DC=local;
Thomas;Baker;Year 7A;OU=Year 7A,OU=Students,OU=School,DC=school,DC=local;
```

- Only `first_name` and `last_name` are required. Without `ou`, the organisational unit comes from `class`.
- The separator is `;` or `,`, and the encoding UTF-8 or Windows-1252.
- The French column names of the 1.x files (`prenom`, `nom`, `classe`) still work.

See the [user guide](docs/guide_utilisateur.md) for the other files.

---

## Build from source

```bash
# Requirements: Go 1.27+, Task (go install github.com/go-task/task/v3/cmd/task@latest)
# Linux: GTK 4 and WebKitGTK 6.0 (development packages)
git clone <repository-url>
cd EduSync-AD
task --list          # all commands
task dev             # desktop application
task cli -- paths --json
task lint && task test
task build:all       # cross-build → dist/ (5 CLI targets)
```

---

## Coming from version 1.x (Python)

The Go version (alpha) replaces the Python version, which is no longer developed.
Its last release is `v1.18.0`. To bring over the configuration and the log:

```bash
edusync-cli migrate --from-python --dry-run   # checks without writing anything
edusync-cli migrate --from-python
```

📖 [Roadmap](ROADMAP_GO_MIGRATION.md) ·
[Architecture](docs/ARCHITECTURE.md) ·
[Status](docs/STATUS.md) ·
[`CLAUDE.md`](CLAUDE.md) / [`AGENTS.md`](AGENTS.md) (AI context)

---

## Documentation

| Document | Description |
|----------|-------------|
| [Status](docs/STATUS.md) | Quick view of the real progress (modules, tests, build, next action) |
| [Go architecture](docs/ARCHITECTURE.md) | Architecture, UI flow, packages, formats inherited from 1.x |
| [AD test environment](docs/AD_TEST_ENV.md) | Samba AD DC in a container (LDAPS, Kerberos, DNS, GPO, PSO) |
| [User guide](docs/guide_utilisateur.md) | Full v1.x manual (modules, connection, troubleshooting) |
| **Go migration** | |
| [Migration summary](docs/migration/README.md) | 3 priorities, phases, acceptance criteria, risks |
| [Phase 0 + core M1-M11](docs/migration/01-core.md) | Foundations + end-to-end wiring (batch A) |
| [Advanced modules M12-M24](docs/migration/02-modules-avances.md) | Photos, profiles, scripts, M365, Exchange, RDS, T2 cache (batch B) |
| [v4.0 modules M25-M32](docs/migration/03-modules-v4.md) | Multisite, RBAC, portal, API, AI, compliance, backup (batch C) |
| [Windows/Linux alpha](docs/migration/04-alpha.md) | InnoSetup packaging, AppImage, auto-update, checklist |
| [Post-alpha test campaign](docs/migration/05-tests.md) | Samba integration, Playwright e2e, benchmarks, coverage |
| **Modules (detailed sheets)** | `docs/modules/MXX-*.md`: one sheet per module (goal, Python reference, Go work, validation) |
| **Python v1.x (history, removed)** | |
| [Features](docs/python/FEATURES.md) | Full scope M1-M32 + foundations T0-T2 |
| [Real status](docs/python/STATUS.md) | Status checked in the code, known test debt |
| [Missing tests](docs/python/TEST_GAPS.md) | Gaps to fill in Go (M26-M32, error scenarios, performance) |

---

## License

MIT: free to use, change and distribute, commercial use allowed.
