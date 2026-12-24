-- Run with psql as an operator with row security enforced. Intentionally
-- separate from migrations, so upgrading never enrolls a second college.
\set ON_ERROR_STOP on
BEGIN;
SET LOCAL lock_timeout = '10s';
SELECT set_config('onboard.slug', :'slug', true),
       set_config('onboard.name', :'name', true),
       set_config('onboard.owner', :'owner', true),
       set_config('onboard.rehearsal', :'rehearsal', true);
DO $$
DECLARE
    org BIGINT;
    owner_id INTEGER;
BEGIN
    IF EXISTS (SELECT FROM pg_roles WHERE rolname=current_user AND (rolsuper OR rolbypassrls)) THEN
        RAISE EXCEPTION 'Use a non-bypass role';
    END IF;
    IF length(trim(current_setting('onboard.rehearsal'))) < 1 THEN
        RAISE EXCEPTION 'Record the completed isolation and restore rehearsal';
    END IF;
    PERFORM pg_advisory_xact_lock(21,1);
    SELECT u.id INTO STRICT owner_id FROM app_user u
    JOIN verified_user_emails v ON v.user_id=u.id AND v.email=lower(u.email)
    WHERE v.email=lower(trim(current_setting('onboard.owner'))) FOR UPDATE OF u,v;
    INSERT INTO organizations(slug,name)
    VALUES(current_setting('onboard.slug'),trim(current_setting('onboard.name'))) RETURNING id INTO org;
    PERFORM set_config('placement.organization_id',org::text,true);
    INSERT INTO organization_memberships(organization_id,account_type,account_id)
    VALUES(org,'user',owner_id);
    INSERT INTO admin_memberships(user_id) VALUES(owner_id);
    INSERT INTO access_roles(key,name,builtin) VALUES
        ('member','Member',true), ('form-manager','Form Manager',true),
        ('reviewer','Reviewer',true), ('role-manager','Role Manager',true);
    INSERT INTO access_role_permissions(role_id,permission_key)
    SELECT r.id,p.permission FROM access_roles r JOIN (VALUES
        ('member','forms.browse'),('member','submissions.own'),
        ('form-manager','forms.browse_restricted'),('form-manager','forms.manage'),
        ('reviewer','submissions.review'),('role-manager','roles.manage'),
        ('role-manager','admins.promote')
    ) p(key,permission) ON p.key=r.key WHERE r.organization_id=org;
    INSERT INTO access_assignments(account_type,account_id,role_id)
    SELECT 'user',owner_id,id FROM access_roles WHERE organization_id=org AND key='member';
    INSERT INTO admin_membership_roles(user_id,role_id)
    SELECT owner_id,id FROM access_roles WHERE organization_id=org AND key='role-manager';
    INSERT INTO access_audit(action,detail)
    VALUES('organization.created',jsonb_build_object('accountType','user','accountId',owner_id,
        'rehearsal',current_setting('onboard.rehearsal')));
END $$;
COMMIT;
