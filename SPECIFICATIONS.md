# postautoalias — Spécifications

Bot de création automatique d'alias Postfix. Un expéditeur autorisé envoie un mail
à une adresse déclencheuse ; le bot crée un nouvel alias (adresse jetable/aléatoire)
qui redirige vers l'adresse de l'expéditeur, l'enregistre en base, et renvoie l'alias
créé par mail de confirmation à l'expéditeur.

---

## 1. Vue d'ensemble

```
┌──────────────┐   1. mail authentifié (SASL)    ┌─────────────────┐
│  Expéditeur  │ ──────────────────────────────▶ │     Postfix     │
│ (autorisé)   │   vers alias@<son-domaine>       │  (submission)   │
└──────────────┘                                  └────────┬────────┘
       ▲                                                   │ 2. transport pipe
       │ 4. mail de confirmation                           ▼
       │    (contient le nouvel alias)            ┌─────────────────┐
       │                                          │  postautoalias  │
       └──────────────────────────────────────────│      (bot)      │
                                                   └────────┬────────┘
                                                            │ 3. INSERT alias
                                                            ▼
                                                   ┌─────────────────┐
                                                   │   PostgreSQL    │
                                                   │  (virtual maps) │◀── Postfix lit
                                                   └─────────────────┘    les alias ici
```

Le même serveur Postfix **crée** les alias (via le bot) et **les utilise** (virtual
alias maps PostgreSQL) pour router le courrier entrant vers les adresses réelles.

---

## 2. Décisions arrêtées

| Sujet | Choix |
|---|---|
| Intégration Postfix | **Transport pipe / alias** : un mail vers une adresse dédiée déclenche le bot en temps réel |
| Déclenchement | Mail envoyé à une adresse déclencheuse (ex. `alias@<domaine>`) |
| Génération de l'alias | `alias.mode` : **`random`** (défaut, localpart opaque, ex. `a1b2c3d4@domaine`) ou **`word`** (lisible, ex. `jean-pomme-radis@domaine`, voir §12.1) |
| Cible de l'alias | **Adresse From** de l'expéditeur (chaque alias appartient à son créateur) |
| Backend de stockage | **PostgreSQL** (lu par Postfix via `pgsql` maps + par le bot) |
| Unicité | Contrainte `UNIQUE` sur l'alias ; impossible de créer deux fois le même |
| Autorisation | **SMTP AUTH (SASL)** : seul un utilisateur authentifié est accepté |
| Liste des autorisés | **Table PostgreSQL** `allowed_senders` (gérable dynamiquement) |
| Domaine des alias | **Même domaine que l'expéditeur** (serveur multi-domaines) |
| Langage d'implémentation | **Go** : binaire statique, 0 dépendance runtime, sûreté mémoire, stdlib riche |
| Accès SQL | **Requêtes paramétrées uniquement** (placeholders `$1, $2…`), jamais de concaténation |
| Anti-abus / anti-DDoS | Limites de création **par expéditeur** et **globales** (heure/jour/an/total), appliquées en transaction atomique |
| Commandes | Lues dans le **sujet** : `new`, `destroy <alias>`, `list`, sinon **aide** (voir §10) |

---

## 3. Flux fonctionnel détaillé

1. **Réception** — Un expéditeur, authentifié par SASL sur le port submission (587),
   envoie un mail à l'adresse déclencheuse de son domaine, p. ex.
   `alias@exemple.com`.

2. **Remise au bot** — Postfix route cette adresse vers un **transport pipe** dédié
   qui exécute le bot en lui passant le message complet sur l'entrée standard, ainsi
   que les métadonnées d'enveloppe (`SASL_USERNAME`, `SENDER`, `RECIPIENT`,
   `DOMAIN`) via les variables du pipe.

3. **Autorisations** — Le bot vérifie que :
   - le message est bien authentifié (présence de `SASL_USERNAME` / en-tête
     `Authentication-Results` selon la config) ;
   - l'identité authentifiée figure dans la table `allowed_senders` et est `active` ;
   - le domaine cible est un domaine géré par le serveur.
   Si une vérification échoue → **rejet** (voir §7, gestion des erreurs).

