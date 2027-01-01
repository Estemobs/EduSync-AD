<div align="center">

<img src="docs/images/logo.png" alt="EduSync AD" width="120">

# EduSync AD

**Manage Active Directory accounts from a CSV file, without opening a Microsoft console.**

[Download](../../releases/latest) · [User guide](docs/guide_utilisateur.md) · [Roadmap](docs/ROADMAP.md)

</div>

EduSync AD is a desktop application for the network administrators of schools, small
businesses and local authorities. It creates, moves, disables and deletes accounts in
bulk. Every change is simulated first, then written to an action log.

<img src="docs/images/csv-import.png" alt="Import simulation: five rows read from a CSV file with editable usernames, emails, passwords and groups, one flagged as already existing" width="800">

<img src="docs/images/ad-explorer.png" alt="AD Explorer: tree of organisational units on the left, search results on the right" width="800">

## Features

- **Accounts**: CSV import, class changes, departures with planned deletion, password
  reset for a whole class, AD explorer.
- **Documents**: CSV export, PDF labels and badges, photo directory.
- **Self-service portal**: password reset and account requests for students and parents.
- **Administration**: several domains, roles limited to an OU or a group, MFA, GDPR
  reports, backups.
- **Automation**: command line, REST API and webhooks.
- **Security**: LDAPS by default, encrypted local password vault, append-only log.

The interface is in English and French.

## Installation

You need an Active Directory (Windows Server 2012 to 2025) and an account allowed to
manage its users. Get the file for your system from the
[latest release](../../releases/latest):

- **Windows 10/11**: run `EduSyncAD-Setup.exe`.
- **Linux** (GTK 4 and WebKitGTK 6.0):
  `tar -xzf edusync-ad-linux-amd64.tar.gz && ./edusync-ad`

Then follow the [user guide](docs/guide_utilisateur.md): signing in, CSV files, and
[certificate errors](docs/guide_utilisateur.md#11-troubleshooting--ldaps-certificate-error).
If you used the Python version, see
[Coming from version 1.x](docs/guide_utilisateur.md#12-coming-from-version-1x).

## Contributing

[CONTRIBUTING.md](CONTRIBUTING.md) explains how to build and test the project.

## License

MIT: free to use, change and distribute, commercial use allowed.
