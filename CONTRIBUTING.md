# Contribuer

## Règle de développement : branche + Pull Request, jamais de commit sur `main`

`main` est protégée. **Aucun commit n'est poussé directement sur `main`.** Toute
modification — code, docs, CI, dépendances — passe par une branche dédiée et une Pull
Request.

### Déroulé

```bash
# 1. partir d'un main à jour
git checkout main
git pull --ff-only origin main

# 2. créer une branche dédiée
git checkout -b <type>/<description-courte>     # ex. feat/alias-expiry, fix/race-quota

# 3. commiter sur la branche, puis la pousser
git push -u origin <type>/<description-courte>

# 4. ouvrir la PR
gh pr create --fill --base main
```

### Conventions

- **Préfixes de branche** : `feat/`, `fix/`, `docs/`, `chore/`, `refactor/`, `test/`,
  `ci/`, `sec/`.
- **La CI doit être verte** avant merge : `gofmt`, `go vet`, `go build`,
  `go test -race`, les tests d'intégration PostgreSQL et `govulncheck`.
- **Une PR = un sujet** cohérent. Garder les diffs focalisés et relus.
- Le merge dans `main` se fait **via la PR** (jamais en `push` direct), une fois la
  revue et la CI validées.

### Avant d'ouvrir la PR (local)

```bash
export PATH=/usr/lib/go-1.26/bin:$PATH   # compiler avec un Go supporté (>= 1.26)
gofmt -l .            # doit ne rien afficher
go vet ./...
go test -race ./...
govulncheck ./...     # 0 vulnérabilité atteignable
```