4. **Détermination de la cible** — L'alias redirigera vers l'adresse **From** de
   l'expéditeur (= l'identité authentifiée). On utilise l'adresse authentifiée comme
   source de vérité, pas l'en-tête `From` brut (anti-usurpation).

5. **Génération de l'alias** — Le bot génère un localpart aléatoire (voir §6) sur
   le **domaine de l'expéditeur** : `<random>@exemple.com`.

6. **Contrôle des quotas + insertion atomique** — Dans **une seule transaction** :
   verrou consultatif par expéditeur (`pg_advisory_xact_lock`), vérification des
   limites de création (voir §8), puis `INSERT` de l'alias dans la table `aliases`.
   En cas de collision (violation de `UNIQUE`), régénération et réessai (voir §6).
   Si une limite est atteinte → **rejet**, aucune insertion (voir §8).

7. **Confirmation** — Le bot renvoie un mail à l'expéditeur contenant le nouvel
   alias créé, pour qu'il en prenne connaissance.

8. **Utilisation** — À partir de cet instant, tout mail entrant vers
   `<random>@exemple.com` est redirigé par Postfix (virtual alias map PostgreSQL)
   vers l'adresse réelle de l'expéditeur.

---

## 4. Modèle de données (PostgreSQL)

### Table `aliases`
```sql
CREATE TABLE aliases (
    id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    alias         TEXT        NOT NULL,               -- localpart@domaine complet
    destination   TEXT        NOT NULL,               -- adresse réelle (From)
    domain        TEXT        NOT NULL,               -- domaine de l'alias
    created_by    TEXT        NOT NULL,               -- identité SASL ayant créé l'alias
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    active        BOOLEAN     NOT NULL DEFAULT TRUE,
    CONSTRAINT aliases_alias_unique UNIQUE (alias)    -- interdit le doublon
);

CREATE INDEX aliases_destination_idx ON aliases (destination);
CREATE INDEX aliases_created_by_idx  ON aliases (created_by);
-- Index composite pour le comptage par fenêtre temporelle (rate limiting, §8)
CREATE INDEX aliases_creator_time_idx ON aliases (created_by, created_at);
CREATE INDEX aliases_created_at_idx   ON aliases (created_at);
```

### Table `allowed_senders`
```sql
CREATE TABLE allowed_senders (
    id          BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    address     TEXT        NOT NULL,                 -- identité SASL autorisée
    active      BOOLEAN     NOT NULL DEFAULT TRUE,
    added_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    note        TEXT,
    CONSTRAINT allowed_senders_address_unique UNIQUE (address)
);
```

### (Optionnel) Table `audit_log`
Trace chaque tentative (acceptée ou rejetée) pour exploitation/sécurité :
```sql
CREATE TABLE audit_log (
    id           BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    sasl_user    TEXT,
    from_header  TEXT,
    outcome      TEXT        NOT NULL,     -- created | destroyed | destroy_failed | help | listed | rejected_unauthorized | rejected_unauthenticated | rate_limited | error
    alias        TEXT,
    detail       TEXT
);
```

La table est bornée (CWE-770) :
- les tentatives **non authentifiées** sont enregistrées au plus
  `audit.max_unauthenticated_per_hour` fois par heure glissante (défaut 1000). La
  première tentative au-delà écrit une ligne marqueur
  (`detail = "audit quota reached: …"`) ; les suivantes ne vont qu'au syslog ;
- `postautoalias --purge-audit`, planifié, supprime les lignes plus anciennes que
  `audit.retention_days` (défaut 365) et les tentatives non authentifiées plus
  anciennes que `audit.unauthenticated_retention_days` (défaut 30). Une valeur
  négative désactive la borne correspondante.

---

## 5. Intégration Postfix

### Virtual alias maps (utilisation des alias)
`main.cf` :
```
virtual_alias_maps = pgsql:/etc/postfix/pgsql-aliases.cf
```
`pgsql-aliases.cf` :
```
hosts    = 127.0.0.1
user     = postfix
password = ****
dbname   = postautoalias
query    = SELECT destination FROM aliases WHERE alias = '%s' AND active = TRUE
```

