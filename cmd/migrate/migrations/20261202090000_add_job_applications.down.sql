BEGIN;
DROP TABLE job_applications;
DELETE FROM access_role_permissions WHERE permission_key = 'jobs.applicants.view';
DELETE FROM access_permissions WHERE key = 'jobs.applicants.view';
COMMIT;
