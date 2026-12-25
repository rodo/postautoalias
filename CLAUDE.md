# Notes pour les agents (Claude Code)

## Règle absolue : jamais de commit sur `main`

Toute modification passe par une **branche dédiée tirée d'un `main` à jour** puis une
**Pull Request**. Ne jamais `git commit`/`git push` sur `main` directement.

```bash
git checkout main && git pull --ff-only origin main
git checkout -b <type>/<slug>      # feat/ fix/ docs/ chore/ refactor/ test/ ci/ sec/
# ... commits ...
git push -u origin <type>/<slug>
gh pr create --fill --base main
```

Voir [`CONTRIBUTING_fr.md`](CONTRIBUTING_fr.md) (English: [`CONTRIBUTING.md`](CONTRIBUTING.md)) pour le détail.

## Build & vérifications

- Compiler avec un Go **supporté** (≥ 1.26). En local : `export PATH=/usr/lib/go-1.26/bin:$PATH`.
- Avant toute PR : `gofmt -l .` (vide), `go vet ./...`, `go test -race ./...`,
  `govulncheck ./...` (0 atteignable).
- Tests d'intégration PostgreSQL : build tag `integration`, pilotés par
  `POSTAUTOALIAS_TEST_DSN` (voir `README.md`).

## Rappels projet

- Une seule dépendance externe directe (`pgx`). Rester minimal.
- **Requêtes SQL paramétrées uniquement**, jamais de concaténation.
- Identité de confiance = utilisateur **SASL**, jamais l'en-tête `From`.
