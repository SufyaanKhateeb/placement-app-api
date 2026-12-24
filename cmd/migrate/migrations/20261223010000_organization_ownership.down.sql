BEGIN;

SET LOCAL lock_timeout = '10s';
LOCK TABLE organizations, organization_memberships, access_accounts IN ACCESS EXCLUSIVE MODE;
-- Do not flatten a multi-organization installation or undo a revocation.
DO $$
BEGIN
    IF (SELECT count(*) FROM organizations) <> 1
       OR NOT EXISTS (SELECT FROM organizations WHERE id=1 AND slug='legacy')
       OR EXISTS (SELECT FROM organization_memberships WHERE revoked_at IS NOT NULL)
       OR (SELECT count(*) FROM access_accounts) <> (SELECT count(*) FROM organization_memberships) THEN
        RAISE EXCEPTION 'Cannot safely restore single-workspace access after organization or membership changes';
    END IF;
END;
$$;
DROP TRIGGER access_account_legacy_organization_insert ON access_accounts;
DROP FUNCTION provision_legacy_organization_membership();
ALTER TABLE job_opportunities DROP CONSTRAINT job_opportunities_organization_key;
ALTER TABLE notifications DROP COLUMN organization_id;
ALTER TABLE job_application_history DROP COLUMN organization_id;
ALTER TABLE job_applications DROP COLUMN organization_id;
ALTER TABLE job_deliveries DROP COLUMN organization_id;
ALTER TABLE job_opportunities DROP COLUMN organization_id;
ALTER TABLE saved_audiences DROP COLUMN organization_id;
ALTER TABLE audience_fields DROP COLUMN organization_id;
ALTER TABLE synced_student_records DROP COLUMN organization_id;
ALTER TABLE student_sync_runs DROP COLUMN organization_id;
ALTER TABLE form_verifications DROP COLUMN organization_id;
ALTER TABLE form_submissions DROP COLUMN organization_id;
ALTER TABLE form_versions DROP COLUMN organization_id;
ALTER TABLE forms DROP COLUMN organization_id;
ALTER TABLE admin_invitations DROP COLUMN organization_id;
ALTER TABLE admin_membership_roles DROP COLUMN organization_id;
ALTER TABLE admin_memberships DROP COLUMN organization_id;
ALTER TABLE access_legacy_approval_roles DROP COLUMN organization_id;
ALTER TABLE access_bootstrap DROP COLUMN organization_id;
ALTER TABLE access_audit DROP COLUMN organization_id;
ALTER TABLE access_assignments DROP COLUMN organization_id;
ALTER TABLE access_role_permissions DROP COLUMN organization_id;
ALTER TABLE access_roles DROP COLUMN organization_id;
ALTER TABLE user_verification_request DROP COLUMN organization_id;
DROP TABLE organization_ownership_quarantine;
DROP TABLE organization_memberships;
DROP TABLE organizations;
COMMIT;
