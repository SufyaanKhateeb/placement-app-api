BEGIN;

CREATE TABLE public_employers (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name text NOT NULL CHECK (length(trim(name)) BETWEEN 1 AND 160)
);

CREATE TABLE public_job_publisher_grants (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    job_id bigint NOT NULL REFERENCES job_opportunities(id) ON DELETE CASCADE,
    employer_id bigint NOT NULL REFERENCES public_employers(id),
    account_type text NOT NULL,
    account_id integer NOT NULL,
    verified_at timestamptz NOT NULL,
    verification_reference text NOT NULL CHECK (length(trim(verification_reference)) > 0),
    revoked_at timestamptz,
    UNIQUE (id, job_id),
    FOREIGN KEY (account_type, account_id) REFERENCES access_accounts ON DELETE CASCADE
);
CREATE UNIQUE INDEX public_job_active_publisher_grant
    ON public_job_publisher_grants(job_id, account_type, account_id) WHERE revoked_at IS NULL;

CREATE TABLE public_jobs (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    slug text NOT NULL UNIQUE DEFAULT replace(gen_random_uuid()::text, '-', ''),
    job_id bigint NOT NULL UNIQUE REFERENCES job_opportunities(id) ON DELETE CASCADE,
    grant_id bigint NOT NULL,
    company_name text NOT NULL,
    title text NOT NULL,
    description text NOT NULL,
    requirements text NOT NULL,
    location text NOT NULL,
    closes_at timestamptz,
    application_access text NOT NULL CHECK (application_access IN ('college_only', 'independent_allowed')),
    withdrawn_at timestamptz,
    FOREIGN KEY (grant_id, job_id) REFERENCES public_job_publisher_grants(id, job_id) ON DELETE CASCADE
);

-- The projection stays global for unauthenticated reads. Source-job
-- lifecycle changes are mirrored in the same transaction without exposing
-- private columns or requiring any default organization for public reads.
CREATE FUNCTION sync_public_job_lifecycle() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE public_jobs
    SET closes_at = NEW.deadline,
        withdrawn_at = COALESCE(withdrawn_at, NEW.deleted_at,
            CASE WHEN NEW.published_at IS NULL OR NEW.post_kind <> 'job' THEN clock_timestamp() END)
    WHERE job_id = NEW.id;
    RETURN NEW;
END;
$$;
CREATE TRIGGER sync_public_job_lifecycle
    AFTER UPDATE OF deleted_at, deadline, published_at, post_kind ON job_opportunities
    FOR EACH ROW EXECUTE FUNCTION sync_public_job_lifecycle();

COMMIT;
