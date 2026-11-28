BEGIN;

LOCK TABLE admin_user, access_roles IN SHARE ROW EXCLUSIVE MODE;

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
    END IF;
END;
$$;

DROP FUNCTION grant_bootstrap_super_admin(INTEGER);
ALTER TABLE access_bootstrap DROP COLUMN admin_id;
DELETE FROM access_audit WHERE action = 'role.super_admin_bootstrapped';
DELETE FROM access_roles WHERE bootstrap_only;
ALTER TABLE access_roles DROP COLUMN bootstrap_only;
DELETE FROM access_permissions WHERE key = 'students.sync';

COMMIT;
