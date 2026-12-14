# postautoalias

Bot Postfix de gestion d'alias par mail. Un expéditeur **authentifié (SASL)** et
**autorisé** envoie un mail à une adresse déclencheuse ; la **commande est lue dans le
sujet** et le bot répond par mail.

- Spécifications complètes : [`SPECIFICATIONS.md`](SPECIFICATIONS.md)
- Guide d'installation (PostgreSQL + Postfix pas à pas) : [`docs/INSTALLATION.md`](docs/INSTALLATION.md)

## Commandes (dans le sujet du mail)

| Sujet | Effet | Réponse |
|---|---|---|
| `new` | crée un alias aléatoire unique redirigé vers l'expéditeur | mail de confirmation avec l'alias |
| `destroy <alias>` | désactive un de **vos** alias (ex. `destroy a1b2c3d4@exemple.com`) | mail de confirmation |
| *(autre / vide)* | — | mail d'aide listant les commandes |

Un mail n'est **jamais** envoyé à un expéditeur non authentifié ou non autorisé (silence).
Les mails (confirmation, aide, erreur explicite) ne partent qu'aux expéditeurs autorisés.

## Principes

- **Go**, binaire statique, une seule dépendance externe (le driver PostgreSQL `pgx`).
- **Requêtes SQL paramétrées uniquement** — aucune donnée du mail n'est concaténée.
- Identité de confiance = **utilisateur SASL**, jamais l'en-tête `From` (anti-usurpation).
- **Limites anti-abus / anti-DDoS** par expéditeur et globales (heure/jour/an/total),
  appliquées de façon atomique (verrou consultatif + comptage + insertion en une
  transaction).

## Arborescence

```
cmd/postautoalias/      point d'entrée (invoqué par le transport pipe Postfix)
internal/
  alias/                génération CSPRNG de l'alias
  config/               chargement/validation de la config JSON
  core/                 types et erreurs partagés (aucune dépendance)
  exitcode/             codes sysexits.h (bounce vs retry)
  handler/              orchestration (testable via interfaces)
  mailer/               envoi via sendmail local
  mailmsg/              parsing du mail + construction de la confirmation
  store/                couche PostgreSQL (pgx) — seule à importer le driver
migrations/             schéma SQL
```

## Démarrage

```bash
# dépendances + build
go mod download
make build
./bin/postautoalias --version    # postautoalias v1.1.0 (commit abc1234, built ..., go1.27.5)

# base de données
createdb postautoalias
psql "postgres:///postautoalias" -f migrations/0001_init.sql

# autoriser un expéditeur
psql "postgres:///postautoalias" \
  -c "INSERT INTO allowed_senders (address) VALUES ('jean@exemple.com');"

# configuration
cp config.example.json /etc/postautoalias/config.json   # puis éditer
```

Le bot lit sa config depuis `POSTAUTOALIAS_CONFIG` (défaut :
`/etc/postautoalias/config.json`).

## Tests

```bash
make test          # go test -race ./...
```

Les tests unitaires couvrent la génération d'alias, la logique de rate limiting, le
chargement de config, le parsing/rendu des mails et l'orchestration du handler (via des
fakes, sans base ni serveur mail).

### Tests d'intégration PostgreSQL

La couche `store` est couverte par des tests d'intégration gated par le build tag
`integration`. Ils appliquent la migration, puis vérifient sur une vraie base :
autorisation, création d'alias, unicité/collision (`ErrExhausted`), limites par
expéditeur et globales (`ErrRateLimited`), et l'audit. Sans `POSTAUTOALIAS_TEST_DSN`
ils sont simplement ignorés.

```bash
# base jetable (les tables sont TRUNCATE entre chaque test)
export POSTAUTOALIAS_TEST_DSN='postgres://user:pass@localhost:5432/db?sslmode=disable'
go test -tags=integration -race ./internal/store/...
```

Les deux suites tournent en CI (GitHub Actions, `.github/workflows/ci.yml`) : un job
`test` (unitaires + gofmt + vet + build) et un job `integration` avec un service
PostgreSQL.

## Intégration Postfix

Voir `SPECIFICATIONS.md` §5. En résumé :

- `virtual_alias_maps = pgsql:/etc/postfix/pgsql-aliases.cf` (lecture des alias) ;
- un transport `pipe` dans `master.cf` qui invoque `bin/postautoalias` avec
  `${nexthop} ${sender} ${recipient} ${domain} ${sasl_username}` ;
- routage de l'adresse déclencheuse vers ce transport.
