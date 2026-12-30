<div align="center">

<img src="docs/screenshots/logo.png" alt="EduSync AD" width="120">

# EduSync AD

**La gestion du cycle de vie Active Directory — Sans jamais ouvrir une console Microsoft.**

Import CSV → comptes créés. Restructuration → comptes migrés. Départ → compte archivé.
En quelques clics, pas en PowerShell.

📖 [Guide utilisateur](docs/guide_utilisateur.md) · 📥 [Télécharger la dernière version](../../releases/latest) · 🗺️ [Feuille de route Go](ROADMAP_GO_MIGRATION.md) · 📊 [État avancement](docs/STATUS.md)

</div>

---

## Pour qui ?

| Profil | Cas d'usage typiques |
|--------|---------------------|
| **Admin réseau établissement** | Rentrée 1 500 élèves, mutations fin d'année, départs ponctuels, réinitialisation MDP classe complète |
| **Admin PME / Collectivité** | Onboarding/offboarding collaborateurs, gestion OU par service/équipe, délégation helpdesk, conformité RGPD |
| **MSSP / Intégrateur** | Multi-clients (multisite), déploiement standardisé, audit centralisé, modèles réutilisables |

> **Pas seulement éducation** : la logique « prénom/nom/équipe » s'applique à toute structure
> hiérarchique (service, équipe, projet, site) — il suffit de renommer « classe » en « équipe » dans l'UI.

---

## Fonctionnalités clés

### Cycle de vie complet (v1.x — Déployé)

| Module | Description |
|--------|-------------|
| **Création de comptes / Arrivées** | Import CSV, génération identifiants/MDP/mail auto, résolution doublons, vérification AD existants, export CSV étiquettes prêt à imprimer |
| **Migration (restructuration)** | Via CSV (prénom/nom/équipe) ou interface (sélection OU), déplacement AD + groupes auto, résolution par prénom/nom |
| **Gestion des départs** | Désactivation immédiate ou archivage + purge planifiée (délai configurable, 30j par défaut) |
| **Réinitialisation MDP** | Par OU, groupe AD ou CSV, politiques différées (élèves/personnels), forçage changement à la prochaine connexion |
| **Explorateur AD** | Arborescence OUs/groupes, panneau central unifié (utilisateurs + groupes + sous-OU), clic droit complet (modif, move, MDP, groupes, suppr), recherche temps réel |
| **Export (CSV / Étiquettes PDF)** | Sélection OU ± sous-OU, champs cochables (incl. MDP mémorisés), PDF Avery L7160/L7163, QR codes, couleurs pastel |
| **Journal d'actions** | Filtres date/type/résultat/domaine/opérateur, export CSV, stockage local SQLite (append-only) |
| **Mode simulation** | Toute écriture AD = prévisualisation modifiable avant validation |

### Sécurité & Exploitation

- **LDAPS par défaut** (port 636), fallback LDAP explicite avec avertissement, certificat CA custom
- **Coffre MDP AES-256** local (machines admin), jamais sur l'AD
- **Mise à jour intégrée** : vérification, téléchargement, installation, redémarrage auto, vérification somme de contrôle
- **Configuration chiffrée** (domaine, utilisateur) via `platformdirs` + AES

### Disponible (v4.0 — Livré)

Étiquettes avancées : éditeur WYSIWYG, badges/cartes, trombinoscope photo A4/A3 et envoi d'une étiquette par mail, **multisite : plusieurs domaines/forêts AD gérés depuis une seule instance (profils chiffrés, sélecteur de site, journal par domaine)**, **délégation d'administration (RBAC) : 5 rôles, portées par OU/groupe, garde-fou sur chaque écriture AD, journal filtrable par opérateur**, **portail auto-service élève/parent : réinitialisation MDP par code mail, consultation identifiant/mail, demande création compte avec validation admin (serveur web stdlib, sans dépendance externe)**, **API REST + Webhooks : intégration SIS (PRONOTE, etc.), notifications externes (Teams, Slack, mail, SIG), synchronisation bidirectionnelle**, **IA / Assistant : détection anomalies (doublons, comptes orphelins), suggestion nettoyage fin d'année, génération identifiants 'intelligents', analyse logs → recommandations sécurité**, **conformité RGPD (rapport, droit à l'oubli, chiffrement exports)**, **MFA admin, session unique, granularité MDP (PSO), signature numérique exports**, **sauvegarde & restauration (backup ZIP, restore 1-clic, migration vN→vN+1)**.

### Prochainement (v5+)

---

## Prérequis

- Active Directory accessible (Windows Server 2012 → 2025)
- Compte avec droits création/modification utilisateurs (Délégation OU ciblée recommandée)
- Aucun environnement à installer sur le poste admin (binaires Windows/Linux fournis)

---

## Installation rapide

