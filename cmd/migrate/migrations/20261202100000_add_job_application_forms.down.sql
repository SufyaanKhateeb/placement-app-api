BEGIN;

ALTER TABLE job_applications DROP COLUMN form_self_reported;
ALTER TABLE job_opportunities DROP COLUMN application_form_url, DROP COLUMN application_revision;

COMMIT;
