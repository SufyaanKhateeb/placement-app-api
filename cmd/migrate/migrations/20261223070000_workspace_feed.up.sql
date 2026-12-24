BEGIN;

-- Viewing all published posts is independent from publishing or reviewing applicants.
INSERT INTO access_permissions (key, label)
VALUES ('feed.staff.view', 'Read all published posts in the staff feed');

CREATE TABLE feed_bookmarks (
    organization_id BIGINT NOT NULL DEFAULT active_organization_id(),
    account_type TEXT NOT NULL,
    account_id INTEGER NOT NULL,
    staff_mode BOOLEAN NOT NULL,
    job_id BIGINT NOT NULL,
    saved_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (organization_id, account_type, account_id, staff_mode, job_id),
    FOREIGN KEY (organization_id, account_type, account_id)
        REFERENCES organization_memberships(organization_id, account_type, account_id) ON DELETE CASCADE,
    FOREIGN KEY (organization_id, job_id)
        REFERENCES job_opportunities(organization_id, id) ON DELETE CASCADE
);
ALTER TABLE feed_bookmarks ENABLE ROW LEVEL SECURITY;
ALTER TABLE feed_bookmarks FORCE ROW LEVEL SECURITY;
CREATE POLICY organization_scope ON feed_bookmarks
    USING (organization_id = active_organization_id())
    WITH CHECK (organization_id = active_organization_id());

CREATE INDEX feed_bookmarks_job_idx ON feed_bookmarks(organization_id, job_id);
CREATE INDEX feed_publication_idx ON job_opportunities(organization_id, published_at DESC, id DESC)
    WHERE published_at IS NOT NULL AND deleted_at IS NULL;

COMMIT;
