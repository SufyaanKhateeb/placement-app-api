-- Run with psql -X -v ON_ERROR_STOP=1 -f cmd/migrate/ownership-audit.sql.
-- No calls to migrate.New: even an otherwise read-only migrate command can
-- initialize the schema version table. This report also works before backfill.
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;

SELECT * FROM (VALUES
    ('app_user', (SELECT count(*) FROM app_user)),
    ('admin_user', (SELECT count(*) FROM admin_user)),
    ('access_accounts', (SELECT count(*) FROM access_accounts)),
    ('user_verification_request', (SELECT count(*) FROM user_verification_request)),
    ('access_roles', (SELECT count(*) FROM access_roles)),
    ('access_role_permissions', (SELECT count(*) FROM access_role_permissions)),
    ('access_assignments', (SELECT count(*) FROM access_assignments)),
    ('access_audit', (SELECT count(*) FROM access_audit)),
    ('access_bootstrap', (SELECT count(*) FROM access_bootstrap)),
    ('access_legacy_approval_roles', (SELECT count(*) FROM access_legacy_approval_roles)),
    ('admin_memberships', (SELECT count(*) FROM admin_memberships)),
    ('admin_membership_roles', (SELECT count(*) FROM admin_membership_roles)),
    ('admin_invitations', (SELECT count(*) FROM admin_invitations)),
    ('forms', (SELECT count(*) FROM forms)),
    ('form_versions', (SELECT count(*) FROM form_versions)),
    ('form_submissions', (SELECT count(*) FROM form_submissions)),
    ('form_verifications', (SELECT count(*) FROM form_verifications)),
    ('student_sync_runs', (SELECT count(*) FROM student_sync_runs)),
    ('synced_student_records', (SELECT count(*) FROM synced_student_records)),
    ('audience_fields', (SELECT count(*) FROM audience_fields)),
    ('saved_audiences', (SELECT count(*) FROM saved_audiences)),
    ('job_opportunities', (SELECT count(*) FROM job_opportunities)),
    ('job_deliveries', (SELECT count(*) FROM job_deliveries)),
    ('job_applications', (SELECT count(*) FROM job_applications)),
    ('job_application_history', (SELECT count(*) FROM job_application_history)),
    ('notifications', (SELECT count(*) FROM notifications))
) AS inventory(relation_name, rows_expected) ORDER BY relation_name;

SELECT account_type, count(*) AS expected_memberships FROM access_accounts GROUP BY account_type ORDER BY account_type;
SELECT source, count(*) AS academic_records FROM synced_student_records GROUP BY source ORDER BY source;

SELECT * FROM (VALUES
    ('app_user', 'missing_access_account', (SELECT count(*) FROM app_user u WHERE NOT EXISTS (
        SELECT FROM access_accounts a WHERE a.account_type='user' AND a.account_id=u.id))),
    ('admin_user', 'missing_access_account', (SELECT count(*) FROM admin_user u WHERE NOT EXISTS (
        SELECT FROM access_accounts a WHERE a.account_type='admin' AND a.account_id=u.id))),
    ('job_opportunities', 'unknown_creator', (SELECT count(*) FROM job_opportunities j WHERE NOT EXISTS (
        SELECT FROM access_accounts a WHERE (a.account_type,a.account_id)=(j.creator_type,j.creator_id)))),
    ('job_opportunities', 'unknown_publisher', (SELECT count(*) FROM job_opportunities j WHERE j.published_at IS NOT NULL AND NOT EXISTS (
        SELECT FROM access_accounts a WHERE (a.account_type,a.account_id)=(j.publisher_type,j.publisher_id)))),
    ('access_audit', 'unknown_actor', (SELECT count(*) FROM access_audit h WHERE
        (h.actor_id IS NOT NULL OR h.actor_type IS NOT NULL) AND NOT EXISTS (
        SELECT FROM access_accounts a WHERE (a.account_type,a.account_id)=(h.actor_type,h.actor_id))))
) AS anomalies(relation_name, reason, expected_quarantine) ORDER BY relation_name, reason;

COMMIT;
