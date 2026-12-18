-- Legacy posts have no reliable creator. A publisher can be a different person.
ALTER TABLE job_opportunities
    ADD COLUMN creator_type TEXT CHECK (creator_type IN ('admin', 'user')),
    ADD COLUMN creator_id INTEGER CHECK (creator_id > 0),
    ADD COLUMN deleted_at TIMESTAMPTZ,
    ADD CONSTRAINT post_creator_pair CHECK ((creator_type IS NULL) = (creator_id IS NULL));

CREATE INDEX active_posts_by_creator ON job_opportunities (creator_type, creator_id, id DESC)
    WHERE deleted_at IS NULL;
