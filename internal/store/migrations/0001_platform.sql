CREATE SCHEMA platform;
CREATE TABLE platform.bot_accounts (
 bot_id bigint PRIMARY KEY CHECK(bot_id>0), username text, token_secret_ref text NOT NULL DEFAULT 'env:TELEGRAM_TOKEN', webhook_secret_ref text NOT NULL DEFAULT 'env:WEBHOOK_SECRET', status text NOT NULL DEFAULT 'ACTIVE' CHECK(status IN ('ACTIVE','DISABLED')), created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE platform.groups (
 group_id uuid PRIMARY KEY DEFAULT gen_random_uuid(), chat_id bigint UNIQUE NOT NULL CHECK(chat_id<0), chat_type text NOT NULL DEFAULT 'supergroup' CHECK(chat_type IN ('group','supergroup','channel')), title text, username text, lifecycle_status text NOT NULL DEFAULT 'ACTIVE' CHECK(lifecycle_status IN ('ACTIVE','INACTIVE','MIGRATED','DISABLED')), timezone text NOT NULL DEFAULT 'UTC', created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE platform.group_bot_assignments (
 bot_id bigint NOT NULL REFERENCES platform.bot_accounts, chat_id bigint NOT NULL REFERENCES platform.groups(chat_id) ON UPDATE CASCADE, status text NOT NULL DEFAULT 'ACTIVE' CHECK(status IN ('ACTIVE','INACTIVE','DISABLED')), assigned_at timestamptz NOT NULL DEFAULT now(), ended_at timestamptz, PRIMARY KEY(bot_id,chat_id)
);
CREATE TABLE platform.group_owner_links (
 bot_id bigint NOT NULL, chat_id bigint NOT NULL, owner_user_id bigint NOT NULL, verification_status text NOT NULL CHECK(verification_status IN ('VERIFIED','REVOKED')), verified_at timestamptz, created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(bot_id,chat_id), FOREIGN KEY(bot_id,chat_id) REFERENCES platform.group_bot_assignments ON UPDATE CASCADE
);
CREATE TABLE platform.group_capabilities (
 bot_id bigint NOT NULL, chat_id bigint NOT NULL, capability_code text NOT NULL, enabled boolean NOT NULL, observed_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(bot_id,chat_id,capability_code), FOREIGN KEY(bot_id,chat_id) REFERENCES platform.group_bot_assignments ON UPDATE CASCADE
);
CREATE TABLE platform.group_chat_id_aliases (
 bot_id bigint NOT NULL, old_chat_id bigint NOT NULL CHECK(old_chat_id<0), new_chat_id bigint NOT NULL, migrated_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(bot_id,old_chat_id), FOREIGN KEY(bot_id,new_chat_id) REFERENCES platform.group_bot_assignments ON UPDATE CASCADE, CHECK(old_chat_id<>new_chat_id)
);
