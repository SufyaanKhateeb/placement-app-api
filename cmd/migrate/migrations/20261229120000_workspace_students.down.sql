BEGIN;
-- Refuse to discard imported identities on rollback.
DO $$
DECLARE org bigint;
BEGIN
    FOR org IN SELECT id FROM organizations LOOP
        PERFORM set_config('placement.organization_id',org::text,true);
        IF EXISTS (SELECT FROM student_source_keys) OR EXISTS (SELECT FROM held_student_claims)
            OR EXISTS (SELECT FROM workspace_students WHERE user_id IS NULL) THEN
            RAISE EXCEPTION 'Cannot roll back imported or unclaimed students';
        END IF;
    END LOOP;
END $$;
DROP TRIGGER student_account ON synced_student_records;
DROP FUNCTION project_student_account();
DROP TABLE student_source_keys, held_student_claims;
ALTER TABLE synced_student_records DROP COLUMN workspace_student_id,
    DROP CONSTRAINT student_account_fk,
    DROP CONSTRAINT synced_student_records_pkey,
    ALTER COLUMN user_id SET NOT NULL,
    ADD PRIMARY KEY (source,student_id),
    ADD UNIQUE (source,user_id),
    ADD FOREIGN KEY (user_id) REFERENCES app_user(id) ON DELETE CASCADE;
DROP TABLE workspace_students;
DROP FUNCTION refresh_student_account();
COMMIT;
