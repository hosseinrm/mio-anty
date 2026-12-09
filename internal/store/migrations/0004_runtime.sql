CREATE SCHEMA runtime;
CREATE TABLE runtime.group_policy_heads (
 bot_id bigint NOT NULL,chat_id bigint NOT NULL,current_revision bigint NOT NULL DEFAULT 1 CHECK(current_revision>0),schema_version integer NOT NULL DEFAULT 1 CHECK(schema_version>0),content_hash text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(bot_id,chat_id),FOREIGN KEY(bot_id,chat_id) REFERENCES platform.group_bot_assignments ON UPDATE CASCADE
);
CREATE TABLE runtime.policy_revisions (
 revision_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),bot_id bigint NOT NULL,chat_id bigint NOT NULL,revision bigint NOT NULL CHECK(revision>0),schema_version integer NOT NULL CHECK(schema_version>0),content_hash text NOT NULL,changed_by bigint REFERENCES identity.users,change_summary jsonb NOT NULL DEFAULT '{}',created_at timestamptz NOT NULL DEFAULT now(),UNIQUE(bot_id,chat_id,revision),FOREIGN KEY(bot_id,chat_id) REFERENCES runtime.group_policy_heads ON UPDATE CASCADE
);
CREATE TABLE runtime.policy_outbox (
 event_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),bot_id bigint NOT NULL,chat_id bigint NOT NULL,revision bigint NOT NULL,status text NOT NULL DEFAULT 'PENDING' CHECK(status IN ('PENDING','PUBLISHED','SUPERSEDED')),attempt_count integer NOT NULL DEFAULT 0 CHECK(attempt_count>=0),next_attempt_at timestamptz NOT NULL DEFAULT now(),created_at timestamptz NOT NULL DEFAULT now(),published_at timestamptz,last_error_code text,UNIQUE(bot_id,chat_id,revision),FOREIGN KEY(bot_id,chat_id,revision) REFERENCES runtime.policy_revisions(bot_id,chat_id,revision) ON UPDATE CASCADE
);
CREATE INDEX policy_outbox_pending ON runtime.policy_outbox(next_attempt_at) WHERE status='PENDING';
-- Command receipt is execution metadata, not a second authoritative policy copy.
CREATE TABLE runtime.command_receipts (
 bot_id bigint NOT NULL,chat_id bigint NOT NULL,event_key text NOT NULL,revision bigint NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(bot_id,chat_id,event_key),FOREIGN KEY(bot_id,chat_id,revision) REFERENCES runtime.policy_revisions(bot_id,chat_id,revision)
);
