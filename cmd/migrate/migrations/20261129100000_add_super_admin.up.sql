BEGIN;

LOCK TABLE admin_user, access_roles IN SHARE ROW EXCLUSIVE MODE;

ALTER TABLE access_bootstrap ADD COLUMN admin_id INTEGER REFERENCES admin_user(id) ON DELETE SET NULL;
ALTER TABLE access_roles ADD COLUMN bootstrap_only BOOLEAN NOT NULL DEFAULT FALSE
    CHECK (NOT bootstrap_only OR (builtin AND NOT approval_eligible));
CREATE UNIQUE INDEX access_roles_bootstrap_only_idx ON access_roles (bootstrap_only) WHERE bootstrap_only;

INSERT INTO access_roles (key, name, builtin, bootstrap_only)
VALUES (
    CASE WHEN EXISTS (SELECT 1 FROM access_roles WHERE key = 'super-admin')
        THEN 'super-admin-' || gen_random_uuid()::text ELSE 'super-admin' END,
    'Super Admin', TRUE, TRUE
);

INSERT INTO access_permissions (key, label, reserved)
VALUES ('students.sync', 'Run student data sync', TRUE);

CREATE FUNCTION grant_bootstrap_super_admin(account INTEGER) RETURNS VOID
LANGUAGE sql AS $$
    WITH granted AS (
        UPDATE access_bootstrap SET admin_id = account
        WHERE admin_id IS NULL AND EXISTS (SELECT 1 FROM admin_user WHERE id = account)
        RETURNING admin_id
    )
    INSERT INTO access_audit (action, detail)
    SELECT 'role.super_admin_bootstrapped',
           jsonb_build_object('accountType', 'admin', 'accountId', granted.admin_id, 'roleId', r.id, 'roleKey', r.key)
    FROM granted CROSS JOIN access_roles r WHERE r.bootstrap_only;
$$;

CREATE OR REPLACE FUNCTION bootstrap_role_manager(account INTEGER) RETURNS VOID
LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO access_bootstrap DEFAULT VALUES ON CONFLICT DO NOTHING;
    IF FOUND THEN
        INSERT INTO access_assignments
        SELECT 'admin', account, id FROM access_roles WHERE key = 'role-manager';
        INSERT INTO access_audit (action, detail)
        SELECT 'role.bootstrapped', jsonb_build_object('accountType', 'admin', 'accountId', account, 'roleId', id)
        FROM access_roles WHERE key = 'role-manager';
        PERFORM grant_bootstrap_super_admin(account);
    END IF;
END;
$$;

-- Reuse the recorded winner. The original backfill selected by createdat and id.
-- A deleted first admin consumes the bootstrap permanently.
SELECT grant_bootstrap_super_admin((detail ->> 'accountId')::INTEGER)
FROM access_audit WHERE action = 'role.bootstrapped'
ORDER BY id LIMIT 1;

COMMIT;
