-- postautoalias — schéma initial
-- Appliquer avec : psql "$DSN" -f migrations/0001_init.sql

BEGIN;

-- Alias créés, lus par Postfix (virtual_alias_maps) et par le bot.
CREATE TABLE IF NOT EXISTS aliases (
    id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    alias         TEXT        NOT NULL,               -- localpart@domaine complet
    destination   TEXT        NOT NULL,               -- adresse réelle (identité SASL)
    domain        TEXT        NOT NULL,               -- domaine de l'alias
    created_by    TEXT        NOT NULL,               -- identité SASL créatrice
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    active        BOOLEAN     NOT NULL DEFAULT TRUE,
    CONSTRAINT aliases_alias_unique UNIQUE (alias)    -- interdit le doublon
);

CREATE INDEX IF NOT EXISTS aliases_destination_idx  ON aliases (destination);
-- Comptage par fenêtre temporelle (rate limiting) ; couvre aussi les
-- recherches par created_by seul (colonne de tête).
CREATE INDEX IF NOT EXISTS aliases_creator_time_idx  ON aliases (created_by, created_at);
CREATE INDEX IF NOT EXISTS aliases_created_at_idx     ON aliases (created_at);

-- Liste des expéditeurs autorisés à créer des alias.
CREATE TABLE IF NOT EXISTS allowed_senders (
    id          BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    address     TEXT        NOT NULL,                 -- identité SASL autorisée
    active      BOOLEAN     NOT NULL DEFAULT TRUE,
    added_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    note        TEXT,
    CONSTRAINT allowed_senders_address_unique UNIQUE (address)
);

-- Journal d'audit : chaque tentative, acceptée ou rejetée.
CREATE TABLE IF NOT EXISTS audit_log (
    id           BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    sasl_user    TEXT,
    from_header  TEXT,
    outcome      TEXT        NOT NULL,     -- created | destroyed | destroy_failed | help
                                           -- | rejected_unauthorized | rejected_unauthenticated
                                           -- | rate_limited | error
    alias        TEXT,
    detail       TEXT
);

CREATE INDEX IF NOT EXISTS audit_log_at_idx       ON audit_log (at);
CREATE INDEX IF NOT EXISTS audit_log_outcome_idx  ON audit_log (outcome);

COMMIT;
