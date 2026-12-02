CREATE TABLE notifications (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    recipient_type TEXT NOT NULL,
    recipient_id INTEGER NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN (
        'job_delivered', 'application_questions_changed', 'form_submitted',
        'form_resubmitted', 'form_approved', 'form_changes_requested'
    )),
    target_id BIGINT NOT NULL,
    revision INTEGER NOT NULL,
    occurred_at TIMESTAMPTZ NOT NULL DEFAULT statement_timestamp(),
    read_at TIMESTAMPTZ,
    FOREIGN KEY (recipient_type, recipient_id) REFERENCES access_accounts ON DELETE CASCADE,
    UNIQUE (recipient_type, recipient_id, kind, target_id, revision)
);

CREATE INDEX notifications_inbox_idx
    ON notifications (recipient_type, recipient_id, occurred_at DESC, id DESC);
