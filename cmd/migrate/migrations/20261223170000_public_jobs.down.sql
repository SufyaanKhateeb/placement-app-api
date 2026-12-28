BEGIN;
DROP TRIGGER sync_public_job_lifecycle ON job_opportunities;
DROP FUNCTION sync_public_job_lifecycle();
DROP TABLE public_jobs;
DROP TABLE public_job_publisher_grants;
DROP TABLE public_employers;
COMMIT;
