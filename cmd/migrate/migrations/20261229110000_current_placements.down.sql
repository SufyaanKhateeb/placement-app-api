BEGIN;
-- A frozen roster cannot represent new student-level outcomes. Fail safely if present.
ALTER TABLE placement_outcomes ALTER COLUMN cohort_id SET NOT NULL,
    DROP CONSTRAINT student_revision,
    DROP CONSTRAINT placement_outcomes_organization_id_user_id_reference_id_key;
UPDATE access_permissions SET label='Freeze cohorts and verify placement outcomes' WHERE key='placements.manage';
CREATE OR REPLACE VIEW placement_students WITH (security_invoker=true) AS
WITH latest AS (
    SELECT DISTINCT ON (organization_id,cohort_id,user_id,reference)
           organization_id,cohort_id,user_id,reference,id,state
    FROM placement_outcomes
    ORDER BY organization_id,cohort_id,user_id,reference,id DESC
), totals AS (
    SELECT organization_id,cohort_id,user_id,
        count(*) FILTER (WHERE state IN ('offered','accepted')) AS offers,
        count(*) FILTER (WHERE state='accepted') AS acceptances,
        max(id) FILTER (WHERE state='unplaced') > coalesce(max(id) FILTER (WHERE reference<>''),0) AS reviewed_unplaced
    FROM latest GROUP BY organization_id,cohort_id,user_id
)
SELECT m.*,coalesce(t.offers,0) AS offers,coalesce(t.acceptances,0) AS acceptances,
    CASE WHEN m.exclusion<>'' THEN 'excluded'
         WHEN t.acceptances>0 THEN 'placed'
         WHEN t.reviewed_unplaced THEN 'unplaced'
         ELSE 'unknown' END AS status
FROM cohort_members m LEFT JOIN totals t USING (organization_id,cohort_id,user_id);

DROP VIEW current_placement_groups, current_placement_members;
COMMIT;
