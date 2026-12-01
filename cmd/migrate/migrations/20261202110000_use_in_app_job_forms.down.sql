BEGIN;

ALTER TABLE job_applications DROP COLUMN answers, DROP COLUMN form_id, DROP COLUMN form_version;
ALTER TABLE job_opportunities DROP COLUMN application_form_id, DROP COLUMN application_form_version,
    ADD COLUMN application_form_url TEXT NOT NULL DEFAULT '';
ALTER TABLE forms DROP COLUMN job_application;

COMMIT;
