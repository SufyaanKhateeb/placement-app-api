BEGIN;

ALTER TABLE job_opportunities ADD COLUMN application_form_url TEXT NOT NULL DEFAULT '',
    ADD COLUMN application_revision INTEGER NOT NULL DEFAULT 1;
ALTER TABLE job_applications ADD COLUMN form_self_reported BOOLEAN NOT NULL DEFAULT FALSE;

COMMIT;
