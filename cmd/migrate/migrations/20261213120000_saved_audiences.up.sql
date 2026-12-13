BEGIN;
ALTER TABLE synced_student_records ADD COLUMN attributes jsonb NOT NULL DEFAULT '{}';
CREATE TABLE audience_fields (
    name text PRIMARY KEY,
    kind text NOT NULL CHECK (kind IN ('string','boolean','number'))
);
CREATE TABLE saved_audiences (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name text NOT NULL,
    rule jsonb NOT NULL
);
CREATE UNIQUE INDEX saved_audience_names ON saved_audiences(lower(name));
INSERT INTO saved_audiences(name,rule) VALUES
('Final-year Engineering students','{"join":"and","rules":[{"field":"department","op":"eq","value":"Engineering"},{"field":"finalYear","op":"eq","value":"true"}]}'),
('Final-year students','{"field":"finalYear","op":"eq","value":"true"}'),
('Students with no active backlogs','{"field":"activeBacklogCount","op":"eq","value":"0"}'),
('Students with active backlogs','{"field":"activeBacklogCount","op":"gt","value":"0"}');
ALTER TABLE job_opportunities ADD COLUMN saved_snapshot jsonb NOT NULL DEFAULT '[]';
ALTER TABLE job_opportunities DROP CONSTRAINT job_opportunities_publication_check, ADD CONSTRAINT job_opportunities_publication_check CHECK (
        (published_at IS NULL AND publisher_type IS NULL AND publisher_id IS NULL
            AND saved_snapshot = '[]' AND NOT verified_audience AND cardinality(audience_role_ids) = 0 AND recipient_count = 0)
        OR
        (published_at IS NOT NULL AND publisher_type IS NOT NULL AND publisher_id IS NOT NULL
            AND (verified_audience OR jsonb_array_length(saved_snapshot) > 0 OR cardinality(audience_role_ids) > 0)
            AND btrim(description) <> ''
            AND (post_kind = 'post' OR (btrim(company) <> '' AND btrim(title) <> '')))
    );

COMMIT;
