# Roadmap

What is left to do. What already works is in [`STATUS.md`](STATUS.md); the
history of the move from Python to Go is in the Git history and in the release
notes.

## Before v2.0.0 (first stable Go version)

- [ ] Test campaign on a real Windows Server domain (so far: Samba AD only).
- [ ] Windows update trial: install an alpha, update it from the application to
      the next one, then sign in.
- [x] Finish the departures: archive OU, groups, confirmed deletions (#109).
- [ ] Export of new passwords (#110).
- [ ] Publish `v2.0.0`.

## After v2.0.0

- [ ] Actions in the AD Explorer (create, move, delete…), as in version 1.x
      (issue #104).
- [ ] Major dependency updates: gofpdf v2, Ubuntu 26.04 for the Samba test image
      (PR #15).
- [ ] End-to-end tests of the interface and published benchmarks.
- [ ] Desktop binary under 15 MB (17.2 MB today).

## Out of scope

- **DFS / IIS / WebDAV / FTP (M31)**: version 1.x only had a stub.
- **Disk quotas (M14)**: they live on the file server (FSRM), not in Active
  Directory.
