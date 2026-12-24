BEGIN;
CREATE FUNCTION active_organization_id() RETURNS bigint LANGUAGE sql STABLE AS $$
 SELECT coalesce(nullif(current_setting('placement.organization_id',true), '')::bigint,1)
$$;
CREATE VIEW workspace_accounts WITH (security_invoker=true) AS
 SELECT a.* FROM access_accounts a WHERE EXISTS (
 SELECT FROM organization_memberships m WHERE m.organization_id=active_organization_id()
 AND (m.account_type,m.account_id)=(a.account_type,a.account_id) AND m.revoked_at IS NULL);
CREATE VIEW workspace_users WITH (security_invoker=true) AS
 SELECT id,firstname,lastname,email,createdat,verified AND active_organization_id()=1 AS verified
 FROM app_user WHERE id IN (SELECT user_id FROM workspace_accounts);
CREATE VIEW workspace_admins WITH (security_invoker=true) AS
 SELECT id,firstname,lastname,email FROM admin_user WHERE id IN (SELECT admin_id FROM workspace_accounts);
ALTER TABLE admin_membership_roles DROP CONSTRAINT admin_membership_roles_user_id_fkey;
DROP INDEX saved_audience_names;
CREATE UNIQUE INDEX saved_audience_names ON saved_audiences(organization_id,lower(name));
ALTER TABLE admin_memberships DROP CONSTRAINT admin_memberships_pkey, ADD CONSTRAINT admin_memberships_pkey PRIMARY KEY (organization_id,user_id);
ALTER TABLE admin_invitations DROP CONSTRAINT admin_invitations_pkey, ADD CONSTRAINT admin_invitations_pkey PRIMARY KEY (organization_id,email);
ALTER TABLE audience_fields DROP CONSTRAINT audience_fields_pkey, ADD CONSTRAINT audience_fields_pkey PRIMARY KEY (organization_id,name);
ALTER TABLE access_legacy_approval_roles DROP CONSTRAINT access_legacy_approval_roles_pkey, ADD CONSTRAINT access_legacy_approval_roles_pkey PRIMARY KEY (organization_id,legacy_key);
ALTER TABLE access_roles DROP CONSTRAINT access_roles_key_key, ADD CONSTRAINT access_roles_key_key UNIQUE (organization_id,key);
ALTER TABLE admin_membership_roles ADD CONSTRAINT scoped_membership FOREIGN KEY (organization_id,user_id)
 REFERENCES admin_memberships(organization_id,user_id) ON DELETE CASCADE;
-- Retain existing delete actions and add deferred checks for cross-workspace references.
DO $$
DECLARE
 tables text[] := ARRAY[
        'user_verification_request',
        'access_roles', 'access_role_permissions', 'access_assignments', 'access_audit',
        'access_bootstrap', 'access_legacy_approval_roles',
        'admin_memberships', 'admin_membership_roles', 'admin_invitations',
        'forms', 'form_versions', 'form_submissions', 'form_verifications',
        'student_sync_runs', 'synced_student_records', 'audience_fields', 'saved_audiences',
        'job_opportunities', 'job_deliveries', 'job_applications', 'job_application_history',
        'notifications'
    ];
 t text;
 link record;
BEGIN
 FOREACH t IN ARRAY tables LOOP
   EXECUTE format('ALTER TABLE %I ALTER COLUMN organization_id SET DEFAULT active_organization_id()',t);
   EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY',t);
   EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY',t);
   EXECUTE format('CREATE POLICY organization_scope ON %I USING (organization_id=active_organization_id()) WITH CHECK (organization_id=active_organization_id())',t);
 END LOOP;
 FOR link IN
   SELECT c.conrelid::regclass child,c.confrelid::regclass parent,c.conname,
    string_agg(quote_ident(a.attname),',' ORDER BY i) child_keys,
    string_agg(quote_ident(b.attname),',' ORDER BY i) parent_keys
   FROM pg_constraint c CROSS JOIN LATERAL generate_subscripts(c.conkey,1) i
   JOIN pg_attribute a ON a.attrelid=c.conrelid AND a.attnum=c.conkey[i]
   JOIN pg_attribute b ON b.attrelid=c.confrelid AND b.attnum=c.confkey[i]
   WHERE c.contype='f' AND c.conrelid::regclass::text=ANY(tables) AND c.confrelid::regclass::text=ANY(tables)
   AND c.conname<>'scoped_membership'
   GROUP BY c.oid
 LOOP
   IF link.parent::text <> 'job_opportunities' THEN
    EXECUTE format('CREATE UNIQUE INDEX IF NOT EXISTS %I ON %s(organization_id,%s)',
      'scope_key_'||link.parent||'_'||replace(link.parent_keys,',','_'),link.parent,link.parent_keys);
   END IF;
   EXECUTE format('ALTER TABLE %s ADD CONSTRAINT %I FOREIGN KEY (organization_id,%s) REFERENCES %s(organization_id,%s) DEFERRABLE INITIALLY DEFERRED',
    link.child,'scope_fk_'||link.conname,link.child_keys,link.parent,link.parent_keys);
 END LOOP;
END $$;
CREATE OR REPLACE FUNCTION provision_legacy_organization_membership() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT FROM organizations WHERE id<>1) THEN RETURN NEW; END IF;
    INSERT INTO organization_memberships (organization_id, account_type, account_id)
    VALUES (1, NEW.account_type, NEW.account_id);
    RETURN NEW;
END;
$$;
CREATE OR REPLACE FUNCTION provision_access_account(kind TEXT, account INTEGER) RETURNS VOID
LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO access_accounts VALUES (kind, account) ON CONFLICT DO NOTHING;
    IF NOT EXISTS (SELECT FROM workspace_accounts WHERE account_type=kind AND account_id=account) THEN RETURN; END IF;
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
