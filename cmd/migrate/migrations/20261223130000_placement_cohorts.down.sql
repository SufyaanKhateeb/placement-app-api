BEGIN;
DO $$ BEGIN
    IF EXISTS (SELECT FROM cohorts) THEN RAISE EXCEPTION 'Archive cohorts before rollback'; END IF;
END $$;
DROP VIEW placement_summary, placement_students;
DROP TABLE placement_outcomes, cohort_members, cohorts;
DELETE FROM access_role_permissions WHERE permission_key='placements.manage';
DELETE FROM access_permissions WHERE key='placements.manage';
COMMIT;
