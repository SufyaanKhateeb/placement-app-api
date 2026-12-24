BEGIN;
DO $$ BEGIN IF EXISTS (SELECT FROM organizations WHERE id<>1) THEN
 RAISE EXCEPTION 'Remove additional organizations before rollback';
END IF; END $$;
DO $$ DECLARE r record; BEGIN
 FOR r IN SELECT conrelid::regclass t,conname FROM pg_constraint WHERE conname LIKE 'scope_fk_%' OR conname='scoped_membership' LOOP
 EXECUTE format('ALTER TABLE %s DROP CONSTRAINT %I',r.t,r.conname);
 END LOOP;
 FOR r IN SELECT indexname FROM pg_indexes WHERE schemaname=current_schema() AND indexname LIKE 'scope_key_%' LOOP
 EXECUTE format('DROP INDEX %I',r.indexname);
 END LOOP;
 FOR r IN SELECT tablename FROM pg_policies WHERE schemaname=current_schema() AND policyname='organization_scope' LOOP
 EXECUTE format('DROP POLICY organization_scope ON %I',r.tablename);
 EXECUTE format('ALTER TABLE %I DISABLE ROW LEVEL SECURITY',r.tablename);
 EXECUTE format('ALTER TABLE %I NO FORCE ROW LEVEL SECURITY',r.tablename);
 EXECUTE format('ALTER TABLE %I ALTER COLUMN organization_id SET DEFAULT 1',r.tablename);
 END LOOP;
END $$;
DROP INDEX saved_audience_names;
CREATE UNIQUE INDEX saved_audience_names ON saved_audiences(lower(name));
ALTER TABLE admin_memberships DROP CONSTRAINT admin_memberships_pkey, ADD CONSTRAINT admin_memberships_pkey PRIMARY KEY (user_id);
ALTER TABLE admin_invitations DROP CONSTRAINT admin_invitations_pkey, ADD CONSTRAINT admin_invitations_pkey PRIMARY KEY (email);
ALTER TABLE audience_fields DROP CONSTRAINT audience_fields_pkey, ADD CONSTRAINT audience_fields_pkey PRIMARY KEY (name);
ALTER TABLE access_legacy_approval_roles DROP CONSTRAINT access_legacy_approval_roles_pkey, ADD CONSTRAINT access_legacy_approval_roles_pkey PRIMARY KEY (legacy_key);
ALTER TABLE access_roles DROP CONSTRAINT access_roles_key_key, ADD CONSTRAINT access_roles_key_key UNIQUE (key);
ALTER TABLE admin_membership_roles ADD FOREIGN KEY (user_id) REFERENCES admin_memberships(user_id) ON DELETE CASCADE;
DROP VIEW workspace_users,workspace_admins;
DROP VIEW workspace_accounts;
DROP FUNCTION active_organization_id();
CREATE OR REPLACE FUNCTION provision_legacy_organization_membership() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO organization_memberships (organization_id, account_type, account_id)
    VALUES (1, NEW.account_type, NEW.account_id);
    RETURN NEW;
END;
$$;
CREATE OR REPLACE FUNCTION provision_access_account(kind TEXT, account INTEGER) RETURNS VOID
LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO access_accounts VALUES (kind, account) ON CONFLICT DO NOTHING;
    WITH added AS (
        INSERT INTO access_assignments
        SELECT kind, account, id FROM access_roles
        WHERE key = 'member' OR (kind = 'admin' AND key IN ('form-manager', 'reviewer'))
        ON CONFLICT DO NOTHING
        RETURNING role_id
    )
    INSERT INTO access_audit (action, detail)
    SELECT 'role.assigned', jsonb_build_object('accountType', kind, 'accountId', account, 'roleId', role_id)
    FROM added;
END;
$$;

COMMIT;
