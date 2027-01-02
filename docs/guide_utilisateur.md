# User guide — EduSync AD

EduSync AD manages the life cycle of user accounts in an Active Directory. It is
made for the network administrators of schools.

This guide describes the Go version (2.x). The interface is in
English or French: switch with **FR / EN** in the top bar.

---

## Contents

1. [Sign in](#1-sign-in)
2. [User management — create accounts](#2-user-management--create-accounts)
3. [Migration / Restructuring](#3-migration--restructuring)
4. [Departures](#4-departures)
5. [Password reset](#5-password-reset)
6. [AD Explorer](#6-ad-explorer)
7. [Export / Labels](#7-export--labels)
8. [Action log](#8-action-log)
9. [Password vault](#9-password-vault)
10. [Global settings and self-service portal](#10-global-settings-and-self-service-portal)
11. [Troubleshooting — LDAPS certificate error](#11-troubleshooting--ldaps-certificate-error)
12. [Coming from version 1.x](#12-coming-from-version-1x)

---

## 1. Sign in

The sign-in page appears at startup.

| Field | Description | Example |
|-------|-------------|---------|
| Domain | Full DNS name of the domain | `lycee-victor-hugo.local` |
| Domain controller | Name (recommended) or IP address of the AD server | `dc01.lycee-victor-hugo.local` |
| User | Administrator account of the domain | `admin` |
| Password | Password of the account; kept in memory until you sign out, never written to disk | — |
| Verify the controller certificate | Ticked by default; leave it ticked in production | — |
| Authority certificate (PEM, optional) | Path of the root certificate of your internal authority | `C:\EduSync\ca_root_pem.cer` |

The encrypted **LDAPS** connection (port 636) is tried first. If it is not
available, the application uses port 389 encrypted with StartTLS and shows a
warning. It never sends the password over an unencrypted connection. A wrong
password or a refused certificate does not trigger this second attempt: see
[section 11](#11-troubleshooting--ldaps-certificate-error).

The two certificate settings are remembered for the next time.

### After signing in

<img src="images/dashboard.png" alt="Dashboard: connection state, number of log entries and recent actions" width="800">

- **Top bar**: version, signed-in account, light or dark theme, language, **Sign
  out**.
- **Menu**: every page, in five groups: *Accounts*, *Workstations and files*,
  *Exports and data*, *Mail, cloud and API*, *Administration*.
- **Updates** (*Administration*): **Check for updates**, then **Install update**.

### Simulate, then execute

The pages that change accounts work in two steps. **Simulate** shows what would
happen without writing anything to the directory; **Execute** (or **Create
accounts**) applies it. Every operation is recorded in the
[action log](#8-action-log).

### CSV files

The separator (`;` or `,`) and the encoding (UTF-8 or Windows-1252, the one Excel
often uses) are detected automatically. French column names are accepted too:
`prenom`, `nom`, `classe`, `identifiant`, `ou_source`, `ou_cible`.

---

## 2. User management — create accounts

**Typical use**: create the accounts at the start of the year from an export of
your school management software, or a few accounts during the year.

### The file

```
first_name;last_name;class
Thomas;Martin;3emeA
```

| Column | Required | Description |
|--------|----------|-------------|
| `first_name`, `last_name` | yes | Name of the person |
| `class` | no | Class name. The account goes to the OU of this class, and to its group if **Automatically create class groups** is ticked in the settings |
| `ou` | no | **Full path** of the target OU (`OU=3emeA,OU=Eleves,DC=lycee,DC=local`), used instead of the OU of the class |
| `email` | no | Accepted, but not used: the address is generated with the format of the settings |

There is no column matching screen: rename your headers if they are different.

The OU of a class is searched under the **Classes parent OU** of the
[global settings](#10-global-settings-and-self-service-portal), or under the root of
the domain when this setting is empty. A row with neither `class` nor `ou` goes to
`OU=Eleves` at the root of the domain.

### Steps

1. Choose the file and click **Simulate import**. Every account gets a username, a
   password and an email address, with the student format and the student password
   policy.
2. Check the table. You can change the **username**, the **email**, the **password**,
   the **target OU** and the **group** directly in the cells, and untick the rows you
   do not want.
   - *duplicate resolved*: the username was already taken, so the duplicate rule of
     the settings was applied.
   - *This account already exists in the directory*: the row is left out.
   - A class that has the name of an administration or system group is refused.
3. Choose the options:
   - **Force password change at first logon**;
   - **Create the missing class OUs**: if class OUs do not exist, they are listed.
     Unless you tick this, the accounts of these classes will fail.
4. Click **Create accounts**. The result is shown row by row.

   <img src="images/import-result.png" alt="Import result: four accounts created, one failure with its reason" width="700">

5. Hand out the new passwords: **Export CSV** and **Export labels** (Avery L7160)
   give the full name, username, class and new password of the accounts just created.

> ⚠️ These files contain passwords in clear text: delete them once handed out. The
> export is possible until you sign out or create other accounts. Afterwards, read
> the passwords one by one in the [password vault](#9-password-vault).

---

## 3. Migration / Restructuring

**Typical use**: move the students from 4ème A to 3ème A at the end of the year.

```
identifier;source_ou;target_ou
thomas.martin;OU=4emeA,OU=Eleves,DC=lycee,DC=local;OU=3emeA,OU=Eleves,DC=lycee,DC=local
```

`identifier` is the username of the account (sAMAccountName). The two OUs are full
paths: class names are not accepted here.

1. Choose the file and click **Load plan**.
2. Check the plan, then click **Simulate**. Each row is *Move*, *Unchanged* (already
   in the right OU) or *Error* (account not found, for example). Untick the rows you
   do not want.
3. Click **Execute**. A row that fails does not stop the others.
4. The result is shown row by row. **Export CSV** gives the
   list of the accounts just moved, with their new class.

If **Automatically create class groups** is ticked in the settings, the members of
the group `Classe_<name of the target OU>` are then made the same as the accounts of
that OU. This group must already exist. The group of the **former** class is not
changed.

---

## 4. Departures

**Typical use**: disable the account of someone who leaves the school, or enable it
again. One account at a time.

1. Enter the **User DN**, e.g. `CN=Thomas Martin,OU=3emeA,OU=Eleves,DC=lycee,DC=local`.
   You can find it in the [AD Explorer](#6-ad-explorer).
2. Choose the mode, and a reason if you want one in the log.
3. Click **Simulate**, check, then **Execute**.

| Mode | What happens |
|------|--------------|
| **Immediate disable** | The account is disabled and removed from its groups. It stays in its OU |
| **Archive + planned deletion** | Same, then the account is moved to the archive OU and joins the **Planned deletions** list with its delay (30 days by default). Set the archive OU in the [settings](#accounts-tab) first |
| **Reactivate** | The account is enabled again and leaves the planned deletions. It stays in the archive OU and its groups are not given back: the groups removed are listed in the action log |

### Planned deletions

Nothing is ever deleted automatically. When the delay is over:

1. Tick the accounts in the **Planned deletions** list.
2. Click **Check before deletion**: each account must be due, still disabled and still in
   the same place. An account that was enabled again is refused.
3. Click **Delete permanently** and confirm. The account is deleted from the directory,
   and its password from the vault.

**Remove from the list** keeps the accounts, disabled, in the archive OU. Deleting needs a
role that may delete accounts.

> The list is local to this computer. `edusync-cli departs pending list` shows it, and
> `edusync-cli departs pending purge` only forgets the old lines: the accounts stay in the
> directory.

---

## 5. Password reset

**Typical use**: reset the passwords of a whole class at the start of the year.

1. Choose the accounts:

   | Source | What to enter |
   |--------|---------------|
   | OU | Path of the OU |
   | Group | Path (DN) of the group |
   | CSV | A file with an `identifier` column (username or DN) |

2. Choose the policy: **Students** (8 characters, with a digit) or **Staff** (12
   characters, complex).
3. Tick **Force change at next logon** if you want it.
4. Click **Simulate**. The new passwords appear in the table: you can change them and
   untick rows.
5. Click **Execute**.

6. **Export CSV** and **Export labels** give the username and the new password of the
   accounts just reset, until you sign out or run another reset.

> ⚠️ These files contain passwords in clear text: delete them once handed out.

---

## 6. AD Explorer

The AD Explorer lets you browse and search the directory, and act on one account at a
time. To change many accounts at once, use the other modules
([password reset](#5-password-reset), [departures](#4-departures),
[migration](#3-migration--restructuring)).

### Navigation

**Tree (left)**: the organisational units and the groups of the domain. Click an OU
to unfold it and show **its direct content** on the right: users, groups and
sub-OUs, disabled accounts included, with a **Type** column to tell them apart.
Click a group to show its details. **Refresh** reads the directory again, to see
what another tool has just changed.

**Search (under the tree)**: finds users, groups and OUs in the whole domain by
name, identifier or email address. Tick the types you want, and **Include disabled**
to find disabled accounts too.

**Details**: click a row on the right to open the details of the object. For a user:
identifier, OU, state, email address, description and groups.

### Act on an account

Open the details of a user, then choose an action:

| Action | Effect |
|--------|--------|
| **Edit** | Display name, description, email, phone, department, job title. An emptied field is cleared in the directory |
| **Move** | Puts the account in another OU |
| **Reset password** | Uses the password you type, or a generated one. It is kept in the password vault |
| **Groups** | Adds the account to the ticked groups and takes it out of the others |
| **Enable / Disable** | Enabling an account also cancels its planned deletion |
| **Delete** | Permanent: you must type the username. For a departure, prefer [Departures](#4-departures) |

Each action first shows a **simulation** with the values before and after. Nothing is
written until you confirm, and if the account changed in the meantime, you are asked to
start again. Every change is written to the action log.

Only the actions allowed by your role are shown. System accounts (Administrator, krbtgt…)
cannot be changed here, and you cannot disable or delete your own account. Administration
groups and the groups of the `Users` and `Builtin` containers are not offered.

### See the password of an account

Open **Password vault** in the menu and search for the identifier. The vault only
knows the passwords set by EduSync AD; a password changed by another tool
(ADUC, PowerShell) cannot be found.

The passwords are encrypted (AES-256) in a file local to the administrator, never
on the AD server. See [Password vault](#9-password-vault).

---

## 7. Export / Labels

1. Enter the **Source OU** (full path). Its sub-OUs are always included.
2. Choose the **format** and the **fields**, then click **Generate**.

| Format | Description |
|--------|-------------|
| **CSV** | One column per field. Separator: semicolon, comma or tab; header line optional |
| **PDF labels** | A4 sheets, Avery L7160 (63.5 × 38.1 mm) or L7163 (99.1 × 38.1 mm), with an optional QR code of the username |
| **PDF photo directory** | Photos and names, with the title of your choice |

Fields: username, full name, first name, last name, email, OU, UPN, description, job
title, department, employee ID, phone, mobile.

Passwords are never in this export. New passwords are exported from the result page,
just after [creating accounts](#2-user-management--create-accounts) or a
[password reset](#5-password-reset).

---

## 8. Action log

The log lists every operation: date and time, action, account, result, operator and
detail. Filter it by **start date**, **end date**, **action type**, **result**,
**operator**, or with a free **search**. **Reset** clears the filters.

Entries can never be changed or deleted from the application.

---

## 9. Password vault

EduSync AD records the passwords it sets itself (creation, reset, accounts approved
from the portal) in a file on this computer, encrypted with AES-256. Nothing is
written to the AD server.

- **Search**: enter an identifier to read its password. A password changed with
  another tool cannot be found.
- **Delete**: removes one entry.
- **Purge vault**: removes them all. This cannot be undone, but the accounts keep
  working.

Searching needs the `reset_password` right; deleting and purging need the `admin`
right (*Administration* → *RBAC*).

---

## 10. Global settings and self-service portal

### Accounts tab

**Identifier format**, one for students and one for staff. Either a predefined
format (`prenom.nom`, `p.nom`, `pnom`, `nom.pp`, `prenomNom`…, where `prenom` is the
first name and `nom` the last name) or your own, with these variables:

| Variable | Result (Thomas Martin, in 2025) |
|----------|------------------------|
| `{P}` / `{N}` | `thomas` / `martin` |
| `{p1}`, `{p2}`… | `t`, `th`… |
| `{n1}`, `{n3}`… | `m`, `mar`… |
| `{AN}` / `{ANNEE}` | `25` / `2025` |

Example: `{p2}.{N}` → `th.martin`

| Setting | Effect |
|---------|--------|
| Duplicate rule | What to do when a username is taken: numeric suffix (with or without separator), numeric prefix, more letters of the first or last name, year + suffix |
| Compound first name rule | First name only, concatenation or truncation |
| Automatically create class groups | Puts new accounts in the group of their class, created if needed. See also [Migration](#3-migration--restructuring) |
| Classes parent OU | Where the class OUs are searched and created. Empty: root of the domain |
| Mail domain, email address format | Used to generate the addresses, with the same variables |
| Delay before purge | Default delay for [departures](#4-departures) |
| Archive OU (departures) | Where archived accounts are moved, e.g. `OU=Archive,DC=lycee,DC=local` |

### Passwords tab

One policy for students and one for staff: minimum length, uppercase, digit, special
character, and whether the name or the identifier may appear in the password.

### Appearance tab

Theme (light or dark) and language (French or English).

### Self-service portal

*Mail, cloud and API* → **Self-service portal** publishes a small web site on the
school network. Without calling you, users can:

- **reset their password**: they enter their identifier or email address, receive a
  6-digit code by email, then choose a new password;
- **look up their identifier**, with the same code;
- **request an account**, which you approve or reject.

**Before you start**: set up the mail server in *Photo sheets* → **SMTP
configuration**. Without it, the codes cannot be sent.

| Setting | Effect |
|---------|--------|
| Listen interface | `127.0.0.1`: this computer only (test). `0.0.0.0`: the whole network |
| Port | 8787 by default |
| Code validity | 1 to 60 minutes |
| Attempts per code | Tries before the code is cancelled (1 to 10) |
| Sends per identifier (15 min) | Codes sent in 15 minutes (1 to 20) |
| Password policy | Students or staff |
| Home OU for created accounts | OU where approved accounts are created |
| Title shown to users | Name of the site |
| Send credentials by email | The user receives them when you approve the request |
| Start with the application | Publishes the portal each time EduSync AD opens |

Save, then use **Start** and **Stop**. Requests waiting for an answer are listed on
the same page: **Create account** creates it and shows the credentials, **Reject**
refuses it, with a reason if you want.

Codes are used once, expire, and are stored as a PBKDF2 derivation. The answer is the
same whether the account exists or not, so the portal cannot be used to guess
accounts. In the log, the actions of the portal start with `portail_`.

---

## 11. Troubleshooting — LDAPS certificate error

### Why this error appears

An internal Active Directory almost never uses an LDAPS certificate issued by a
recognised public authority (as usual websites do) — it uses a certificate issued by
**its own certificate authority** (AD CS), which your computer does not know and
therefore cannot validate by default. This is normal, not a fault of the domain
controller.

The message of EduSync AD says that the controller certificate could not be verified.
It suggests giving the certificate of your authority, entering the name of the
controller instead of its IP address, or unticking the verification on a trusted
network.

If the message says instead that the controller **refused the encrypted connection**,
the controller has no usable LDAPS certificate at all: unticking the verification does
not help, install a certificate as described below.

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

1. In **Authority certificate (PEM, optional)**, enter the full path of the file, for
   example `C:\EduSync\ca_root_pem.cer`.
2. Leave **Verify the controller certificate** ticked.
3. Connect — the connection should now use LDAPS, with a real identity check of the
   controller.

### Quick solution (temporary help / test lab) — disable the verification

If you cannot get the certificate right away (quick test, isolated lab without
administrator access to the controller), untick **Verify the controller certificate**
and leave the certificate field empty. The connection stays encrypted, but the identity of the domain controller is no longer checked —
someone able to intercept the network traffic between the computer and the controller
could then impersonate it.

> **Only use this option on a trusted network** (isolated lab, local network without
> untrusted parties). On the production network of a school, always prefer the
> recommended solution above.

---

## 12. Coming from version 1.x

The Go version (2.x) replaces the Python version, which is no longer developed. Its last
release is `v1.18.0`. To bring over the configuration and the log:

```bash
edusync-cli migrate --from-python --dry-run   # checks without writing anything
edusync-cli migrate --from-python
```
