BEGIN;

ALTER TABLE job_opportunities
    DROP CONSTRAINT job_opportunities_publication_check,
    DROP COLUMN post_kind,
    DROP COLUMN location,
    ADD CONSTRAINT job_opportunities_check CHECK (
        (published_at IS NULL AND publisher_type IS NULL AND publisher_id IS NULL
            AND NOT verified_audience AND cardinality(audience_role_ids) = 0 AND recipient_count = 0)
        OR
        (published_at IS NOT NULL AND publisher_type IS NOT NULL AND publisher_id IS NOT NULL
            AND (verified_audience OR cardinality(audience_role_ids) > 0)
            AND btrim(company) <> '' AND btrim(title) <> '' AND btrim(description) <> '')
    );

COMMIT;