BEGIN;

INSERT INTO access_permissions (key,label) VALUES ('feed.moderate','Review reports and moderate feed replies');

CREATE TABLE feed_actions (
    organization_id bigint NOT NULL DEFAULT active_organization_id(),
    job_id bigint NOT NULL,
    account_type text NOT NULL,
    account_id integer NOT NULL,
    action text NOT NULL CHECK (action IN ('helpful','celebrate','vote')),
    choice boolean NOT NULL DEFAULT true,
    PRIMARY KEY (organization_id,job_id,account_type,account_id,action),
    FOREIGN KEY (organization_id,job_id) REFERENCES job_opportunities(organization_id,id) ON DELETE CASCADE,
    FOREIGN KEY (organization_id,account_type,account_id) REFERENCES organization_memberships ON DELETE CASCADE
);
CREATE TABLE feed_replies (
    organization_id bigint NOT NULL DEFAULT active_organization_id(),
    job_id bigint NOT NULL,
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_type text NOT NULL,
    account_id integer NOT NULL,
    staff boolean NOT NULL,
    body text NOT NULL CHECK (length(body) BETWEEN 1 AND 1000),
    parent_id bigint,
    mention boolean NOT NULL DEFAULT false CHECK (NOT mention OR parent_id IS NOT NULL),
    occurred_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    removed_at timestamptz,
    PRIMARY KEY (organization_id,job_id,id),
    FOREIGN KEY (organization_id,job_id,parent_id) REFERENCES feed_replies(organization_id,job_id,id) ON DELETE CASCADE,
    FOREIGN KEY (organization_id,job_id) REFERENCES job_opportunities(organization_id,id) ON DELETE CASCADE,
    FOREIGN KEY (organization_id,account_type,account_id) REFERENCES organization_memberships ON DELETE CASCADE
);
CREATE TABLE feed_reports (
    organization_id bigint NOT NULL DEFAULT active_organization_id(),
    job_id bigint NOT NULL,
    account_type text NOT NULL,
    account_id integer NOT NULL,
    target bigint NOT NULL DEFAULT 0,
    reason text NOT NULL CHECK (reason IN ('spam','abuse','misleading')),
    occurred_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    resolved_at timestamptz,
    PRIMARY KEY (organization_id,job_id,account_type,account_id,target),
    FOREIGN KEY (organization_id,job_id) REFERENCES job_opportunities(organization_id,id) ON DELETE CASCADE,
    FOREIGN KEY (organization_id,account_type,account_id) REFERENCES organization_memberships ON DELETE CASCADE
);
CREATE INDEX feed_reports_pending ON feed_reports (organization_id,job_id,target) WHERE resolved_at IS NULL;
ALTER TABLE job_opportunities ADD COLUMN poll_question text CHECK (length(poll_question) BETWEEN 1 AND 180);

DO $$
DECLARE relation text;
BEGIN
    FOREACH relation IN ARRAY ARRAY['feed_actions','feed_replies','feed_reports'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY',relation);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY',relation);
        EXECUTE format('CREATE POLICY organization_scope ON %I USING (organization_id=active_organization_id()) WITH CHECK (organization_id=active_organization_id())',relation);
    END LOOP;
END $$;

ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind IN (
    'job_delivered','application_questions_changed','form_submitted','form_resubmitted',
    'form_approved','form_changes_requested','feed_reply','feed_mention'
));
-- Revisions of a published post cannot change its delivery snapshot.
CREATE FUNCTION protect_published_job_audience() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.published_at IS NOT NULL AND
        (NEW.verified_audience, NEW.audience_role_ids, NEW.saved_snapshot)
        IS DISTINCT FROM (OLD.verified_audience, OLD.audience_role_ids, OLD.saved_snapshot)
    THEN
        RAISE EXCEPTION 'published delivery audience is immutable' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER protect_published_job_audience
    BEFORE UPDATE OF verified_audience, audience_role_ids, saved_snapshot ON job_opportunities
    FOR EACH ROW EXECUTE FUNCTION protect_published_job_audience();
COMMIT;
