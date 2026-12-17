# Reusable prompts

Prompt templates to paste into an AI session for this repository.
They are kept out of `CLAUDE.md` so they are not loaded into every session.

### Nouveau module

```
Crée le module « X » pour EduSync-AD en Go.
1. Lis internal/ et cmd/edusync-cli/ pour les patterns (config, audit, i18n, UI).
2. Écris D'ABORD les tests : internal/<x>/<x>_test.go + internal/ui/<page>_test.go.
3. Implémente en suivant Validate → Simulate → Execute → Audit.
4. Ajoute les routes UI + clés i18n fr/en + gabarit web/templates/<x>.html.
5. Ajoute la commande CLI associée (sortie JSON).
6. gofmt, go vet, go test, task lint : tout vert.
7. Mets à jour ROADMAP_GO_MIGRATION.md (statut du module).
```

### Correctif de bug

```
Reproduis d'abord (test qui échoue), corrige, fais repasser go test ./...
et .venv/bin/pytest -q. Aucune API publique ne change sans mise à jour des
appelsants et de la doc.
```

### Performance

```
go test -bench=BenchmarkX -cpuprofile=cpu.prof ./internal/...
Identifie les 3 goulots, propose les patches, re-benchmark, publie l'avant/après.
```
