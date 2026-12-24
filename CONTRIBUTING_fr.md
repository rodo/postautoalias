# Contribuer

> 🇬🇧 An English version of this guide is available: [`CONTRIBUTING.md`](CONTRIBUTING.md).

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

### Fuzzing

Les fonctions qui lisent des données fournies par l'expéditeur ont des cibles de
fuzzing natives Go (`Fuzz*` dans `internal/mailmsg/fuzz_test.go`). `go test` ne
rejoue que leur corpus (`f.Add` + `testdata/fuzz/`). Le fuzzing proprement dit
n'est **pas** lancé sur les PR : il tourne uniquement dans le workflow `Release`,
60 s par cible. Pour lancer une cible en local :

```bash
go test ./internal/mailmsg/ -run='^$' -fuzz='^FuzzParse$' -fuzztime=1m
```

Une entrée qui fait échouer une cible est écrite dans
`internal/mailmsg/testdata/fuzz/<Cible>/` (et affichée dans les logs du
workflow) : corriger le bug et **commiter ce fichier**, il devient un test de
non-régression. Un échec de fuzzing en release bloque l'envoi des binaires, mais
le tag et la GitHub Release ont déjà été créés par release-please : publier un
correctif pour obtenir une nouvelle release complète.

### Releases (release-please)

Les versions sont calculées automatiquement par
[release-please](https://github.com/googleapis/release-please) à partir des
messages de commit, qui doivent donc suivre les **Conventional Commits** :

| Préfixe du commit | Effet sur la version | Section du CHANGELOG |
|---|---|---|
| `feat:` | mineure (1.2.0 → 1.3.0) | Features |
| `fix:` | patch | Bug Fixes |
| `sec:` | patch | Security |
| `perf:`, `docs:` | patch | Performance, Documentation |
| `refactor:`, `test:`, `ci:`, `chore:` | patch, non listés | — |
| `feat!:` ou pied `BREAKING CHANGE:` | majeure | — |

À chaque merge sur `main`, release-please ouvre ou met à jour une PR de release
(`chore(main): release x.y.z`) avec la version suivante et le `CHANGELOG.md`.
**Merger cette PR** crée le tag `vx.y.z` et la GitHub Release ; le workflow
`Release` y attache alors les binaires `linux/amd64` et `linux/arm64` et
`checksums.txt`. Ne plus créer de tag à la main.
