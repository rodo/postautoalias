# Installation

Guide d'installation de **postautoalias** sur un serveur Postfix + PostgreSQL.

Le bot n'est **pas un service** : il n'y a pas de processus permanent. Postfix l'exécute
à la demande, une fois par mail reçu sur l'adresse déclencheuse, via un transport
`pipe`. Il lit le message sur son entrée standard, crée l'alias, puis se termine avec un
code de sortie `sysexits.h` qui indique à Postfix quoi faire (livrer / rejeter / réessayer).

Dans tout ce guide, le domaine d'exemple est `exemple.com` : remplacez-le par le vôtre.

---

## 1. Prérequis

- Un serveur **Postfix** déjà fonctionnel, **autoritaire** pour le(s) domaine(s) des
  alias (ici `exemple.com`), avec le **support SASL sur le port submission (587)** :
  les expéditeurs doivent s'authentifier pour créer un alias.
- **PostgreSQL** ≥ 12, accessible depuis le serveur mail (local de préférence).
- **Go** ≥ 1.26 pour compiler (sur la machine de build ; le binaire produit est statique
  et n'a besoin d'aucune dépendance à l'exécution). Utilisez une version **supportée**
  (1.26 ou 1.27) : les versions antérieures ne reçoivent plus de correctifs de sécurité
  et embarqueraient une stdlib vulnérable dans le binaire.
- Le module Postfix `pgsql` (paquet `postfix-pgsql` sur Debian/Ubuntu).

```bash
sudo apt-get install postfix-pgsql    # Debian/Ubuntu
```

---

## 2. Récupérer le binaire

Deux options.

### Option A — binaire pré-compilé (recommandé)

Chaque tag `vX.Y.Z` publie des binaires **statiques** construits en CI avec un Go
récent et supporté (donc sans les vulnérabilités stdlib qu'un Go local trop ancien
embarquerait). Téléchargez l'archive correspondant à votre architecture depuis la page
[Releases](https://github.com/rodo/postautoalias/releases) :

```bash
VERSION=v1.0.0
curl -sSL -o postautoalias \
  "https://github.com/rodo/postautoalias/releases/download/${VERSION}/postautoalias_${VERSION}_linux_amd64"
# vérifier l'intégrité
curl -sSL -o checksums.txt \
  "https://github.com/rodo/postautoalias/releases/download/${VERSION}/checksums.txt"
sha256sum --ignore-missing -c checksums.txt
chmod +x postautoalias && ./postautoalias --version
```

### Option B — compiler soi-même

```bash
git clone https://github.com/rodo/postautoalias.git
cd postautoalias
go mod download
make build            # produit bin/postautoalias (statique, CGO désactivé)
```

Vérifiez :

```bash
file bin/postautoalias            # ... statically linked
./bin/postautoalias --version     # postautoalias <version> (commit ..., built ..., go1.27.5)
```

> La version est injectée au build (`git describe`). `make build VERSION=1.2.3`
> permet de la forcer. Pratique pour tracer ce qui est déployé :
> `/opt/postautoalias/bin/postautoalias --version`.

---

## 3. Base de données PostgreSQL

### 3.1 Rôles et base

On sépare deux identités (moindre privilège) :

- `postautoalias` — utilisée par le **bot** (lecture + insertion) ;
- `postfix_lookup` — utilisée par **Postfix** pour résoudre les alias (lecture seule).

```bash
sudo -u postgres psql <<'SQL'
CREATE ROLE postautoalias  LOGIN PASSWORD 'CHANGEZ_MOI_BOT';
CREATE ROLE postfix_lookup LOGIN PASSWORD 'CHANGEZ_MOI_LOOKUP';
CREATE DATABASE postautoalias OWNER postautoalias;
GRANT CONNECT ON DATABASE postautoalias TO postfix_lookup;
SQL
```

### 3.2 Schéma

La migration crée les tables et index. On l'applique en tant que **propriétaire** de la
base (`postautoalias`) :

```bash
psql "postgres://postautoalias:CHANGEZ_MOI_BOT@127.0.0.1/postautoalias" \
     -f migrations/0001_init.sql
```

### 3.3 Droits de lecture pour Postfix

Postfix n'a besoin que de **lire** la table `aliases` :

```bash
sudo -u postgres psql -d postautoalias <<'SQL'
GRANT USAGE  ON SCHEMA public       TO postfix_lookup;
GRANT SELECT ON aliases             TO postfix_lookup;
SQL
```

> Le rôle `postautoalias` est propriétaire des tables : il a déjà tous les droits
> nécessaires (SELECT sur `aliases`/`allowed_senders`, INSERT sur `aliases`/`audit_log`,
> et UPDATE sur `aliases` pour la commande `destroy` qui passe `active = FALSE`).
> Le traitement d'un mail n'exécute aucun DELETE ; seul `--purge-audit`, planifié
> (§10.2), supprime les anciennes lignes de `audit_log`.

---

## 4. Déployer le binaire et créer l'utilisateur système

```bash
# utilisateur système dédié, sans shell ni home de connexion
sudo useradd --system --no-create-home --shell /usr/sbin/nologin postautoalias

# binaire
sudo install -D -o root -g root -m 0755 bin/postautoalias /opt/postautoalias/bin/postautoalias
```

---

## 5. Configuration du bot

Le bot lit sa configuration dans **`/etc/postautoalias/config.json`** (chemin par
défaut). Pour utiliser un autre fichier, placez `--config CHEMIN` en premier sur la
ligne de commande, par exemple dans l'`argv` de `master.cf` (§7.2), car le transport
`pipe` de Postfix ne permet pas de passer de variable d'environnement simplement :

```
  argv=/opt/postautoalias/bin/postautoalias --config /etc/postautoalias/autre.json ${nexthop} ...
```

Priorité : `--config`, puis `POSTAUTOALIAS_CONFIG`, puis le chemin par défaut.

```bash
sudo install -d -o root -g postautoalias -m 0750 /etc/postautoalias
sudo install -o root -g postautoalias -m 0640 config.example.json /etc/postautoalias/config.json
sudo nano /etc/postautoalias/config.json
```

Exemple :

```json
{
  "database": { "dsn": "postgres://postautoalias:CHANGEZ_MOI_BOT@127.0.0.1/postautoalias?sslmode=disable" },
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
  },
  "audit": {
    "max_unauthenticated_per_hour": 1000,
    "retention_days": 365,
    "unauthenticated_retention_days": 30
  }
}
```

> Le fichier contient le mot de passe de la base : droits `0640`, groupe
> `postautoalias`, jamais en lecture pour tout le monde.

`alias.mode` choisit la forme des alias : `random` (défaut, opaque, ex.
`a1b2c3d4@exemple.com`) ou `word` (lisible, ex. `jean-pomme-radis@exemple.com` ou
`jean-pomme-42@exemple.com`, construit à partir du login SASL et d'une liste de mots
français embarquée). En mode `word`, l'alias révèle le login de l'expéditeur ; après
`max_attempts` collisions, le bot bascule sur un alias aléatoire. Une autre liste de
mots peut être embarquée à la compilation avec `make build WORDS=liste.txt` (un mot
par ligne, 3 à 6 lettres `a-z`). Voir `SPECIFICATIONS.md` §12.1.

`audit` borne la table `audit_log` (CWE-770). N'importe qui atteignant l'adresse
déclencheuse peut envoyer des tentatives non authentifiées : au plus
`max_unauthenticated_per_hour` d'entre elles sont enregistrées par heure glissante.
Au-delà, une seule ligne marqueur (`detail = "audit quota reached: …"`) indique que le
plafond a été atteint, et les tentatives suivantes ne vont plus que dans le journal
mail (toujours vues par fail2ban, §10.1). `retention_days` et
`unauthenticated_retention_days` sont appliqués par `--purge-audit` (§10.2). Une valeur
absente prend le défaut ci-dessus ; une valeur négative désactive la borne (lignes
illimitées, ou conservation sans fin).

Vérifier que la config se charge et que la base est joignable, avec l'utilisateur du bot :

```bash
sudo -u postautoalias /opt/postautoalias/bin/postautoalias --check
# config: OK (/etc/postautoalias/config.json)
# database: OK
```

Code de sortie `0` si tout va bien, `78` pour une erreur de config (fichier
absent, invalide ou DSN mal formé), `69` si la base est injoignable. Le DSN
n'est jamais affiché.

---

## 6. Autoriser des expéditeurs

Seules les identités **SASL** listées (et actives) dans `allowed_senders` peuvent créer
des alias.

```bash
psql "postgres://postautoalias:CHANGEZ_MOI_BOT@127.0.0.1/postautoalias" <<'SQL'
INSERT INTO allowed_senders (address, note) VALUES ('jean@exemple.com', 'admin');
SQL
```

Pour en désactiver un sans le supprimer :

```sql
UPDATE allowed_senders SET active = FALSE WHERE address = 'jean@exemple.com';
```

---

## 7. Configuration Postfix

Trois éléments : la **lecture** des alias (map pgsql), le **transport** vers le bot, et
le **routage** de l'adresse déclencheuse vers ce transport.

### 7.1 Lecture des alias (`virtual_alias_maps`)

Créez `/etc/postfix/pgsql-aliases.cf` (lu par Postfix, identité lecture seule) :

```ini
hosts    = 127.0.0.1
user     = postfix_lookup
password = CHANGEZ_MOI_LOOKUP
dbname   = postautoalias
query    = SELECT destination FROM aliases WHERE alias = '%s' AND active = TRUE
```

```bash
sudo chown root:postfix /etc/postfix/pgsql-aliases.cf
sudo chmod 0640 /etc/postfix/pgsql-aliases.cf
```

Dans `main.cf` :

```ini
virtual_alias_maps = pgsql:/etc/postfix/pgsql-aliases.cf
```

> ⚠️ **Si vous utilisez déjà des alias virtuels** (statiques ou autres), ne **remplacez
> pas** la valeur existante : Postfix consulte les maps `virtual_alias_maps` dans
> l'ordre, séparées par des espaces (ou des virgules). **Ajoutez** la map pgsql à la
> suite des vôtres. Par exemple, si vous aviez :
> ```ini
> virtual_alias_maps = hash:/etc/postfix/virtual
> ```
> remplacez par :
> ```ini
> virtual_alias_maps = hash:/etc/postfix/virtual pgsql:/etc/postfix/pgsql-aliases.cf
> ```
> Vérifiez la valeur effective avec `postconf virtual_alias_maps`. L'ordre n'a pas
> d'importance ici : les alias statiques et ceux de postautoalias vivent dans des
> espaces de noms disjoints (local-parts aléatoires), donc aucune collision.

> `%s` est le placeholder de Postfix ; son client pgsql échappe la valeur recherchée.
> C'est la seule requête que Postfix exécute lui-même.

### 7.2 Transport vers le bot (`master.cf`)

Ajoutez à la fin de `/etc/postfix/master.cf` :

```
postautoalias unix - n n - - pipe
  flags=DRhu user=postautoalias
  argv=/opt/postautoalias/bin/postautoalias ${nexthop} ${sender} ${recipient} ${domain} ${sasl_username} ${client_address}
```

L'ordre des arguments est important : le bot lit `${domain}` (4ᵉ), `${sasl_username}`
(5ᵉ) et `${client_address}` (6ᵉ). `${sasl_username}` est l'**identité authentifiée** :
c'est la seule source de confiance (l'en-tête `From` n'est jamais utilisé pour
l'autorisation). `${client_address}` est l'IP du client distant ; il n'intervient pas
dans l'autorisation, il n'est **journalisé** que sur les rejets pour permettre un
bannissement fail2ban (voir §10.1). Il est facultatif : si vous l'omettez, le bot
fonctionne mais les logs de rejet porteront `client=-`.

### 7.3 Router l'adresse déclencheuse

On route uniquement `alias@exemple.com` vers le transport du bot via `transport_maps`.

`main.cf` :

```ini
transport_maps = hash:/etc/postfix/transport
```

`/etc/postfix/transport` :

```
alias@exemple.com   postautoalias:
```

```bash
sudo postmap /etc/postfix/transport
```

> Important : `alias@exemple.com` ne doit **pas** être une entrée de `aliases` (sinon
> elle serait réécrite par `virtual_alias_maps` avant d'atteindre le transport). Les
> alias créés, eux, sont de simples local-parts aléatoires : ils ne collisionnent pas
> avec l'adresse déclencheuse.

#### Cas d'un domaine de mailbox virtuel (`virtual_mailbox_domains`)

Si le domaine de l'adresse déclencheuse est servi comme **domaine de mailbox virtuel**
(cas le plus courant des serveurs multi-domaines : mailcow, iRedMail, config manuelle…),
`transport_maps` **ne suffit pas**. Postfix valide le destinataire au stade `RCPT`
contre `virtual_mailbox_maps`, et comme `alias@exemple.com` n'y figure pas, il rejette
*avant* de router :

```
<alias@exemple.com>: Recipient address rejected: User unknown in virtual mailbox table
```

Pour confirmer la classe du domaine :

```bash
postconf virtual_mailbox_domains virtual_alias_domains virtual_mailbox_maps transport_maps
```

Il faut alors **déclarer l'adresse comme destinataire valide**, en plus de la router. La
valeur stockée ne sert qu'à passer la validation `RCPT` : `transport_maps` étant
prioritaire, la remise part vers le pipe et la « remise mailbox » n'a jamais lieu.

```bash
# 1. marquer l'adresse comme destinataire connu (map dédiée, ajoutée aux existantes)
echo 'alias@exemple.com   trigger' | sudo tee /etc/postfix/postautoalias_trigger
sudo postmap /etc/postfix/postautoalias_trigger
```

```ini
# main.cf — APPEND à la valeur existante, ne pas la remplacer
virtual_mailbox_maps = <vos_maps_existantes> hash:/etc/postfix/postautoalias_trigger
```

```bash
sudo postfix reload
# vérifications
postmap -q alias@exemple.com hash:/etc/postfix/postautoalias_trigger   # -> trigger (destinataire valide)
postmap -q alias@exemple.com hash:/etc/postfix/transport               # -> postautoalias: (routage)
```

> Alternative : déclarer l'adresse dans `virtual_alias_maps` (statique) la rendrait
> aussi valide, mais elle serait **réécrite** — il faudrait alors la mapper vers une
> adresse elle-même routée vers le pipe. La map `virtual_mailbox_maps` « dummy »
> ci-dessus est plus directe et sans effet de bord.

### 7.4 Exiger l'authentification (submission)

Les expéditeurs doivent passer par le port **submission (587)** authentifié. Vérifiez
dans `master.cf` que le service `submission` a bien :

```
submission inet n - y - - smtpd
  -o smtpd_sasl_auth_enable=yes
  -o smtpd_tls_security_level=encrypt
  -o smtpd_client_restrictions=permit_sasl_authenticated,reject
```

C'est ce qui garantit que `${sasl_username}` est renseigné quand le mail arrive au bot.

### 7.5 Bloquer le déclencheur en clair (anti-backscatter)

`transport_maps` route l'adresse déclencheuse **globalement** : elle s'applique aussi au
service **SMTP public (port 25)**, où l'authentification n'a pas lieu. Sans garde-fou, un
client non authentifié peut écrire à `alias@exemple.com` avec une enveloppe **falsifiée**
(`MAIL FROM`). Postfix **accepte et met en file** le message *avant* de le passer au bot ;
le bot le jette, mais à ce stade un rejet non nul ferait émettre à Postfix un **bounce vers
l'adresse falsifiée** — du *backscatter* envoyé à des tiers (CWE-406).

Deux protections, complémentaires :

1. **Le bot** jette silencieusement (exit `0`, aucun bounce) tout message sans
   `${sasl_username}` : il ne peut donc jamais amplifier de mail vers un tiers. C'est le
   filet de sécurité interne, mais il laisse Postfix mettre le message en file inutilement.

2. **Postfix** doit refuser le déclencheur dès l'étape `RCPT` pour les clients non
   authentifiés, pour que rien ne soit mis en file. Ajoutez une map de rejet, consultée
   **après** `permit_sasl_authenticated` dans les restrictions destinataires globales :

```bash
echo 'alias@exemple.com   REJECT trigger accepts authenticated submission only' \
  | sudo tee /etc/postfix/postautoalias_reject_unauth
sudo postmap /etc/postfix/postautoalias_reject_unauth
```

```ini
# main.cf — l'ordre compte : permit_sasl_authenticated court-circuite AVANT le rejet
smtpd_recipient_restrictions =
    permit_mynetworks
    permit_sasl_authenticated
    check_recipient_access hash:/etc/postfix/postautoalias_reject_unauth
    reject_unauth_destination
```

> Un expéditeur authentifié (submission) est accepté par `permit_sasl_authenticated` avant
> d'atteindre la map. Sur le port 25, soit l'auth n'est pas offerte, soit le client ne
> s'authentifie pas : il tombe sur le `REJECT`, et le déclencheur n'est joignable que par
> submission authentifié. Vérifiez :
>
> ```bash
> postmap -q alias@exemple.com hash:/etc/postfix/postautoalias_reject_unauth   # -> REJECT ...
> ```

> **Variante — classe de restriction réutilisable (et option « SASL strict »).** Plutôt
> qu'une map `REJECT` dédiée, on peut nommer l'intention via une *restriction class*,
> consultée **en tête** des restrictions destinataires :
>
> ```ini
> # main.cf
> smtpd_restriction_classes = require_sasl
> require_sasl = permit_sasl_authenticated, reject
>
> smtpd_recipient_restrictions =
>     check_recipient_access hash:/etc/postfix/postautoalias_trigger_auth
>     permit_mynetworks
>     permit_sasl_authenticated
>     reject_unauth_destination
> ```
>
> ```bash
> echo 'alias@exemple.com   require_sasl' \
>   | sudo tee /etc/postfix/postautoalias_trigger_auth
> sudo postmap /etc/postfix/postautoalias_trigger_auth
> ```
>
> Placée **en premier**, la map ne renvoie la classe que pour le déclencheur ; toutes les
> autres adresses retombent sur la chaîne normale. La classe tranche alors : authentifié →
> accepté, sinon → rejeté. Équivalent à la map `REJECT` ci-dessus, mais réutilisable et
> explicite.
>
> Attention : sous cette forme stricte, un client de `mynetworks` **non** authentifié est
> lui aussi refusé (le `permit_mynetworks` global est court-circuité pour le déclencheur).
> Pour conserver la confiance réseau, écrivez plutôt `require_sasl = permit_mynetworks,
> permit_sasl_authenticated, reject`. Les injections locales (`sendmail`/`pickup`) ne
> passent pas par `smtpd` et ne sont jamais concernées.

### 7.6 Recharger Postfix

```bash
sudo postfix check && sudo systemctl reload postfix
```

---

## 8. Test de bout en bout

Depuis un client mail **authentifié** comme `jean@exemple.com` (autorisé à l'étape 6),
envoyez à `alias@exemple.com` un message avec **`new` comme sujet** (la commande est lue
dans le sujet — voir « Commandes » ci-dessous).

Résultat attendu :

1. réception d'un mail de confirmation « Votre nouvel alias : `xxxxxxxx@exemple.com` » ;
2. une ligne en base :

```sql
SELECT alias, destination, created_by, created_at FROM aliases ORDER BY id DESC LIMIT 1;
SELECT at, outcome, sasl_user, alias FROM audit_log ORDER BY id DESC LIMIT 5;
```

3. l'alias fonctionne : un mail envoyé à `xxxxxxxx@exemple.com` est redirigé vers
   `jean@exemple.com`.

### Test manuel sans Postfix

Le bot peut aussi être lancé à la main, en lui passant un message sur l'entrée
standard. Il ne lit que deux en-têtes : `Subject` (la commande) et `From` (enregistré
seulement dans le journal d'audit) ; le corps est ignoré. Un exemple prêt à l'emploi est
fourni dans [`examples/message.eml`](../examples/message.eml) :

```
From: Jean Dupont <jean@exemple.com>
To: alias@exemple.com
Subject: new
Date: Wed, 23 Dec 2026 12:00:00 +0100
Message-ID: <test-0001@exemple.com>
MIME-Version: 1.0
Content-Type: text/plain; charset=utf-8

Le corps est ignoré par le bot : seule la commande du sujet compte.
```

Lancez-le avec les arguments du pipe Postfix (les trois premiers sont ignorés, d'où
les `-`) :

```bash
sudo -u postautoalias /opt/postautoalias/bin/postautoalias \
  --config /etc/postautoalias/config.json \
  - - - exemple.com jean@exemple.com 127.0.0.1 < examples/message.eml
echo $?   # 0 en cas de succès
```

`exemple.com` doit figurer dans `managed_domains` et `jean@exemple.com` dans
`allowed_senders`.

Ajoutez `--verbose` (en tête, avant ou après `--config`) pour afficher chaque étape
sur la sortie d'erreur : message lu, identité, contrôles de domaine et d'autorisation,
consommation des quotas, chaque alias essayé et les collisions, envoi du mail,
écriture de l'audit et code de sortie final. Le DSN n'est jamais affiché. Réservé au
débogage : dans `master.cf`, Postfix mettrait cette sortie dans ses logs et ses bounces.

```
[verbose +    0.4ms] config: OK, alias.mode=random managed_domains=["exemple.com"]
[verbose +    0.8ms] domain: "exemple.com" is managed
[verbose +    3.1ms] auth: "jean@exemple.com" is allowed
[verbose +    4.0ms] store: attempt 1/5: trying k3v9x2qa@exemple.com
...
[verbose +   12.6ms] exit: 0 (EX_OK)
```

> Ce test envoie un **vrai mail** : la confirmation (ou l'aide) part vers l'identité
> SASL (5ᵉ argument) via le `sendmail` local. Utilisez une adresse qui vous appartient.

### Commandes (dans le sujet)

| Sujet | Effet |
|---|---|
| `new` | crée un alias aléatoire redirigé vers vous |
| `destroy a1b2c3d4@exemple.com` | désactive un de **vos** alias |
| `list` | vous envoie la liste de **vos** alias avec leur date de création |
| *(autre / vide)* | renvoie un mail d'aide |

Les mails (confirmation, aide, erreur) ne partent qu'aux expéditeurs **authentifiés et
autorisés** ; sinon silence total.

---

## 9. Dépannage

Les livraisons apparaissent dans le journal Postfix. Les **rejets** (expéditeur non
authentifié ou non autorisé) sont en plus journalisés par le bot via syslog (facilité
`mail`, tag `postautoalias`), donc dans le même fichier :

```bash
sudo journalctl -u postfix -f
# ou
sudo tail -f /var/log/mail.log
# ne voir que les rejets du bot :
sudo grep -E 'postautoalias\[[0-9]+\]: rejected ' /var/log/mail.log
```

Exemple de lignes de rejet (exploitées par fail2ban, §10.1) :

```
hôte postautoalias[2451]: rejected unauthorized sender: client=203.0.113.7 sasl="jean@exemple.com" from="jean@exemple.com"
hôte postautoalias[2460]: rejected unauthenticated sender: client=203.0.113.9 from="pirate@ailleurs.net"
```

La table `audit_log` trace chaque tentative. Interprétation des codes de sortie
(colonne `outcome`) :

| Symptôme | Cause probable | Piste |
|---|---|---|
| `outcome = rejected_unauthenticated` | `${sasl_username}` vide | Le mail n'est pas passé par submission authentifié ; vérifier §7.4. Le bot le jette silencieusement (exit `0`, pas de bounce) ; bloquez-le aussi au `RCPT` (§7.5) |
| `outcome = rejected_unauthorized` | identité absente/inactive dans `allowed_senders` | Ajouter l'adresse (§6) |
| `outcome = rate_limited` | limite atteinte | Voir `rate_limits` (§5) et `audit_log.detail` (`scope/window`) |
| `outcome = error` + rejet temporaire | base injoignable, domaine non géré | Vérifier le DSN, `managed_domains`, PostgreSQL |
| Rien ne se passe | routage | Vérifier `transport_maps` + `postmap`, et que `alias@…` n'est pas dans `aliases` |

Codes de sortie (vers Postfix) : `0` succès **ou** rejet silencieux d'un mail non
authentifié (jeté sans bounce, pour ne pas renvoyer de *backscatter* à une enveloppe
falsifiée), `75` (EX_TEMPFAIL) → Postfix réessaie plus tard, `77` (EX_NOPERM) → rejet
permanent (expéditeur authentifié mais non autorisé, ou limite atteinte), `78`
(EX_CONFIG) → config illisible/invalide.

Test manuel du binaire (simule l'appel de Postfix) :

```bash
printf 'From: jean@exemple.com\r\nSubject: new\r\n\r\n' | \
  sudo -u postautoalias /opt/postautoalias/bin/postautoalias \
    "" "jean@exemple.com" "alias@exemple.com" "exemple.com" "jean@exemple.com" "203.0.113.7"
echo "exit=$?"
```

Le 6ᵉ argument (`203.0.113.7`) simule `${client_address}` ; il n'apparaît que dans les
lignes de rejet (syslog, tag `postautoalias`).

---

## 10. Sécurité / durcissement

- **Identité de confiance = SASL**, jamais l'en-tête `From` (anti-usurpation). Ne
  routez l'adresse déclencheuse que depuis un flux authentifié.
- **Deux rôles PostgreSQL** : Postfix n'a qu'un accès **lecture seule** à `aliases` ;
  le mot de passe exposé dans `pgsql-aliases.cf` ne permet rien d'autre.
- **Secrets** : `config.json` (`0640`, groupe `postautoalias`) et `pgsql-aliases.cf`
  (`0640`, groupe `postfix`) ne sont jamais lisibles par tout le monde.
- **Limites anti-abus** activées par défaut (§5) : elles bornent un compte autorisé
  compromis et un flood global. Ajustez selon l'usage réel.
- **Journal d'audit borné** (§5, §10.2) : les tentatives non authentifiées sont
  plafonnées par heure dans `audit_log`, et les anciennes lignes purgées
  régulièrement.
- **Utilisateur dédié non privilégié** (`postautoalias`, `nologin`) pour l'exécution.
- **TLS obligatoire** sur submission (`smtpd_tls_security_level=encrypt`) pour ne pas
  exposer les identifiants SASL.

### 10.1 Bannir les abus avec fail2ban

Le bot journalise chaque **rejet** sur syslog (facilité `mail`, tag `postautoalias`,
donc dans `/var/log/mail.log`) avec l'**IP du client** issue de `${client_address}` :

```
postautoalias[2451]: rejected unauthorized sender: client=203.0.113.7 sasl="jean@exemple.com" from="…"
postautoalias[2460]: rejected unauthenticated sender: client=203.0.113.9 from="…"
```

- `rejected unauthorized` : client **authentifié** mais absent de `allowed_senders`
  (identité SASL volée/non habilitée qui sonde l'adresse déclencheuse).
- `rejected unauthenticated` : client **sans SASL** atteignant le déclencheur. Si le
  blocage au `RCPT` (§7.5) est en place, ce cas ne devrait pas arriver ; la règle sert
  alors de filet et détecte les sondes.

> Prérequis : l'argument `${client_address}` doit figurer dans `master.cf` (§7.2),
> sinon les lignes portent `client=-` et fail2ban n'a aucune IP à bannir.

**Filtre** `/etc/fail2ban/filter.d/postautoalias.conf` :

```ini
[Definition]
# On bannit les deux types de rejet. Pour ne viser que les comptes autorisés
# compromis, remplacer "(?:unauthorized|unauthenticated)" par "unauthorized".
failregex = postautoalias(?:\[\d+\])?: rejected (?:unauthorized|unauthenticated) sender: client=<HOST>\b
ignoreregex =
```

**Jail** `/etc/fail2ban/jail.d/postautoalias.conf` :

```ini
[postautoalias]
enabled  = true
filter   = postautoalias
logpath  = /var/log/mail.log
backend  = auto
maxretry = 3
findtime = 1h
bantime  = 24h
# ports fermés au client banni (action iptables/nftables par défaut)
port     = smtp,submission,submissions
```

Vérifier le filtre sur les logs existants, puis (re)charger fail2ban :

```bash
# teste la regex et affiche les IP/among matchées (0 ban réel)
sudo fail2ban-regex /var/log/mail.log /etc/fail2ban/filter.d/postautoalias.conf

sudo systemctl reload fail2ban
sudo fail2ban-client status postautoalias
```

> Note : sur un serveur multi-domaines partagé, un même NAT peut masquer plusieurs
> clients légitimes derrière une IP. Ajustez `maxretry`/`findtime`/`bantime` et, au
> besoin, `ignoreip` pour vos plages de confiance.

### 10.2 Purger le journal d'audit

`audit_log` garde une ligne par requête. `--purge-audit` supprime les lignes plus
anciennes que `audit.retention_days`, et celles des tentatives non authentifiées plus
anciennes que `audit.unauthenticated_retention_days` (§5) :

```bash
sudo -u postautoalias /opt/postautoalias/bin/postautoalias --purge-audit
# audit: purged 1234 rows (retention_days=365, unauthenticated_retention_days=30)
```

Code de sortie `0` en cas de succès, `78` pour une erreur de config, `69` si la base
est injoignable ou si le DELETE échoue. À lancer chaque jour, par exemple avec un
timer systemd :

```ini
# /etc/systemd/system/postautoalias-purge-audit.service
[Unit]
Description=postautoalias: purge old audit_log rows

[Service]
Type=oneshot
User=postautoalias
ExecStart=/opt/postautoalias/bin/postautoalias --purge-audit
```

```ini
# /etc/systemd/system/postautoalias-purge-audit.timer
[Unit]
Description=Daily postautoalias audit_log purge

[Timer]
OnCalendar=daily
RandomizedDelaySec=1h
Persistent=true

[Install]
WantedBy=timers.target
```

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now postautoalias-purge-audit.timer
```

ou avec cron (`/etc/cron.d/postautoalias`) :

```
17 4 * * * postautoalias /opt/postautoalias/bin/postautoalias --purge-audit
```

---

## 11. Mise à jour

```bash
cd postautoalias && git pull
make build
sudo install -o root -g root -m 0755 bin/postautoalias /opt/postautoalias/bin/postautoalias
# pas de redémarrage de service : le prochain mail utilise déjà le nouveau binaire.
```

S'il y a de nouvelles migrations, appliquez-les avant de déployer le binaire :

```bash
psql "postgres://postautoalias:...@127.0.0.1/postautoalias" -f migrations/000X_xxx.sql
```
