BEGIN;
-- Refuse rollback if any outcome has no account to carry its history.
CREATE POLICY restore_account ON placement_outcomes FOR UPDATE
    USING (organization_id=active_organization_id());
DO $$
DECLARE org bigint;
BEGIN
    FOR org IN SELECT id FROM organizations LOOP
        PERFORM set_config('placement.organization_id',org::text,true);
        UPDATE placement_outcomes o SET user_id=w.user_id FROM workspace_students w
        WHERE o.organization_id=org AND w.organization_id=org
          AND w.id=o.workspace_student_id AND o.user_id IS NULL;
    END LOOP;
END $$;
DROP POLICY restore_account ON placement_outcomes;
DROP VIEW placement_summary, placement_students, current_placement_groups, current_placement_members;

ALTER TABLE placement_outcomes ALTER COLUMN user_id SET NOT NULL,
    DROP COLUMN workspace_student_id,
    ADD CONSTRAINT placement_outcomes_organization_id_cohort_id_user_id_refer_key1
        UNIQUE NULLS NOT DISTINCT (organization_id,cohort_id,user_id,reference,previous_id);

CREATE VIEW current_placement_members WITH (security_invoker=true) AS
WITH synced AS (
    SELECT DISTINCT ON (organization_id,user_id) organization_id,user_id,
        nullif(btrim(attributes->>'department'),'') AS department,
        CASE WHEN attributes->>'graduationYear' ~ '^[0-9]{4}$'
             THEN (attributes->>'graduationYear')::int END AS yr
    FROM synced_student_records
    ORDER BY organization_id,user_id,last_seen_at DESC,source
), legacy AS (
    SELECT DISTINCT ON (organization_id,user_id) organization_id,user_id,department,
        graduation_year AS yr,exclusion
    FROM cohort_members ORDER BY organization_id,user_id,cohort_id DESC
), roster AS (
    SELECT organization_id,user_id,
        CASE WHEN s.user_id IS NULL THEN l.department ELSE s.department END AS department,
        CASE WHEN s.user_id IS NULL THEN l.yr ELSE s.yr END AS yr,
        CASE WHEN l.exclusion NOT IN ('Missing graduation year','Different graduation year')
             THEN l.exclusion ELSE '' END AS exclusion
    FROM synced s FULL JOIN legacy l USING (organization_id,user_id)
)
SELECT organization_id,CASE WHEN yr BETWEEN 1900 AND 2200 THEN yr ELSE 1 END::bigint AS cohort_id,
       user_id,coalesce(department,'Unknown') AS department,
       CASE WHEN yr BETWEEN 1900 AND 2200 THEN yr END AS graduation_year,
       CASE WHEN yr BETWEEN 1900 AND 2200 THEN exclusion ELSE 'Missing graduation year' END AS exclusion
FROM roster JOIN workspace_users u ON u.id=roster.user_id
WHERE organization_id=active_organization_id();

CREATE VIEW current_placement_groups WITH (security_invoker=true) AS
SELECT DISTINCT organization_id,cohort_id AS id,graduation_year,
       coalesce('Class of '||graduation_year,'Missing graduation year') AS name
FROM current_placement_members;

CREATE VIEW placement_students WITH (security_invoker=true) AS
WITH latest AS (
    SELECT DISTINCT ON (organization_id,user_id,reference)
           organization_id,user_id,reference,id,state
    FROM placement_outcomes
    ORDER BY organization_id,user_id,reference,id DESC
), totals AS (
    SELECT organization_id,user_id,
        count(*) FILTER (WHERE state IN ('offered','accepted')) AS offers,
        count(*) FILTER (WHERE state='accepted') AS acceptances,
        max(id) FILTER (WHERE state='unplaced') > coalesce(max(id) FILTER (WHERE reference<>''),0) AS reviewed_unplaced
    FROM latest GROUP BY organization_id,user_id
)
SELECT m.*,
    CASE WHEN exclusion='' THEN coalesce(t.offers,0) ELSE 0 END AS offers,
    CASE WHEN exclusion='' THEN coalesce(t.acceptances,0) ELSE 0 END AS acceptances,
    CASE WHEN m.exclusion<>'' THEN 'excluded'
         WHEN t.acceptances>0 THEN 'placed'
         WHEN t.reviewed_unplaced THEN 'unplaced'
         ELSE 'unknown' END AS status
FROM current_placement_members m LEFT JOIN totals t USING (organization_id,user_id);

CREATE VIEW placement_summary WITH (security_invoker=true) AS
SELECT organization_id,cohort_id,department,graduation_year,
    count(*) FILTER (WHERE status='placed') AS placed,
    count(*) FILTER (WHERE status='unplaced') AS unplaced,
    count(*) FILTER (WHERE status='unknown') AS unknown,
    count(*) FILTER (WHERE status='excluded') AS excluded,
    sum(offers)::bigint AS offers,count(*) FILTER (WHERE offers>0) AS offered_students,
    sum(acceptances)::bigint AS acceptances
FROM placement_students GROUP BY organization_id,cohort_id,department,graduation_year;
COMMIT;
