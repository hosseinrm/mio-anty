ALTER TABLE identity.role_definitions DROP CONSTRAINT IF EXISTS role_definitions_role_code_check;
ALTER TABLE identity.role_definitions ADD CONSTRAINT role_definitions_role_code_check CHECK(role_code IN ('OWNER','MODERATOR','VIP','EXEMPT','REGULAR'));
INSERT INTO identity.role_definitions(role_code,description) VALUES('EXEMPT','Documented exemption role') ON CONFLICT(role_code) DO NOTHING;
ALTER TABLE identity.group_role_assignments DROP CONSTRAINT IF EXISTS group_role_assignments_role_code_check;
ALTER TABLE identity.group_role_assignments ADD CONSTRAINT group_role_assignments_role_code_check CHECK(role_code IN ('MODERATOR','VIP','EXEMPT'));
