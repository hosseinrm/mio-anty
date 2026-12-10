-- Migration 0021: Per-group content filter overrides (delta storage only).
-- Global default filter words are stored exclusively in Redis L2 + Go L1 RAM;
-- PostgreSQL stores only each group's use_default_filter flag and per-group
-- DENY/ALLOW overrides.

ALTER TABLE moderation.group_policies
    ADD COLUMN IF NOT EXISTS use_default_filter boolean NOT NULL DEFAULT true;

-- Deduplicate any legacy rows sharing (bot_id, chat_id, normalized_term) across
-- different match_mode values before enforcing single-row per-group word uniqueness.
DELETE FROM moderation.filter_terms a
USING (
    SELECT filter_id,
           ROW_NUMBER() OVER (
               PARTITION BY bot_id, chat_id, normalized_term
               ORDER BY enabled DESC, updated_at DESC, created_at DESC, filter_id DESC
           ) AS rn
    FROM moderation.filter_terms
) d
WHERE a.filter_id = d.filter_id AND d.rn > 1;

ALTER TABLE moderation.filter_terms
    DROP CONSTRAINT IF EXISTS filter_terms_bot_id_chat_id_normalized_term_match_mode_key;

ALTER TABLE moderation.filter_terms
    DROP CONSTRAINT IF EXISTS filter_terms_bot_id_chat_id_normalized_term_key;

ALTER TABLE moderation.filter_terms
    ADD CONSTRAINT filter_terms_bot_id_chat_id_normalized_term_key
        UNIQUE (bot_id, chat_id, normalized_term);

ALTER TABLE moderation.filter_terms
    ALTER COLUMN match_mode SET DEFAULT 'SUBSTRING',
    ALTER COLUMN action SET DEFAULT 'DENY';

ALTER TABLE moderation.filter_terms
    DROP CONSTRAINT IF EXISTS filter_terms_action_check;

ALTER TABLE moderation.filter_terms
    ADD CONSTRAINT filter_terms_action_check
        CHECK (action IN ('DELETE', 'WARN', 'BAN', 'MUTE', 'DENY', 'ALLOW'));

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'tgm_app') THEN
        GRANT USAGE ON SCHEMA moderation TO tgm_app;
        GRANT SELECT, INSERT, UPDATE, DELETE
            ON TABLE moderation.group_policies, moderation.filter_terms
            TO tgm_app;
    END IF;
END $$;
