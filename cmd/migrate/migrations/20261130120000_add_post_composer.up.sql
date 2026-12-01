BEGIN;

ALTER TABLE job_opportunities
    DROP CONSTRAINT job_opportunities_check,
    ADD COLUMN post_kind TEXT NOT NULL DEFAULT 'job' CHECK (post_kind IN ('job', 'post')),
    ADD COLUMN location TEXT NOT NULL DEFAULT '' CHECK (char_length(location) <= 160),
    ADD CONSTRAINT job_opportunities_publication_check CHECK (
        (published_at IS NULL AND publisher_type IS NULL AND publisher_id IS NULL
            AND NOT verified_audience AND cardinality(audience_role_ids) = 0 AND recipient_count = 0)
        OR
        (published_at IS NOT NULL AND publisher_type IS NOT NULL AND publisher_id IS NOT NULL
            AND (verified_audience OR cardinality(audience_role_ids) > 0)
            AND btrim(description) <> ''
            AND (post_kind = 'post' OR (btrim(company) <> '' AND btrim(title) <> '')))
    );

COMMIT;