BEGIN;

-- Keep the backfill and trigger installation on the same side of every write.
LOCK TABLE job_applications IN SHARE ROW EXCLUSIVE MODE;

CREATE TABLE job_application_history (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    application_id BIGINT NOT NULL REFERENCES job_applications(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('retained', 'initial', 'update')),
    submitted_at TIMESTAMPTZ,
    form_id BIGINT,
    form_version INTEGER,
    answers JSONB,
    FOREIGN KEY (form_id, form_version) REFERENCES form_versions(form_id, version) MATCH FULL,
    CHECK ((form_id IS NULL) = (answers IS NULL)),
    CHECK ((kind = 'retained') = (submitted_at IS NULL))
);

CREATE INDEX job_application_history_application_idx ON job_application_history(application_id, id DESC);
CREATE INDEX job_applications_user_page_idx ON job_applications(user_id, id DESC);

-- Older rows carry the receipt date but no timestamp for the saved answers.
INSERT INTO job_application_history (application_id, kind, form_id, form_version, answers)
SELECT id, 'retained', form_id, form_version, answers FROM job_applications;

CREATE FUNCTION record_job_application_history() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        INSERT INTO job_application_history (application_id, kind, submitted_at, form_id, form_version, answers)
        VALUES (NEW.id, 'initial', NEW.applied_at, NEW.form_id, NEW.form_version, NEW.answers);
    ELSIF (OLD.form_id, OLD.form_version, OLD.answers) IS DISTINCT FROM
          (NEW.form_id, NEW.form_version, NEW.answers) THEN
        INSERT INTO job_application_history (application_id, kind, submitted_at, form_id, form_version, answers)
        VALUES (NEW.id, 'update', statement_timestamp(), NEW.form_id, NEW.form_version, NEW.answers);
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER job_application_history_write
AFTER INSERT OR UPDATE OF form_id, form_version, answers ON job_applications
FOR EACH ROW EXECUTE FUNCTION record_job_application_history();

COMMIT;