```bash
# Windows 10/11
EduSyncAD-Setup.exe
# → Raccourcis Menu Démarrer/Bureau, désinstallation standard via Paramètres Windows

# Linux (GTK 4 et WebKitGTK 6.0 requis)
tar -xzf edusync-ad-linux-amd64.tar.gz && ./edusync-ad
```

---

## Connexion

| Champ | Exemple |
|-------|---------|
| Domaine | `entreprise.local` ou `lycee-victor-hugo.fr` |
| Contrôleur | `dc01.entreprise.local` ou `10.0.0.5` |
| Utilisateur | `admin` (ou `ENTREPRISE\admin`) |
| Mot de passe | *Jamais stocké* |

La connexion **LDAPS chiffrée** est tentée en priorité. Repli automatique sur LDAP (port 389) si indisponible.
Si le contrôleur utilise un certificat émis par une autorité interne (cas courant), voir la [section dépannage du guide](docs/guide_utilisateur.md#10-dépannage--erreur-de-certificat-ldaps).

---

## Format CSV (exemple universel)

```csv
prenom;nom;equipe
Thomas;Martin;Comptabilité
Léa;Petit;IT
```

Seuls `prenom` et `nom` sont obligatoires. `equipe` (ex `classe`, `service`, `projet`, `site`) → OU auto-résolue.
Colonne `ou` (DN complet) acceptée pour cas avancés — voir [guide utilisateur](docs/guide_utilisateur.md).

Des exemples sont disponibles dans le dossier [`exemples/`](exemples/).

---

## Build depuis les sources

```bash
# Prérequis : Go 1.27+, Task (go install github.com/go-task/task/v3/cmd/task@latest)
# Linux : GTK 4 et WebKitGTK 6.0 (paquets de développement)
git clone <url-du-depot>
cd EduSync-AD
task --list          # toutes les commandes
task dev             # application desktop
task cli -- paths --json
task lint && task test
task build:all       # cross-build → dist/ (5 cibles CLI)
```

---

## Venir de la version 1.x (Python)

La version Go (alpha) remplace la version Python, qui n'est plus développée.
Sa dernière release est `v1.18.0`. Pour reprendre la configuration et le journal :

```bash
edusync-cli migrate --from-python --dry-run   # vérifie sans rien écrire
edusync-cli migrate --from-python
```

📖 [Feuille de route](ROADMAP_GO_MIGRATION.md) ·
[Architecture](docs/ARCHITECTURE.md) ·
[État d'avancement](docs/STATUS.md) ·
[`CLAUDE.md`](CLAUDE.md) / [`AGENTS.md`](AGENTS.md) (contexte IA)

---

## Documentation

| Document | Description |
|----------|-------------|
| [État d'avancement](docs/STATUS.md) | Vue rapide de l'avancement réel (modules, tests, build, prochaine action) |
| [Architecture Go](docs/ARCHITECTURE.md) | Architecture cible, flux UI, paquets, formats hérités de la 1.x |
| [Environnement test AD](docs/AD_TEST_ENV.md) | Samba AD DC en container (LDAPS, Kerberos, DNS, GPO, PSO) |
| [Guide utilisateur](docs/guide_utilisateur.md) | Manuel complet v1.x (modules, connexion, dépannage) |
| **Migration Go** | |
| [Résumé migration](docs/migration/README.md) | 3 priorités, phases, critères acceptation, risques |
| [Phase 0 + Core M1-M11](docs/migration/01-core.md) | Fondations + câblage bout en bout (Lot A en cours) |
| [Modules avancés M12-M24](docs/migration/02-modules-avances.md) | Photos, profils, quotas, scripts, M365, Exchange, RDS, cache T2 (Lot B) |
| [Modules v4.0 M25-M32](docs/migration/03-modules-v4.md) | Multisite, RBAC, portail, API, IA, conformité, sauvegarde (Lot C) |
| [Alpha Windows/Linux](docs/migration/04-alpha.md) | Packaging InnoSetup, AppImage, auto-update, checklist |
| [Campagne tests post-alpha](docs/migration/05-tests.md) | Intégration Samba, e2e Playwright, benchmarks, couverture |
| **Modules (fiches détaillées)** | `docs/modules/MXX-*.md` — une fiche par module (objectif, Python ref, Go à faire, validation) |
| **Python v1.x (historique, retirée)** | |
| [Fonctionnalités](docs/python/FEATURES.md) | Périmètre complet M1-M32 + fondations T0-T2 |
| [État réel](docs/python/STATUS.md) | Statut vérifié dans le code, dette tests identifiée |
| [Tests manquants](docs/python/TEST_GAPS.md) | Gaps à combler en Go (M26-M32, scénarios erreur, perf) |

---

## Licence

MIT — Usage libre, modification, distribution, usage commercial autorisé.