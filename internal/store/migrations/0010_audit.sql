CREATE SCHEMA audit;
CREATE TABLE audit.audit_events(event_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),bot_id bigint,chat_id bigint,actor_user_id bigint,actor_type text NOT NULL,action_code text NOT NULL,target_type text NOT NULL,target_id text,outcome text NOT NULL,reason_code text,metadata jsonb NOT NULL DEFAULT '{}',occurred_at timestamptz NOT NULL DEFAULT now(),FOREIGN KEY(bot_id,chat_id) REFERENCES platform.group_bot_assignments ON UPDATE CASCADE);
CREATE INDEX audit_by_tenant ON audit.audit_events(bot_id,chat_id,occurred_at DESC);
CREATE FUNCTION audit.reject_mutation() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'audit events are append only'; END $$;
CREATE TRIGGER audit_immutable BEFORE UPDATE OR DELETE ON audit.audit_events FOR EACH ROW EXECUTE FUNCTION audit.reject_mutation();
DO $$ DECLARE sc text; BEGIN
 IF EXISTS(SELECT 1 FROM pg_roles WHERE rolname='tgm_app') THEN
  FOREACH sc IN ARRAY ARRAY['platform','identity','moderation','runtime','telegram','engagement','automation','analytics'] LOOP
   EXECUTE format('GRANT USAGE ON SCHEMA %I TO tgm_app',sc);
   EXECUTE format('GRANT SELECT,INSERT,UPDATE,DELETE ON ALL TABLES IN SCHEMA %I TO tgm_app',sc);
  END LOOP;
  GRANT USAGE ON SCHEMA audit TO tgm_app;
  GRANT SELECT,INSERT ON audit.audit_events TO tgm_app;
  -- profile remains inaccessible to runtime while consent feature is disabled.
 END IF;
END $$;
