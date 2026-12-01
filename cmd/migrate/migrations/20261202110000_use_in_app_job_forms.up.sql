BEGIN;

ALTER TABLE forms ADD COLUMN job_application BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE job_opportunities
    DROP COLUMN application_form_url,
    ADD COLUMN application_form_id BIGINT,
    ADD COLUMN application_form_version INTEGER,
    ADD FOREIGN KEY (application_form_id, application_form_version)
        REFERENCES form_versions(form_id, version) MATCH FULL;

ALTER TABLE job_applications
    ADD COLUMN form_id BIGINT,
    ADD COLUMN form_version INTEGER,
    ADD COLUMN answers JSONB,
    ADD FOREIGN KEY (form_id, form_version) REFERENCES form_versions(form_id, version) MATCH FULL,
    ADD CHECK ((form_id IS NULL) = (answers IS NULL));

COMMIT;
