-- Runtime still cannot read or write sensitive profile tables. This narrow
-- operation supports authenticated subjects requesting deletion of their ASL.
CREATE FUNCTION identity.delete_own_asl(p_bot bigint,p_user bigint) RETURNS bigint
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
DECLARE bot_rows bigint; group_rows bigint;
BEGIN
 IF p_bot<=0 OR p_user<=0 THEN RAISE EXCEPTION 'invalid subject identity'; END IF;
 DELETE FROM profile.bot_user_profile_attributes WHERE bot_id=p_bot AND user_id=p_user AND attribute_code IN ('ASL','GLOBAL_ASL');
 GET DIAGNOSTICS bot_rows=ROW_COUNT;
 DELETE FROM profile.group_user_profile_attributes WHERE bot_id=p_bot AND user_id=p_user AND attribute_code IN ('ASL','GLOBAL_ASL');
 GET DIAGNOSTICS group_rows=ROW_COUNT;
 RETURN bot_rows+group_rows;
END $$;
REVOKE ALL ON FUNCTION identity.delete_own_asl(bigint,bigint) FROM PUBLIC;
DO $$ BEGIN
 IF EXISTS(SELECT 1 FROM pg_roles WHERE rolname='tgm_app') THEN
  GRANT EXECUTE ON FUNCTION identity.delete_own_asl(bigint,bigint) TO tgm_app;
 END IF;
END $$;
