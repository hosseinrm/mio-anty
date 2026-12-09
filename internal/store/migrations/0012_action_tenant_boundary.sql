ALTER TABLE telegram.action_jobs ADD CONSTRAINT action_group_scope_check CHECK(chat_id IS NULL OR chat_id<0);
ALTER TABLE telegram.action_jobs ADD CONSTRAINT action_group_tenant_fk FOREIGN KEY(bot_id,chat_id) REFERENCES platform.group_bot_assignments(bot_id,chat_id) ON UPDATE CASCADE;
