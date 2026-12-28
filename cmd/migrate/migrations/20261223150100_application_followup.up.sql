BEGIN;

INSERT INTO access_permissions(key,label) VALUES ('reports.followup','Preview recipients and send application reminders');

CREATE TABLE application_followup_previews (
    organization_id bigint NOT NULL DEFAULT active_organization_id(),
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    job_id bigint NOT NULL,
    actor_type text NOT NULL,
    actor_id int NOT NULL,
    recipient_ids int[] NOT NULL,
    preview_count int NOT NULL CHECK (preview_count >= 0),
    expires_at timestamptz NOT NULL DEFAULT (clock_timestamp() + interval '15 minutes'),
    sent_count int CHECK (sent_count BETWEEN 0 AND preview_count),
    FOREIGN KEY (organization_id,job_id) REFERENCES job_opportunities(organization_id,id) ON DELETE CASCADE,
    FOREIGN KEY (actor_type,actor_id) REFERENCES access_accounts ON DELETE CASCADE,
    UNIQUE (organization_id,job_id,actor_type,actor_id),
    CHECK (cardinality(recipient_ids) = CASE WHEN sent_count IS NULL THEN preview_count ELSE 0 END)
);

ALTER TABLE application_followup_previews ENABLE ROW LEVEL SECURITY;
ALTER TABLE application_followup_previews FORCE ROW LEVEL SECURITY;
CREATE POLICY organization_scope ON application_followup_previews
    USING (organization_id=active_organization_id()) WITH CHECK (organization_id=active_organization_id());
CREATE INDEX application_followup_expiry ON application_followup_previews(organization_id,expires_at);

ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind IN (
    'job_delivered', 'application_questions_changed', 'form_submitted', 'form_resubmitted',
    'form_approved', 'form_changes_requested', 'feed_reply', 'feed_mention', 'application_reminder'
));

COMMIT;
