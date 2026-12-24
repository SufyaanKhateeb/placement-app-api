BEGIN;

CREATE TABLE post_media (
    organization_id BIGINT NOT NULL DEFAULT active_organization_id(),
    job_id BIGINT NOT NULL,
    id TEXT NOT NULL,
    position SMALLINT NOT NULL CHECK (position BETWEEN 0 AND 3),
    metadata JSONB NOT NULL CHECK (NOT metadata ? 'data'),
    content BYTEA NOT NULL CHECK (octet_length(content) BETWEEN 1 AND 8388608),
    PRIMARY KEY (organization_id, id),
    FOREIGN KEY (organization_id, job_id)
        REFERENCES job_opportunities(organization_id, id) ON DELETE CASCADE
);
CREATE INDEX post_media_job_idx ON post_media(organization_id, job_id, position);
ALTER TABLE post_media ENABLE ROW LEVEL SECURITY;
ALTER TABLE post_media FORCE ROW LEVEL SECURITY;
CREATE POLICY organization_scope ON post_media
    USING (organization_id = active_organization_id())
    WITH CHECK (organization_id = active_organization_id());

COMMIT;
