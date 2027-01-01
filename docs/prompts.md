# Reusable prompts

Prompt templates to paste into an AI session for this repository.
They are kept out of `CLAUDE.md` so they are not loaded into every session.

### New module

```
Create the "X" module for EduSync-AD in Go.
1. Read internal/ and cmd/edusync-cli/ for the patterns (config, audit, i18n, UI).
2. Write the tests FIRST: internal/<x>/<x>_test.go + internal/ui/<page>_test.go.
3. Implement following Validate → Simulate → Execute → Audit.
4. Add the UI routes + fr/en i18n keys + template web/templates/<x>.html.
5. Add the matching CLI command (JSON output).
6. gofmt, go vet, go test, task lint: all green.
7. Update ROADMAP_GO_MIGRATION.md (module status).
```

### Bug fix

```
Reproduce it first (failing test), fix it, get go test ./... to pass again,
then check: no public API changes without an update of its callers and of the
documentation.
```

### Performance

```
go test -bench=BenchmarkX -cpuprofile=cpu.prof ./internal/...
Identify the 3 bottlenecks, propose the patches, run the benchmark again, publish before/after.
```
