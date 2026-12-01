BEGIN;

INSERT INTO access_permissions (key, label) VALUES ('jobs.applicants.view', 'View job applicants');

CREATE TABLE job_applications (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id INTEGER NOT NULL,
    job_id BIGINT NOT NULL,
    applied_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    UNIQUE (user_id, job_id),
    FOREIGN KEY (user_id, job_id) REFERENCES job_deliveries(user_id, job_id) ON DELETE CASCADE
);

CREATE INDEX job_applications_job_page_idx ON job_applications(job_id, id DESC);

COMMIT;
