-- The original generated status constraint allowed only ACTIVE/DISABLED.
-- Keep the lifecycle constraint introduced in 0017 as the canonical check.
ALTER TABLE engagement.sticker_packs DROP CONSTRAINT IF EXISTS sticker_packs_status_check;
