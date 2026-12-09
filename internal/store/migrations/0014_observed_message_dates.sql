ALTER TABLE moderation.moderation_cases ADD COLUMN message_date timestamptz;
CREATE INDEX observed_messages_by_date ON moderation.moderation_cases(bot_id,chat_id,message_date DESC,message_id) WHERE message_id IS NOT NULL;
