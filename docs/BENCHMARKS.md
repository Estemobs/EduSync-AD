# Benchmarks

Measured on 1 January 2027, on `main` after v2.0.0: AMD Ryzen 5 5500, NVMe
disk with btrfs, Linux 6.18, Go 1.27.2. Each figure is the median of three
runs.

| What is measured | Time |
|---|---|
| Simulate the import of 1,500 pupils, from the CSV file to the page | 0.17 s |
| Create 100 accounts, with their passwords and the log | 7.5 s (13 accounts per second) |
| PDF labels with a QR code for 1,500 pupils | 3.4 s |
| Write one line in the action log | 4.6 ms |
| Find one account in a log of 50,000 lines | 13 ms |

At that rate, creating 1,500 accounts takes about two minutes (calculated, not
measured).

## Limits

- The first two lines use the Samba test domain, in a container on the same
  computer. A real domain controller adds network time: expect other figures.
- The test domain holds about 50 accounts. A large directory makes the
  simulation longer, because it reads the existing usernames.
- Each line written in the log is flushed to the disk, so its time depends on
  the disk.

## Run them

Start the test domain (`task ad:start`, see [AD_TEST_ENV.md](AD_TEST_ENV.md)), then:

```bash
AD_TEST=1 go test -p 1 -run '^$' -bench . -count 3 ./internal/audit ./internal/label ./internal/ui
```

Without `AD_TEST=1`, the two domain benchmarks are skipped. If `/tmp` is in
memory, set `TMPDIR` to a folder on a real disk, or the log looks faster than it is.
The accounts are created in a temporary OU, then deleted.
