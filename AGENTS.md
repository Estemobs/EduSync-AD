# AGENTS.md — Instructions for agents

This document describes **how to work** in this repository. The **what** (scope,
priorities, statuses) is in `docs/STATUS.md` and
`docs/ROADMAP.md`. The detailed context (commands, patterns, golden
rules) is in `CLAUDE.md`.

## Work loop

```
spec → test first → implementation → gofmt/vet/test → CI lint → review → commit
```

1. **Understand**: read `CLAUDE.md`, the roadmap, then the existing code of the
   area concerned (at least the neighbouring `internal/*` packages).
2. **Test first**: write the test or tests that fail today.
3. **Implement** until they pass, without touching anything else.
4. **Check** before declaring anything:
   ```bash
   task lint && task test
   ```
5. **Report**: files created/changed, decisions, commands run and measured
   results, known limits.

## Definition of done

A piece of work is done only if **all** these points are true:

- [ ] `gofmt -l cmd internal web` returns nothing;
- [ ] `go vet ./...` passes;
- [ ] `go test ./...` is green;
- [ ] new behaviours have tests **that would fail without them**;
- [ ] the i18n keys added exist in French **and** in English;
- [ ] the files of version 1.x (`config.json`, `secret.key`,
      `journal.db`) can still be read;
- [ ] `docs/STATUS.md` and `docs/ROADMAP.md` reflect the new status;
- [ ] no sensitive data is written in clear text, no secret is committed.

## Forbidden

- Deleting or changing an entry of the action log (append-only).
- Breaking the `config.json` / `secret.key` / `journal.db` format inherited
  from 1.x without a migration script **and** a round-trip test.
- Adding a dependency without a written reason in the commit.
- Disabling a test to get the CI to pass.
- Writing uncovered code "to go faster": the AI loop depends on it (the tests
  are its oracle).
- Rewriting the UI in a JavaScript framework: HTMX + Alpine, HTML rendered on the server.

## Code conventions

**Language**: comments, docstrings and new identifiers in English; existing
French identifiers stay as they are (no mass renaming).

**Go**: doc on every exported symbol, wrapped errors
(`fmt.Errorf("package: context: %w", err)`, `Err…` sentinels), no `panic`
outside initialisation, test paths in `t.TempDir()`, `context.Context` as the
first parameter as soon as a cancellation is possible.

**Commits**: in English, imperative mood, even if the history contains some
French; format `type: message` (`feat:`, `fix:`, `test:`, `docs:`, `chore:`),
one piece of work = one commit. **Never commit** without having run the checks
of the "Definition of done".

## Review

Before a merge, check specifically:

1. the security boundaries (session, redirects, key files, validation of form
   input);
2. the compatibility with 1.x data (JSON, crypto, SQLite schema, paths);
3. the behaviour on failure (network down, file missing or corrupted);
4. the readability for a human reviewer **and** for an AI (explicit code, named
   variables, no tricks);
5. that the roadmap and `CLAUDE.md` still reflect the reality of the code.
