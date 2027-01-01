# User guide — EduSync AD

**Version 1.1**

EduSync AD manages the life cycle of user accounts in an Active Directory. It is
made for the network administrators of schools.

> This manual was written for version 1.x. The principles are the same in the Go
> version (2.x), but some screens, labels and CSV formats differ: when in doubt,
> follow the help shown on the screen itself.

---

## Contents

1. [First connection](#1-first-connection)
2. [Module 1 — Account creation / Arrivals during the year](#2-module-1--account-creation--arrivals-during-the-year)
3. [Module 2 — Class migration](#3-module-2--class-migration)
4. [Module 3 — Departures](#4-module-3--departures)
5. [Module 4 — Password reset](#5-module-4--password-reset)
6. [Module 5 — AD Explorer](#6-module-5--ad-explorer)
7. [Export (CSV / labels)](#7-export-csv--labels)
8. [Action log](#8-action-log)
9. [Global settings](#9-global-settings)
10. [Self-service portal (M27)](#10-self-service-portal-m27)
11. [Troubleshooting — LDAPS certificate error](#11-troubleshooting--ldaps-certificate-error)

---

## 1. First connection

The connection screen appears at startup.

| Field | Description | Example |
|-------|-------------|---------|
| Domain name | Full DNS name of the domain | `lycee-victor-hugo.local` |
| Domain controller | IP address or name of the AD server | `10.0.0.5` |
| Username | Administrator account of the domain | `admin` |
| Password | Password of the account (never stored) | — |

The coloured indicator shows the state of the connection:
- **Red** — Disconnected
- **Orange** — Connecting
- **Green** — Connected

The encrypted **LDAPS** connection (port 636) is tried first. If it is
unavailable, the application falls back to unencrypted LDAP with a warning.

Tick **Remember the connection** to save the domain and the username (encrypted
with AES-256). The password is never kept.

### LDAPS certificate verification

Two more fields control how the certificate presented by the domain controller
over LDAPS is validated:

| Field | Role |
|-------|------|
| **Verify the controller certificate over LDAPS** (ticked by default) | Checks that the certificate is valid and really belongs to the controller — protects against traffic interception. |
| **CA certificate (optional)** | Path to the root certificate of the authority that issued the controller certificate (`.pem`/`.crt` file), with a **Browse…** button. |

If the connection fails with a message saying that the certificate presented by
the domain controller over LDAPS could not be validated, see the section
[11. Troubleshooting — LDAPS certificate error](#11-troubleshooting--ldaps-certificate-error).

### Top bar

Once connected, the top bar stays visible on every page:

- **Connection indicator** (domain, LDAPS/LDAP protocol)
- **🐞 Report a problem**: opens your browser on a pre-filled GitHub issue
  (version, system, last lines of the application log) — nothing is sent
  automatically, you read it again and click "Submit" yourself.
- **⟳ Updates**: checks for a new version and installs it
- **Version number** — with the suffix `-win` or `-lin` depending on whether you
  use the Windows or the Linux version, to tell them apart at a glance.

---

## 2. Module 1 — Account creation / Arrivals during the year

**Typical use**: create the student or staff accounts, at the start of the year
from an export of your school management software (PRONOTE, etc.), or one by one
for an arrival during the year.

### Workflow

**Step 1 — Import the CSV file**

Click **Choose a CSV file…** and select your file. A preview of the first 5 rows
is shown so that you can check it.

Expected format (separator `;` or `,`) — **two ways to target the OU, do not mix
them**:

```
prenom;nom;classe
Thomas;Martin;3emeA
```

or, if you already know the full AD path:

```
prenom;nom;ou
Thomas;Martin;OU=3emeA,OU=Eleves,DC=lycee,DC=local
```

The column names are in French, like the exports of French school software:
`prenom` = first name, `nom` = last name, `classe` = class.

**Required** columns: `prenom`, `nom`.
**Optional** columns: `classe` **or** `ou` (one of the two, not both — see
below), `email_perso`, `date_naissance`, `numero`.

> ⚠️ **Common trap**: on the mapping screen, the `ou` column expects a **full AD
> path** (`OU=...,DC=...`), never a simple class name. If your file only has a
> `classe` column (the most common case), map it to the **`classe`** field and
> leave **`ou`** on **"(unused)"**. If you map `ou` to your `classe` column by
> mistake, the creation would fail with `noSuchObject` — the application now
> detects this case and says so clearly in the table instead of failing without
> an explanation.

If your headers are different, use the mapping drop-down lists to match each
column.

**Step 2 — Choose the account type and the identifier format**

- **Type**: Student or Staff (decides the password policy)
- **Format**: choose a predefined format or enter your own

Predefined formats: `prenom.nom`, `p.nom`, `pnom`, `nom.pp`, `prenomNom`,
`NomPrenom`, etc.

Custom format with variables:

| Variable | Result (Thomas Martin) |
|----------|------------------------|
| `{P}` | `thomas` |
| `{N}` | `martin` |
| `{p1}` | `t` |
| `{p2}` | `th` |
| `{n3}` | `mar` |
| `{AN}` | `25` |
| `{ANNEE}` | `2025` |

Example: `{p1}{p2}.{N}` → `th.martin`

A live preview (Thomas Martin) is shown to the right of the field.

**Step 3 — Generate the preview**

Click **Generate the preview**. For each row, the table shows: identifier, full
name, password, email address, target OU, class group, status.

- **Resolved duplicates** are flagged (⚠ Duplicate resolved) — the rule chosen in
  the settings was applied automatically.
- An automatic check in the AD detects whether an account with the same first and
  last name already exists in the target OU (⚠ AD duplicate) — useful both at the
  start of the year and for an arrival during the year in a class that already
  has students. The row is then skipped.
- You can **edit** each identifier and password by double-clicking the cell.

**Step 4 — Confirm**

Click **Confirm**. The tool creates the accounts in the AD and then offers a CSV
export with: first name, last name, identifier, clear-text password, email
address. This file is meant to be printed and handed out.

---

## 3. Module 2 — Class migration

**Typical use**: move from 4ème A to 3ème A at the end of the school year.

Two modes are available (tabs):

### With a CSV file

Expected format — **plain first name, last name and class names**, no AD path to
know or type:
```
prenom;nom;classe_source;classe_destination
Thomas;Martin;4emeA;3emeA
```

`classe_source` and `classe_destination` are resolved automatically to full OUs:
with the **Classes parent OU** setting if it is set, otherwise from the root of
the connected domain (see [9. Global settings](#9-global-settings)). The student
is then found by first and last name in the resolved source OU — no AD identifier
to know.

Other common column names are recognised for `classe_source`/`classe_destination`:
`ancienne_classe`/`nouvelle_classe`, `classe_actuelle`/`nouvelle_classe`.
Otherwise, match them by hand in the mapping.

1. Import the CSV file
2. Check the column mapping
3. Click **Resolve in the AD** — users that are not found are flagged
4. Click **Confirm the migration**

### With the interface

Without a CSV file, choose directly in the drop-down lists (filled from the AD, no
path to type):
- **Source OU**: where the accounts are now
- **Target OU**: where they go

Click **Refresh the OU list** if a new OU does not appear yet, then **Load the
users of the source OU** to list every account of the OU, and **Confirm the
migration**.

### What the migration does

- Moves each user to the target OU
- If the **automatic class groups** are enabled in the settings: removes the user
  from the group of the source OU and adds them to the group of the target OU
  (creates the group if needed)
- Users that are not found give a warning without blocking the others

---

## 4. Module 3 — Departures

**Typical use**: process the students or staff who leave the school.

### Modes

| Mode | What happens |
|------|--------------|
| **Immediate disable** | Removes the user from all their groups and disables the account (it stays in the AD) |
| **Scheduled deletion** | Removes the user from their groups, moves them to the archive OU, and schedules the deletion after the configured delay |

### Workflow

1. Import a CSV file — two formats are possible:
   - **`prenom;nom`** (recommended, no AD identifier to know) — search by name in
     the whole directory.
   - **`identifiant`** — if you already have the AD identifiers (exact search,
     used before first name + last name when both are present).
2. Match the columns if the automatic mapping did not find them
3. Choose the mode
4. Click **Resolve in the AD**
5. Check the preview (groups found, status)
6. Click **Confirm**

### Pending deletions

The **Pending deletions** panel lists the accounts waiting for their deletion,
with their archive date and their due date.

- **Delete the due accounts**: permanently deletes every account whose delay is
  over
- **Cancel the scheduled deletion**: select a row and click this button to take
  the account out of the queue (the account stays in the archive OU)

---

## 5. Module 4 — Password reset

**Typical use**: reset the passwords of a whole class or group at the start of the
year.

### Available sources

| Source | Description |
|--------|-------------|
| **Whole OU** | All the users of an OU (and its sub-OUs) |
| **AD group** | Members of a group (click **Refresh** to load the list) |
| **CSV file** | `prenom;nom` (search by name, no AD identifier needed) — or a direct `identifiant`/`login`/`sam` column if you have it, used first when present |

### Workflow

1. Choose the source and set it up
2. Click **Load the users**
3. Adjust the password policy if needed (length, complexity)
4. Tick **Force a password change at next logon** if you want it
5. Click **Generate the passwords** — the new passwords appear in the table
6. Click **Confirm the reset**
7. Use **Export CSV** to get the identifiers/passwords file

---

## 6. Module 5 — AD Explorer

The AD Explorer lets you browse the directory and act on accounts directly,
without a CSV import.

### Navigation

**Left panel — OUs tab**: tree of the organisational units. Click an OU to show
**all its direct content** in the central panel — users, groups and sub-OUs, with
a **Type** column to tell them apart (nothing is hidden: a class group that lives
in the same OU as the class, for example, appears just like the students). An OU
with sub-OUs **unfolds automatically** when you click it, at any depth — no need to
aim at the small arrow.

**Left panel — Groups tab**: list of all AD groups (except the system groups).
Click a group to list its members.

**Double-click, as in RSAT/ADUC**: on a sub-OU (tree or central panel), opens it;
on a group (Groups tab or central panel), opens its member list; on a user, opens
their **Properties** — all editable attributes in a single window (instead of one
by one), with the **Account enabled** checkbox and shortcuts to change OU, reset
the password or manage the groups.

**Search bar**: filters the central panel by full name or identifier (live filter,
all types).

**Right-click, depending on the object**: on a user, the full menu (edit, change
OU, reset the password, enable/disable, manage groups, delete); on a group, manage
its members or delete it; a sub-OU is managed from the tree on the left. A multiple
selection (Ctrl/Shift-click) that mixes users and groups can be deleted in one go.

### Actions on a selected account

Select a user in the central list (single click, right panel) or **right-click** it
to open the same action menu directly:

| Action | Description |
|--------|-------------|
| **Edit an attribute** | Edits displayName, description, phone, department, title or email address |
| **Change OU** | Moves the account to another OU (tree selection dialog) |
| **Reset the password** | Generates a new password, shown before you confirm |
| **Enable / Disable** | Switches the state of the account (userAccountControl) |
| **Manage groups** | Lists all groups with checkboxes to add/remove |
| **Delete the user** (right-click) | Permanent deletion — cannot be undone, Yes/No confirmation |

All these actions are logged.

**Multiple deletion**: select several accounts in the central list
(Ctrl/Shift-click), then right-click → **Delete the selected accounts…** — a single
confirmation for the whole batch.

### See the password of an account

When you select an account (single click, right panel) or open its **Properties**
(double-click), a **Password** line appears:

- **If EduSync AD set it** (account creation, reset): hidden by default, with a 👁
  button to reveal it and a **Copy** button.
- **Otherwise** (account that existed before the application, or password changed by
  another tool such as ADUC/PowerShell): "Not recorded by the application." with a
  **Reset…** button to set a new one (which will then be remembered).

The passwords are encrypted (AES-256) in a file local to the administrator, never
on the AD server. See also [Export](#7-export-csv--labels) to include them in a
CSV/labels, and [Global settings](#9-global-settings) to empty this vault.

### Groups

The **Groups** panel (as well as the "Manage groups" dialog and the "AD group"
source of Module 4) only shows the groups created by the school — the system groups
of Active Directory (Administrators, Backup Operators…) are hidden automatically.

Right-click in the **Groups** panel: **Create a group…**, or on an existing group,
**Manage members…** and **Delete the group…** (Yes/No confirmation — it does not
remove the members first, they simply lose this membership).

---

## 7. Export (CSV / labels)

A dedicated module to extract data from the AD without going through the Explorer —
handy to print labels for the start of the year or to give a list to another
department.

### Source

1. Choose an **OU** in the drop-down list (filled from the AD — "(domain root)" is
   offered to export the whole directory).
2. Tick **Include sub-OUs** to go through the whole tree under this OU (e.g. a
   "Classes" OU with several class OUs) — untick it to only take the accounts
   directly in the chosen OU.
3. Click **Load the accounts** to preview the list.

### Available fields

Identifier, full name, first name, last name, class/OU, email address, status
(enabled/disabled), **password** — tick the ones to include. For labels, the ticked
fields are stacked vertically on each label.

The **Password** field is never ticked by default and shows a warning as soon as it
is enabled: it only returns the passwords that EduSync AD set itself (see
[AD Explorer](#6-module-5--ad-explorer)) — empty for an account that is not
recorded, never an error. Be careful when handing out a file or a label sheet that
contains clear-text passwords.

### Export formats

| Format | Description |
|--------|-------------|
| **CSV** | One column per ticked field, same convention as the rest of the application (`;`, UTF-8) |
| **PDF labels** | Printable A4 sheet, standard commercial formats (Avery L7160 — 21 labels/sheet; Avery L7163 — 14 labels/sheet, wide format) — several sheets are generated automatically if needed |

Two more options appear for labels:

- **Colour**: a pastel background of your choice (Blue, Green, Yellow, Coral, Grey)
  instead of plain white — one glance is enough to spot a sheet among others.
- **QR code (identifier)**: adds a QR code with the identifier to each label (quick
  scan in a computer room, for example to enter an identifier without typing it) —
  left out automatically for an account without an identifier.

Click **Export…** and choose where to save the file.

---

## 8. Action log

The log records every operation: action type, account, source and target OU, result
(success/failure), session identifier.

### Filters

| Filter | Options |
|--------|---------|
| **From / To** | Date range (calendar) |
| **Action type** | Creation, migration, disabling, password reset, etc. |
| **Result** | All / Success / Failure |

Click **Apply the filters** to refresh, **Reset** to go back to the last 30 days.

### Export

Click **Export as CSV** to download all the filtered entries. The file contains:
timestamp, type, account, OUs, result, detail.

The log is stored locally on the administrator's computer (SQLite database in the
user data directory).

---

## 9. Global settings

Open them with **Global settings** in the sidebar. They are grouped in 3 tabs:
**Accounts** (identifiers, mail, class groups, departures), **Passwords**
(student/staff policies, vault) and **Appearance**.

### Identifier naming

- **Student / staff format**: predefined or custom format
- **Duplicate rule**: what to do if `thomas.martin` already exists

| Rule | Example |
|------|---------|
| Numeric suffix | `thomas.martin2` |
| Numeric suffix with separator | `thomas.martin-2` |
| Numeric prefix | `2.thomas.martin` |
| More letters of the first name | `tho.martin` → `thor.martin` |
| More letters of the last name | `thomas.mart` → `thomas.marti` |
| Year as suffix | `thomas.martin2025` |

- **Compound first names**: First one only / Concatenation / Cut at the hyphen

### Email addresses

- **Mail domain**: domain of the generated addresses (e.g. `lycee-victor-hugo.fr`)
- **Format**: uses the same variables as the identifiers (`{P}`, `{N}`, `{p1}`…)

### Class groups

Enable **Automatically create class groups** so that a group named after the OU is
created automatically and users are added to it when they are created or migrated.

**Classes parent OU**: the OU under which the class OUs (`classe` column of a
Module 1 import) are searched or created, e.g. `OU=eleves,DC=lycee,DC=local`. This
setting is remembered once and for all — no need to enter it for each import (it can
still be replaced for one import with the same field in Module 1). **When it is
empty, the root of the connected domain is used automatically**: a simple `classe`
column in the CSV is enough to create/fill the right OU without any prior setup.

### Departures

- **Archive OU**: DN of the OU where the accounts waiting for deletion are moved
  (e.g. `OU=Archives,DC=lycee,DC=local`)
- **Delay before purge**: number of days between the archiving and the permanent
  deletion (free value, 1 to 3650 days)

### Password policies

Set separately for students and staff:

| Option | Description |
|--------|-------------|
| Length | 6 to 32 characters |
| Uppercase | At least one uppercase letter required |
| Digits | At least one digit required |
| Special characters | Includes `!@#$%^&*-_+=?` |
| Same password | Same password for every account of the batch |
| Fixed pattern | E.g. `Ecole{AN}!` → `Ecole25!` |

### Appearance

- **Theme**: Light / Dark
- **Language**: French / English

### Security — password vault

EduSync AD remembers, encrypted (AES-256), the passwords it sets itself (creation,
reset) — see [AD Explorer](#6-module-5--ad-explorer). This page shows the number of
recorded passwords and offers **Empty the password vault…**: it permanently deletes
them all (confirmation required). The accounts keep working — you only lose the
ability to read their password here again; a reset will record it again.

---

## 10. Self-service portal (M27)

The **Self-service portal** tab publishes a small web server, reachable from a
browser (school intranet), so that students, parents or staff can act on their own:

### 10.1. What the portal allows

| Action | Description |
|--------|-------------|
| **Reset one's password** | The user enters their identifier or email address, receives a 6-digit code by email, then chooses a new password (student or staff policy). |
| **Look up one's identifier / email** | Same verification by code, useful for a student who forgot their identifier. |
| **Request an account** | Pre-registration (profile, first name, last name, email, class, reason). The administrator approves the request from the "Requests" tab: the account is created in the AD, the credentials are generated and (optionally) sent by email. |

### 10.2. "Server" tab — Configuration

| Setting | Effect |
|---------|--------|
| **Start with the application** | Ticked = the portal is published automatically each time EduSync AD opens. |
| **Listen interface** | `127.0.0.1` = reachable only from the admin computer (test). `0.0.0.0` = reachable from the internal network (production). |
| **Port** | 8787 by default. Must be free on the computer. |
| **Title shown to users** | Text shown in the browser (e.g. "EduSync portal — Lycée Victor Hugo"). |
| **Code validity** | Lifetime of a code (1 to 60 minutes). |
| **Attempts per code** | Maximum number of tries (right or wrong) before the code is cancelled (1 to 10). |
| **Sends per identifier (15 min)** | Anti-spam limit per identifier (1 to 20). |
| **Password policy** | Rules applied to the reset (students or staff). |
| **Home OU for created accounts** | DN of the OU where approved accounts are created (e.g. `OU=Eleves,DC=lycee,DC=local`). The "List the OUs…" button lets you pick it visually. |
| **Send credentials by email** | If ticked, the user receives their credentials by email when their request is approved. |

**Requirement**: an SMTP server must be set up in *Labels & photo sheets* → *Send by
email* tab. Without it, the codes cannot be sent (a warning is shown in the tab).

### 10.3. "Requests" tab — Approval

Lists all the requests submitted from the portal. Filters: *Pending* (default),
*Approved*, *Rejected*, *All*.

* **Create account**: generates a unique identifier (with the configured format) and
  a password that follows the policy, creates the account in the home OU, records it
  in the password vault, and (if ticked) sends the credentials by email. A window
  shows the generated credentials — copy them before closing it.
* **Reject**: marks the request as rejected; the user receives nothing (the
  administrator answers through another channel).

> **Security**: the portal needs the `reset_password` or `create_user` right (M26
> RBAC). A *Read-only* or *Helpdesk* operator does not see the tab, or, if they reach
> it, a safeguard prevents them from starting the server.

### 10.4. "Help" tab

Text ready to print or display to explain the portal to its users.

### 10.5. Audit log

Every action of the portal is recorded in the log (*Action log* tab) with the user
`portail` and the AD domain. Actions to filter on:
- `portail_code` — a code was sent
- `portail_reinitialisation` — successful or failed reset
- `portail_consultation` — identifier/email lookup
- `portail_demande_compte` — request, approval or rejection

> **Note**: the codes are stored as a PBKDF2-HMAC-SHA256 derivation (60,000
> iterations, 16-byte salt), for a single use, with an expiry. Accounts cannot be
> enumerated: the message is the same whether the account exists or not.

---

## 11. Troubleshooting — LDAPS certificate error

### Why this error appears

An internal Active Directory almost never uses an LDAPS certificate issued by a
recognised public authority (as usual websites do) — it uses a certificate issued by
**its own certificate authority** (AD CS), which your computer does not know and
therefore cannot validate by default. This is normal, not a fault of the domain
controller.

The message of EduSync AD says that the certificate presented by the domain
controller over LDAPS could not be validated (unknown authority or host name that
does not match), and suggests giving its root certificate (.pem/.crt) in the
connection settings, or explicitly disabling the verification if you accept the risk.

Two solutions: fix LDAPS properly (recommended), or bypass the verification (quick
help / test lab only).

### Recommended solution — install a certificate authority (AD CS)

If LDAPS does not answer at all (port 636 refuses the connection, not only the
certificate), no LDAPS certificate is installed on the domain controller. Give it one
first:

**On the domain controller**, in Server Manager:

1. **Manage** → **Add Roles and Features**.
2. Go through the screens up to **Server Roles**: tick **Active Directory Certificate
   Services (AD CS)**. Accept the required features that are offered.
3. On the **Role Services** screen, tick **Certification Authority**.
4. Finish the wizard and start the installation.
5. When it is done, click the link **"Configure Active Directory Certificate Services
   on the destination server"** (or the ⚑ icon at the top of Server Manager if you
   closed the window).
6. In the configuration wizard:
   - **Role Services**: Certification Authority.
   - **Setup Type**: Enterprise CA.
   - **CA Type**: Root CA.
   - **Private Key**: Create a new private key.
   - Cryptography, name and validity: keep the default values.
   - Click **Configure**.

The domain controller then receives a certificate suitable for LDAPS automatically
(autoenrollment). It can take a few minutes; **if LDAPS still does not answer after
5-10 minutes, restart the domain controller** to force it to pick up the certificate.

### Give the certificate of this authority to EduSync AD

Once LDAPS works, EduSync AD still refuses to validate the certificate as long as it
does not know this internal authority — this is expected. Give it the root
certificate:

**On the domain controller**, open a command prompt as administrator and run:

```
certutil -ca.cert C:\ca_root.cer
certutil -encode C:\ca_root.cer C:\ca_root_pem.cer
```

The first command exports the certificate of the authority in binary form; the second
one produces the text file in PEM format (`-----BEGIN CERTIFICATE-----`) that you
really need — it is **`ca_root_pem.cer`**, not `ca_root.cer`.

Copy this file to the computer that runs EduSync AD (USB stick, network share…), then
on the connection screen:

1. **CA certificate (optional)** field → **Browse…** → select the file
   `ca_root_pem.cer`.
2. Leave **Verify the controller certificate over LDAPS** ticked.
3. Connect — the connection should now use LDAPS, with a real identity check of the
   controller.

### Quick solution (temporary help / test lab) — disable the verification

If you cannot get the certificate right away (quick test, isolated lab without
administrator access to the controller), untick **Verify the controller certificate
over LDAPS** and leave the certificate field empty. The connection stays encrypted
(LDAPS active), but the identity of the domain controller is no longer checked —
someone able to intercept the network traffic between the computer and the controller
could then impersonate it.

> **Only use this option on a trusted network** (isolated lab, local network without
> untrusted parties). On the production network of a school, always prefer the
> recommended solution above.