### Transport pipe (déclenchement du bot)
`master.cf` :
```
postautoalias unix - n n - - pipe
  flags=FR user=postautoalias argv=/opt/postautoalias/bin/handle
  ${nexthop} ${sender} ${recipient} ${domain} ${sasl_username}
```
Routage de l'adresse déclencheuse vers ce transport (transport map ou
`virtual`/`transport_maps`), p. ex. `alias@exemple.com → postautoalias:`.

> La liste exacte des variables passées (`sasl_username`, etc.) sera adaptée selon
> le flag/version Postfix retenu. L'identité authentifiée est l'information clé.

---

## 6. Génération de l'alias aléatoire

- **Charset** : `[a-z0-9]` (évite confusions ; pas de caractères spéciaux dans le localpart).
- **Longueur** : 8 caractères par défaut (configurable). ~2.8e12 combinaisons.
- **Source** : générateur cryptographiquement sûr (`secrets` / CSPRNG).
- **Collision** : contrainte `UNIQUE` en base → en cas d'échec d'INSERT, régénérer.
  Nombre maximal de tentatives : **5** (configurable). Au-delà → erreur + log.
- **Domaine** : celui de l'expéditeur / de l'adresse déclencheuse.

---

## 7. Sécurité & gestion des erreurs

| Cas | Comportement |
|---|---|
| Mail non authentifié (pas de SASL) | Jeté **silencieusement** (exit `OK`, aucun bounce). Aucun alias créé. Log `rejected_unauthenticated`. L'enveloppe pouvant être falsifiée, un rejet non nul ferait émettre un bounce vers un tiers (*backscatter*, CWE-406). Postfix doit aussi refuser le déclencheur au `RCPT` pour les clients non authentifiés (cf. INSTALLATION §7.5). |
| Authentifié mais absent de `allowed_senders` (ou `active=false`) | Rejet. Log `rejected_unauthorized`. Optionnel : mail poli « non autorisé ». |
| Domaine cible non géré par le serveur | Rejet. Log + erreur. |
| Limite de création atteinte (par expéditeur ou globale) | Rejet, aucune insertion. Log `rate_limited`. Optionnel : mail « limite atteinte ». **Pas** de `EX_TEMPFAIL` (éviter un retry storm qui amplifierait le flood). |
| Collision d'alias | Régénération, jusqu'à N tentatives. |
| Erreur DB / insertion impossible après N tentatives | Erreur ; exit code adapté pour que Postfix diffère (`EX_TEMPFAIL`) plutôt que bounce. |
| Boucle de mail (confirmation déclenche le bot) | L'adresse de confirmation n'est pas l'adresse déclencheuse ; ignorer tout mail dont le From est le bot lui-même. |

**Principes :**
- L'identité de confiance est **l'utilisateur SASL**, jamais l'en-tête `From` brut.
- Codes de sortie du bot conformes à `sysexits.h` pour que Postfix distingue une
  erreur permanente (bounce) d'une temporaire (retry) :
  `EX_TEMPFAIL (75)` pour les erreurs transitoires (DB down), `EX_NOPERM (77)` ou
  bounce explicite pour les rejets d'autorisation.
- Toute action est journalisée (syslog + table `audit_log`).

---

## 8. Limites anti-abus (rate limiting / anti-DDoS)

Objectif : contenir un **compte autorisé compromis** (dimension *par expéditeur*) et
un **flood global** (dimension *globale*, backstop). Les limites comptent les
**créations** (lignes de `aliases`) dans une fenêtre glissante, indépendamment de
l'état `active` (empêche le contournement par création/suppression).

### Dimensions

- **Par expéditeur** (clé = identité SASL `created_by`) : fenêtres heure / jour / an + total à vie.
- **Globale** (toutes identités confondues) : mêmes fenêtres, en garde-fou.

Une création n'est acceptée que si **aucune** limite (par expéditeur *et* globale)
n'est dépassée.

### Valeurs proposées — usage **très faible**

Volontairement basses ; toutes configurables (§12).

| Fenêtre | Par expéditeur | Globale (backstop) |
|---|---|---|
| Heure | 3 | 10 |
| Jour | 10 | 50 |
| An | 300 | 2 000 |
| Total (à vie) | 500 | 5 000 |

