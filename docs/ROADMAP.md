# Roadmap

What is left to do. What already works is in [`STATUS.md`](STATUS.md); the
history of the move from Python to Go is in the Git history and in the release
notes.

## Before v2.0.0 (first stable Go version)

- [x] Test campaign on a Windows Server 2025 domain (#113).
- [x] Windows update trial: alpha.8 updated to alpha.9 from the application,
      then sign-in (#114).
- [x] Finish the departures: archive OU, groups, confirmed deletions (#109).
- [x] Publish `v2.0.0` (#115).

## After v2.0.0

- [x] Actions on accounts in the AD Explorer: edit, move, password,
      enable/disable, groups, delete (issue #104).
- [x] Publish `v2.1.0`: actions on accounts in the AD Explorer.
- [ ] Major dependency updates: gofpdf v2, Ubuntu 26.04 for the Samba test image
      (PR #15).
- [x] End-to-end tests of the interface in a real browser
      ([AD_TEST_ENV.md](AD_TEST_ENV.md#browser-tests)) and published
      [benchmarks](BENCHMARKS.md) (#116).

## Out of scope

- **Desktop binary under 15 MB**: it is about 23 MB on Windows, and build
  options alone only reach 21 MB. The installer to download is 9 MB (#117).
- **DFS / IIS / WebDAV / FTP (M31)**: version 1.x only had a stub.
- **Disk quotas (M14)**: they live on the file server (FSRM), not in Active
  Directory.
