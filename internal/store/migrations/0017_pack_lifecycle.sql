ALTER TABLE engagement.sticker_packs ADD CONSTRAINT sticker_pack_status_check CHECK(status IN ('CREATING','ACTIVE','DELETING','UNKNOWN','FAILED','DISABLED'));
CREATE INDEX owned_sticker_packs ON engagement.sticker_packs(bot_id,owner_user_id,created_at DESC);
CREATE INDEX pack_action_pending ON telegram.action_jobs(bot_id,(payload->>'_pack_id')) WHERE status IN ('PENDING','PROCESSING','RETRYABLE_FAILURE','UNKNOWN') AND payload ? '_pack_id';