> Repère : 10/jour par expéditeur couvre largement un usage réel « très faible » tout
> en bloquant un script qui tenterait d'en générer des milliers. Ajuster si besoin.

### Application (atomique, anti-race)

Le contrôle et l'insertion se font dans **la même transaction** (cf. §3 étape 6) pour
éviter qu'un envoi concurrent ne dépasse la limite :

```go
// 1) sérialiser les créations d'un même expéditeur
_, _ = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, saslUser)

// 2) compter sur fenêtre glissante — requête PARAMÉTRÉE
const qCountSender = `
  SELECT count(*) FROM aliases
  WHERE created_by = $1 AND created_at >= now() - $2::interval`
var n int
_ = tx.QueryRow(ctx, qCountSender, saslUser, "1 hour").Scan(&n)
if n >= cfg.PerSender.Hour { /* rate_limited → rollback + rejet */ }
// … idem jour / an / total, puis mêmes comptes sans filtre created_by pour le global …

// 3) si tout passe : INSERT (+ retry collision), puis COMMIT
```

- Le **verrou consultatif** (`pg_advisory_xact_lock`) sérialise les créations d'un
  même expéditeur → pas de dépassement par concurrence.
- Pour le plafond **global**, un verrou consultatif sur une clé fixe peut être pris
  en complément si le volume concurrent le justifie (optionnel vu le faible usage).
- Comptages toujours en **requêtes paramétrées** (`$1`, `$2::interval`), jamais de
  concaténation.

### Comportement en cas de dépassement

- **Rejet** sans insertion, `outcome = rate_limited` dans `audit_log`.
- **Pas** de `EX_TEMPFAIL` : on ne demande pas à Postfix de réessayer (cela
  amplifierait le flood). Rejet permanent, éventuellement mail « limite atteinte »
  si `notify_rate_limited` est activé.

---

## 9. Mail de confirmation

Envoyé à l'expéditeur (adresse authentifiée) après création réussie.

- **De** : adresse système du bot (ex. `alias-bot@exemple.com`), distincte de
  l'adresse déclencheuse pour éviter toute boucle.
- **À** : adresse réelle de l'expéditeur.
- **Sujet** : `Votre nouvel alias : <random>@exemple.com`
- **Corps** (exemple) :
  ```
  Bonjour,

  Un nouvel alias vient d'être créé à votre demande :

      <random>@exemple.com   →   <votre-adresse>

  Tout message envoyé à cet alias vous sera transféré.

  — postautoalias
  ```
- Envoi via `sendmail`/SMTP local pour rester dans le flux Postfix.

---

## 10. Commandes par sujet

La commande est lue dans le **sujet** du mail déclencheur (parsing strict,
mot-clé insensible à la casse) :

| Sujet | Commande | Effet |
|---|---|---|
| `new` | création | crée un alias aléatoire redirigé vers l'identité SASL (§6, rate-limité §8) |
| `destroy <alias>` | désactivation | passe `active = FALSE` sur un alias **dont l'expéditeur est propriétaire** (adresse complète, domaine géré) |
| `list` | liste | renvoie un mail listant les alias **créés par l'expéditeur** (actifs et inactifs), du plus récent au plus ancien, avec leur date de création et leur état |
| *(autre / vide / malformé)* | aide | renvoie un mail listant les commandes |

