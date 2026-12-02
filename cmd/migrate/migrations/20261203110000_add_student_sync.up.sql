BEGIN;

CREATE TABLE synced_student_records (
    source TEXT NOT NULL,
    student_id TEXT NOT NULL,
    user_id INTEGER NOT NULL REFERENCES app_user(id) ON DELETE CASCADE,
    cgpa DOUBLE PRECISION,
    cgpa_scale DOUBLE PRECISION,
    active_backlog_count INTEGER CHECK (active_backlog_count >= 0),
    last_seen_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (source, student_id),
    UNIQUE (source, user_id),
    CHECK (
        (cgpa IS NULL AND cgpa_scale IS NULL) OR
        (cgpa IS NOT NULL AND cgpa_scale IS NOT NULL AND cgpa_scale > 0
         AND cgpa_scale < 'Infinity' AND cgpa BETWEEN 0 AND cgpa_scale)
    )
);

CREATE INDEX synced_student_records_user_idx ON synced_student_records(user_id);

CREATE TABLE student_sync_runs (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    source TEXT NOT NULL,
    trigger TEXT NOT NULL CHECK (trigger IN ('manual', 'scheduled')),
    actor_admin_id INTEGER REFERENCES admin_user(id) ON DELETE SET NULL,
    started_at TIMESTAMPTZ NOT NULL,
    finished_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    updated INTEGER NOT NULL CHECK (updated >= 0),
    unchanged INTEGER NOT NULL CHECK (unchanged >= 0),
    rejected INTEGER NOT NULL CHECK (rejected >= 0),
    failure TEXT,
    issues JSONB NOT NULL
);

CREATE INDEX student_sync_runs_latest_idx ON student_sync_runs(source, id DESC);

COMMIT;
