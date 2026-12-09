CREATE SCHEMA identity;
CREATE TABLE identity.users (
 user_id bigint PRIMARY KEY CHECK(user_id>0), username text, first_name text, last_name text, is_bot boolean NOT NULL DEFAULT false, created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE platform.group_owner_links ADD CONSTRAINT owner_user_fk FOREIGN KEY(owner_user_id) REFERENCES identity.users;
CREATE TABLE identity.group_memberships (
 bot_id bigint NOT NULL, chat_id bigint NOT NULL, user_id bigint NOT NULL REFERENCES identity.users, membership_status text NOT NULL CHECK(membership_status IN ('MEMBER','ADMINISTRATOR','CREATOR','LEFT','BANNED','RESTRICTED')), telegram_admin_status text NOT NULL DEFAULT 'UNKNOWN', joined_at timestamptz, left_at timestamptz, last_observed_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(bot_id,chat_id,user_id), FOREIGN KEY(bot_id,chat_id) REFERENCES platform.group_bot_assignments ON UPDATE CASCADE
);
CREATE TABLE identity.group_membership_events (
 membership_event_id uuid PRIMARY KEY DEFAULT gen_random_uuid(), bot_id bigint NOT NULL, chat_id bigint NOT NULL, user_id bigint NOT NULL REFERENCES identity.users, event_type text NOT NULL CHECK(event_type IN ('JOINED','LEFT','PROMOTED','DEMOTED','RESTRICTED','UNRESTRICTED')), observed_at timestamptz NOT NULL DEFAULT now(), source_update_id bigint NOT NULL, metadata jsonb NOT NULL DEFAULT '{}', FOREIGN KEY(bot_id,chat_id) REFERENCES platform.group_bot_assignments ON UPDATE CASCADE, UNIQUE(bot_id,chat_id,user_id,event_type,source_update_id)
);
CREATE TABLE identity.role_definitions(role_code text PRIMARY KEY CHECK(role_code IN ('OWNER','MODERATOR','VIP','REGULAR')), description text NOT NULL);
INSERT INTO identity.role_definitions VALUES ('OWNER','Verified original creator'),('MODERATOR','Delegated administrator'),('VIP','Non-administrative lock bypass'),('REGULAR','Implicit regular member');
CREATE TABLE identity.permission_catalog(permission_code text PRIMARY KEY, description text NOT NULL, category text NOT NULL, is_active boolean NOT NULL DEFAULT true, created_at timestamptz NOT NULL DEFAULT now());
INSERT INTO identity.permission_catalog(permission_code,description,category) VALUES
 ('MANAGE_GROUP','Manage group settings','ADMIN'),('MANAGE_LOCKS','Manage content locks','ADMIN'),('MANAGE_FILTERS','Manage dynamic filters','ADMIN'),('MANAGE_WARNINGS','Manage warnings','ADMIN'),('MANAGE_BANS','Manage bans','ADMIN'),('MANAGE_ROLES','Manage delegated roles','ADMIN'),('MANAGE_ENGAGEMENT','Manage engagement','ADMIN'),('EXECUTE_ADMIN_COMMANDS','Execute administrative commands','ADMIN'),('MANAGE_MUTES','Manage mutes','ADMIN'),('MANAGE_CLEANUP','Delete messages and clean lists','ADMIN'),('VIEW_STATS','View statistics','READ'),('MANAGE_PERMISSIONS','Manage UPanel','ADMIN'),('USE_ENTERTAINMENT','Use entertainment commands','CONTENT');
CREATE TABLE identity.role_permissions(role_code text NOT NULL REFERENCES identity.role_definitions,permission_code text NOT NULL REFERENCES identity.permission_catalog,created_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(role_code,permission_code));
INSERT INTO identity.role_permissions SELECT 'OWNER',permission_code,now() FROM identity.permission_catalog;
INSERT INTO identity.role_permissions VALUES('VIP','USE_ENTERTAINMENT',now());
CREATE TABLE identity.group_role_assignments (
 assignment_id uuid PRIMARY KEY DEFAULT gen_random_uuid(), bot_id bigint NOT NULL, chat_id bigint NOT NULL, user_id bigint NOT NULL REFERENCES identity.users, role_code text NOT NULL REFERENCES identity.role_definitions CHECK(role_code IN ('MODERATOR','VIP')), granted_by bigint NOT NULL REFERENCES identity.users, granted_at timestamptz NOT NULL DEFAULT now(), expires_at timestamptz, revoked_at timestamptz, FOREIGN KEY(bot_id,chat_id) REFERENCES platform.group_bot_assignments ON UPDATE CASCADE, CHECK(expires_at IS NULL OR expires_at>granted_at)
);
CREATE UNIQUE INDEX active_role_per_user ON identity.group_role_assignments(bot_id,chat_id,user_id) WHERE revoked_at IS NULL;
CREATE INDEX expiring_roles ON identity.group_role_assignments(expires_at) WHERE revoked_at IS NULL AND expires_at IS NOT NULL;
CREATE TABLE identity.user_permission_overrides (
 override_id uuid PRIMARY KEY DEFAULT gen_random_uuid(), bot_id bigint NOT NULL, chat_id bigint NOT NULL, user_id bigint NOT NULL REFERENCES identity.users, permission_code text NOT NULL REFERENCES identity.permission_catalog, effect text NOT NULL CHECK(effect IN ('ALLOW','DENY')), changed_by bigint NOT NULL REFERENCES identity.users, created_at timestamptz NOT NULL DEFAULT now(), expires_at timestamptz, FOREIGN KEY(bot_id,chat_id) REFERENCES platform.group_bot_assignments ON UPDATE CASCADE, UNIQUE(bot_id,chat_id,user_id,permission_code)
);
CREATE TABLE identity.user_exemptions (
 exemption_id uuid PRIMARY KEY DEFAULT gen_random_uuid(), bot_id bigint NOT NULL, chat_id bigint NOT NULL, user_id bigint NOT NULL REFERENCES identity.users, feature_code text NOT NULL CHECK(feature_code IN ('FORCE_ADD','FORCE_JOIN','MESSAGE_LIMIT')), granted_by bigint NOT NULL REFERENCES identity.users, created_at timestamptz NOT NULL DEFAULT now(), expires_at timestamptz, revoked_at timestamptz, FOREIGN KEY(bot_id,chat_id) REFERENCES platform.group_bot_assignments ON UPDATE CASCADE
);
CREATE UNIQUE INDEX active_exemption ON identity.user_exemptions(bot_id,chat_id,user_id,feature_code) WHERE revoked_at IS NULL;