Règles de parsing (`mailmsg.ParseCommand`) : sujet découpé en tokens ;
`new` et `list` exigent exactement 1 token, `destroy` exactement 2 (le 2ᵉ = adresse
complète de l'alias). Tout le reste → aide.

### Matrice des mails émis

Un mail n'est émis **que** vers un expéditeur **authentifié ET autorisé**. Les
non-authentifiés / non-autorisés restent **silencieux** (aucune fuite d'info).

| Situation | Mail émis | Code de sortie |
|---|---|---|
| `new` sous quota | ✅ confirmation | `OK` |
| `new`, quota dépassé | ❌ (silencieux, log `rate_limited`) | `NoPerm` |
| `destroy` réussi (propriétaire, actif) | ✅ confirmation | `OK` |
| `destroy` introuvable / pas le vôtre / déjà inactif / adresse invalide | ✅ **erreur explicite** | `OK` |
| `list` | ✅ liste de vos alias | `OK` |
| commande inconnue / absente / malformée | ✅ **aide** | `OK` |
| non authentifié (SASL absent) | ❌ silencieux | `OK` (jeté, pas de bounce — anti-backscatter) |
| authentifié mais non autorisé | ❌ silencieux | `NoPerm` |
| erreur DB / envoi | ❌ (log) | `TempFail` |

Propriété d'autorisation de `destroy` : **propriétaire uniquement**
(`created_by == identité SASL`). La désactivation est immédiate côté Postfix car la
map `virtual_alias_maps` filtre `active = TRUE`.

> La désactivation ne supprime pas la ligne (conservée pour l'audit et pour que les
> compteurs de rate limiting ne soient pas contournables par create/destroy). Le bot
> exécute donc désormais un `UPDATE` sur `aliases` (le rôle propriétaire l'a déjà).

Portée de `list` : **propriétaire uniquement** (`created_by == identité SASL`) ;
aucun alias d'un autre expéditeur n'est jamais divulgué. La réponse est bornée aux
500 alias les plus récents (le total réel est indiqué) pour garder une taille de
mail maîtrisée. `list` ne modifie rien et n'est pas soumis aux quotas de création ;
chaque appel est journalisé (`outcome = listed`).

---

## 11. Stack technique (Go)

**Langage** : Go — compilé en **binaire statique unique**, aucune dépendance runtime
sur le serveur mail, sûreté mémoire, démarrage rapide (adapté au pipe qui lance un
process par mail).

**Dépendances** réduites au strict minimum :

| Besoin | Paquet | Origine |
|---|---|---|
| Parsing du mail (stdin) | `net/mail` | stdlib |
| Envoi du mail de confirmation | `net/smtp` (ou `sendmail` local) | stdlib |
| Aléatoire cryptographique | `crypto/rand` | stdlib |
| Codes de sortie | `os` (`os.Exit`) | stdlib |
| Accès PostgreSQL | `github.com/jackc/pgx/v5` | **seule dépendance externe** |

> Seule dépendance tierce : le driver PostgreSQL. Tout le reste est en stdlib →
> surface d'approvisionnement (supply chain) minimale. Les dépendances sont figées
> via `go.mod`/`go.sum` (checksums vérifiés).

### Règle SQL : requêtes paramétrées obligatoires

**Aucune** construction de requête par concaténation / `fmt.Sprintf` avec des données
issues du mail. Toute valeur provenant de l'extérieur (identité SASL, domaine, alias,
destination) passe par un **placeholder** `$n`, le driver se chargeant de l'échappement.

```go
// ✅ Correct — valeurs passées en paramètres
const qInsert = `INSERT INTO aliases (alias, destination, domain, created_by)
                 VALUES ($1, $2, $3, $4)`
_, err := conn.Exec(ctx, qInsert, alias, destination, domain, saslUser)

const qAllowed = `SELECT 1 FROM allowed_senders
                  WHERE address = $1 AND active = TRUE`
row := conn.QueryRow(ctx, qAllowed, saslUser)

// ❌ Interdit — injection SQL
// query := "INSERT INTO aliases (alias) VALUES ('" + alias + "')"
```

La détection de collision d'alias s'appuie sur l'**erreur de contrainte unique**
retournée par PostgreSQL (`SQLSTATE 23505`), pas sur un `SELECT` préalable
(évite une race condition) :

```go
if pgErr, ok := err.(*pgconn.PgError); ok && pgErr.Code == "23505" {
    // collision → régénérer et réessayer (max_attempts)
}
```

### Build & exécution
- `CGO_ENABLED=0 go build` → binaire statique.
- Exécuté par Postfix sous un **user système dédié non privilégié** (`postautoalias`).
- Le binaire lit la config (§12), le mail sur stdin, les métadonnées d'enveloppe en
  arguments du pipe.

---

## 12. Configuration du bot

### 12.1 Alias lisibles (`alias.mode = "word"`)

L'alias est construit à partir de l'identité SASL et d'une liste de mots embarquée
dans le binaire. Le générateur (CSPRNG) choisit au hasard l'une des deux formes :

- `<préfixe>-<mot>-<mot>` (ex. `jean-pomme-radis`) ;
- `<préfixe>-<mot>-<NN>`, NN de `00` à `99` (ex. `jean-pomme-42`).

Le **préfixe** est la partie gauche de l'identité SASL, coupée au premier `+`, en
minuscules, réduite à `[a-z0-9._-]` (sans point en tête, en fin ni doublé) et tronquée
pour que la partie locale ne dépasse jamais 64 caractères.

La **liste par défaut** (`internal/wordlist/fr.txt`, ~2 800 mots) contient des noms
communs français de 3 à 6 lettres sans accent, tirés de Lexique 3.83 (CC BY-SA 4.0),
hors mots vulgaires ou sensibles ; elle est régénérable avec `scripts/wordlist/gen.py`.
Une autre liste peut être embarquée à la compilation : `make build WORDS=liste.txt`
(un mot par ligne, 3 à 6 lettres `a-z`).

**Collisions** : `max_attempts` alias lisibles sont essayés, puis `max_attempts` alias
aléatoires (mode `random`). Une identité sans préfixe utilisable passe directement en
aléatoire.

> Ce mode **révèle l'identité** de l'expéditeur dans l'alias et réduit l'espace des
> possibles (~8 millions d'alias par utilisateur avec la liste par défaut, contre
> 36⁸ ≈ 2,8·10¹² en aléatoire) : un tiers qui connaît un alias peut en deviner
> d'autres plus facilement.

Fichier de config **JSON** (ex. `/etc/postautoalias/config.json`). Le format JSON est
choisi volontairement : il est pris en charge par la stdlib Go (`encoding/json`), ce
qui évite d'ajouter une dépendance de parsing et préserve la promesse « une seule
dépendance externe (le driver PostgreSQL) ». Voir `config.example.json`.
```json
{
  "database": { "dsn": "postgres://postautoalias@127.0.0.1/postautoalias" },
  "alias": { "mode": "random", "length": 8, "charset": "abcdefghijklmnopqrstuvwxyz0123456789", "max_attempts": 5 },
  "mail": {
    "bot_from": "alias-bot@exemple.com",
    "confirmation_subject": "Votre nouvel alias : {alias}"
  },
  "managed_domains": ["exemple.com"],
  "notify_unauthorized": false,
  "notify_rate_limited": false,
  "rate_limits": {
    "per_sender": { "hour": 3, "day": 10, "year": 300, "total": 500 },
    "global":     { "hour": 10, "day": 50, "year": 2000, "total": 5000 }
  }
}
```

---

## 13. Points à confirmer / hypothèses

Ces éléments sont des **valeurs par défaut** proposées, à valider :

1. **Nom de l'adresse déclencheuse** : `alias@<domaine>` par défaut.
2. **Longueur du suffixe aléatoire** : 8 caractères.
3. **Mail de refus aux non-autorisés** : désactivé par défaut (silencieux) pour ne
   pas révéler l'existence du service — à activer si souhaité.
4. **Suppression/désactivation d'alias** : hors périmètre de la v1 (le bot ne fait que
   créer). À prévoir en v2 si besoin (ex. mail à `unalias@...`).
5. **Quotas / rate limiting** : actés en v1 (voir §8), valeurs « usage très faible »
   par défaut (3/h, 10/j, 300/an, 500 total par expéditeur ; 10/h, 50/j, 2000/an,
   5000 total en global). À ajuster selon l'usage réel constaté.

---

## 14. Périmètre / hors périmètre

**Inclus (v1)**
- Création d'alias aléatoires déclenchée par mail authentifié.
- Vérification d'autorisation via `allowed_senders`.
- Unicité garantie en base.
- **Limites anti-abus / anti-DDoS** (par expéditeur + globales, heure/jour/an/total).
- Mail de confirmation.
- Journalisation.

**Inclus (v2)**
- **Commandes par sujet** : `new`, `destroy <alias>`, `list`, aide (voir §10).
- **Désactivation d'alias** par mail (`destroy`, propriétaire uniquement).
- Mails d'aide et d'erreur explicites (aux expéditeurs autorisés uniquement).

**Hors périmètre**
- Interface d'administration (listing, gestion web).
- Expiration automatique des alias.
- Réactivation d'un alias désactivé par mail.
