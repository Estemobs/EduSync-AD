# État d'avancement — EduSync AD (Migration Go)

> **Mise à jour : 5 décembre 2026** — revérifié dans le code (routes de
> `internal/ui/server.go`, gabarits `web/templates/`, commandes `cmd/edusync-cli/`).
>
> - **Toutes les pages M1→M30 ont désormais leurs routes et leur gabarit** dans
>   l'UI Wails/HTMX ; les tableaux précédents (1er décembre) sous-estimaient
>   fortement le câblage. « Câblé » ne veut pas dire « validé sur un AD réel » :
>   la campagne de tests sur AD reste à faire (priorité 3).
> - 5/12 : M32 corrigé et doté d'une CLI (`backup create|verify|restore`) ;
>   les archives Go ne passaient pas leur propre vérification (empreinte
>   SHA-256 fausse, manifeste absent du ZIP).
> - Restent : **M31** (absent en Go), **UI de M32**, **`edusync-cli migrate
>   --from-python`**, la première **release Go** (alpha 1).

---

## Vue d'ensemble

| Composant | Version Python (production) | Version Go (migration) |
|-----------|----------------------------|------------------------|
| **Core v1.x (M1-M11)** | ✅ Déployé (1.17.1) | ✅ Câblé (UI + backend), à valider sur AD réel |
| **Modules avancés (M12-M24)** | ✅ Déployé | ✅ Backend + CLI + pages UI |
| **Modules v4.0 (M25-M32)** | 🚧 M32 en cours | ✅ M25-M30 · ⬜ M31 · 🔨 M32 (backend + CLI, UI à faire) |
| **Fondations (T0-T2)** | ✅ Livré | ✅ Config, Crypto, Modèles, Audit, Pool AD, CLI, UI Wails, cache AD |

---

## Détail par module — Core v1.x (Lot A)

| Module | Fonctionnalité | État Go (routes UI) |
|--------|---------------|---------------------|
| **M1** | Création de comptes / Arrivées | ✅ `/app/users` import · simulate · execute |
| **M2** | Migration / Restructuration | ✅ `/app/migration` plan · simulate · execute |
| **M3** | Gestion des départs | ✅ `/app/departs` simulate · execute |
| **M4** | Réinitialisation MDP | ✅ `/app/password` simulate · execute |
| **M5** | Explorateur AD | ✅ `/app/explorer` search · tree |
| **M6** | Export CSV/PDF | ✅ `/app/export` csv · pdf · trombinoscope |
| **M7** | Journal d'actions | ✅ `/app/audit` + filtres |
| **M8** | Paramètres globaux | ✅ `/app/parametres` comptes · mots de passe · apparence |
| **M9** | Connexion LDAPS/LDAP | ✅ BindPassword, repli LDAP, erreurs UI |
| **M10** | Mise à jour intégrée | ✅ `/app/updater` check · install |
| **M11** | Mode simulation | ✅ simulate avant execute sur les modules d'écriture |

**Légende** : ✅ Câblé · 🔨 Partiel · ⬜ Absent

---

## Modules avancés (M12-M24) — Lot B

Tous ont un backend `internal/…`, une commande CLI testée et une page UI :
photos (M12), profils (M13), quotas (M14), logon-scripts (M15),
logon-hours (M16), homedirs (M17), class-spaces (M18), m365 (M19),
exchange (M20), rds (M21), advanced-io (M22), group-templates (M23),
label (M24).

---

## Modules v4.0 (M25-M32) — Lot C

| Module | État Python | État Go |
|--------|-------------|---------|
| M25 Multisite | ✅ | ✅ Backend + CLI + UI |
| M26 RBAC (Délégation) | ✅ | ✅ Backend + CLI + UI |
| M27 Portail auto-service | ✅ | ✅ Backend + CLI + UI |
| M28 API REST + Webhooks | ✅ | ✅ Backend + CLI + UI |
| M29 IA / Assistant | ✅ | ✅ Backend + CLI + UI |
| M30 Conformité & Sécurité | ✅ | ✅ Backend + CLI + UI |
| M31 DFS/IIS/WebDAV/FTP | ✅ | ⬜ Absent |
| M32 Sauvegarde/Restauration | 🚧 En cours | 🔨 Backend + CLI (`backup create\|verify\|restore`), UI à faire |

---

## Transverses

| Élément | État Go | Note |
|---------|---------|------|
| Config chiffrée multi-profil | ✅ | Testé aller-retour Python ↔ Go |
| Crypto AES-256-GCM compatible | ✅ | Vecteur d'interopérabilité OK |
| Modèles domaine + Audit SQLite | ✅ | Schéma identique Python |
| Pool AD (TLS, SASL/GSSAPI) | ✅ | `internal/ad/pool.go` |
| CLI (5 cibles cross-compile) | ✅ | 9,5 MB stripped |
| UI Wails v3 + HTMX/Alpine/Tailwind | ✅ | Login, dashboard, thème, i18n fr/en |
| Testutil Samba AD (container) | ✅ | `task ad:start` manuel |
| Migration données Python → Go | ⬜ | Script `edusync-cli migrate` à créer (fin P1) |
| Cache AD SQLite (T2) | ✅ | `/app/ad-cache`, CLI `ad-cache` |

---

## Métriques de build (Linux amd64, Go 1.27.2)

| Critère | Cible | Réel (14/10) |
|---------|-------|--------------|
| `gofmt -l cmd internal web` | Rien | ✅ Rien (2 fichiers WIP non formatés) |
| `go vet ./...` | Vert | ✅ Vert |
| `go test ./...` | Vert | 7/10 paquets verts (`internal/ad` WIP) |
| CLI cross-build | 5 cibles | ✅ 5 cibles en 1 commande |
| Taille CLI | 8-12 MB | ✅ 9,5 MB |
| Taille Desktop | < 15 MB | ⚠️ 17,2 MB (optimisation P2) |
| CI (Go + Python) | Vertes | ✅ |

---

## Prochaine action immédiate

1. UI de M32 (sauvegarde / vérification / restauration) en réutilisant `internal/backup`.
2. `edusync-cli migrate --from-python` (reprise des données de la version Python).
3. Alpha 1 Go (Windows Setup.exe + Linux AppImage/tar.gz), puis campagne de tests sur AD Samba.
4. M31 (DFS/IIS/WebDAV/FTP).

---

## Ordre de travail (rappel)

1. **Lot A** : Finir le câblage Core M1-M11 (A1 → A13)
2. **Lot B** : Modules avancés M12-M24 + cache T2
3. **Lot C** : Modules v4.0 M25-M32 + Coffre MDP
4. **Clôture P1** : `edusync-cli migrate --from-python` + checklist §4 complète → **Porte 1**
5. **Priorité 2** : Alpha Windows (Setup.exe) + Linux (AppImage + tar.gz) → **Porte 2**
6. **Priorité 3** : Campagne de tests (intégration, e2e, benchmarks) → **Porte 3**

---

## Liens utiles

- [Feuille de route détaillée](ROADMAP_GO_MIGRATION.md)
- [Architecture Go](ARCHITECTURE.md)
- [Environnement de test AD](AD_TEST_ENV.md)
- [Inventaire complet des modules](ROADMAP_GO_MIGRATION.md#4-inventaire--la-r%C3%A9f%C3%A9rence-logiciel-fini)