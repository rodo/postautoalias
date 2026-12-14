-- postautoalias — borne la taille de audit_log.from_header (CWE-770)
-- Appliquer avec : psql "$DSN" -f migrations/0002_bound_from_header.sql
--
-- L'en-tête From est contrôlé par l'expéditeur et journalisé à chaque
-- tentative, y compris non authentifiée. Sans borne, un attaquant atteignant
-- l'adresse de déclenchement peut faire croître le stockage sans limite. Le bot
-- tronque déjà la valeur (mailmsg.maxFromLen) ; cette contrainte est le filet de
-- sécurité côté base. Garder la borne synchronisée avec maxFromLen.

BEGIN;

-- Tronque d'éventuelles valeurs déjà trop longues pour que la contrainte passe.
UPDATE audit_log
   SET from_header = left(from_header, 256)
 WHERE char_length(from_header) > 256;

-- Idempotent (DROP IF EXISTS puis ADD) pour être rejouable, comme les
-- CREATE ... IF NOT EXISTS de 0001.
ALTER TABLE audit_log DROP CONSTRAINT IF EXISTS audit_log_from_header_len;
ALTER TABLE audit_log
    ADD CONSTRAINT audit_log_from_header_len
    CHECK (from_header IS NULL OR char_length(from_header) <= 256);

COMMIT;
