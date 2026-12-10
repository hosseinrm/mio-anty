ALTER TABLE moderation.member_restrictions DROP CONSTRAINT IF EXISTS member_restrictions_status_check;
ALTER TABLE moderation.member_restrictions ADD CONSTRAINT member_restrictions_status_check CHECK(status IN ('PENDING','ACTIVE','REVOKING','EXPIRED','REVOKED','FAILED','UNKNOWN'));
DROP INDEX IF EXISTS moderation.active_restriction;
CREATE UNIQUE INDEX active_restriction ON moderation.member_restrictions(bot_id,chat_id,user_id,restriction_type) WHERE status IN ('PENDING','ACTIVE','REVOKING','UNKNOWN');
