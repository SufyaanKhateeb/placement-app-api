BEGIN;

DROP TRIGGER job_application_history_write ON job_applications;
DROP FUNCTION record_job_application_history();
DROP INDEX job_applications_user_page_idx;
DROP TABLE job_application_history;

COMMIT;
