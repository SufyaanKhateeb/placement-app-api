DROP TRIGGER immutable_submission ON job_applications;
ALTER TABLE job_applications DROP COLUMN resume_id;
DROP TABLE resume_versions;
DROP FUNCTION protect_resume_version();
