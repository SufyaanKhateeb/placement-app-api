BEGIN;
SET LOCAL lock_timeout='10s';
ALTER TABLE placement_outcomes ADD COLUMN workspace_student_id bigint,
    ALTER COLUMN user_id DROP NOT NULL;

-- Outcomes are append-only. Permit only the migration to fill the identity.
CREATE POLICY backfill_student ON placement_outcomes FOR UPDATE
    USING (organization_id=active_organization_id());
DO $$
DECLARE
    org bigint;
    former_user integer;
    student bigint;
BEGIN
    FOR org IN SELECT id FROM organizations LOOP
        PERFORM set_config('placement.organization_id',org::text,true);
        -- Manual members may never have had a sync record.
        INSERT INTO workspace_students (organization_id,user_id)
        SELECT org,u.id FROM app_user u JOIN (
            SELECT user_id FROM cohort_members WHERE organization_id=org
            UNION SELECT user_id FROM placement_outcomes WHERE organization_id=org
        ) members ON members.user_id=u.id
        ON CONFLICT DO NOTHING;

        UPDATE placement_outcomes o SET workspace_student_id=w.id
        FROM workspace_students w
        WHERE o.organization_id=org AND w.organization_id=org AND w.user_id=o.user_id;

        -- Deleted accounts can still have immutable history. Keep each chain
        -- together without inventing an account, email or current enrollment.
        FOR former_user IN SELECT DISTINCT user_id FROM placement_outcomes
            WHERE organization_id=org AND workspace_student_id IS NULL
        LOOP
            INSERT INTO workspace_students (organization_id) VALUES (org) RETURNING id INTO student;
            UPDATE placement_outcomes SET workspace_student_id=student
            WHERE organization_id=org AND user_id=former_user;
        END LOOP;
    END LOOP;
END $$;
DROP POLICY backfill_student ON placement_outcomes;

-- Preserve the original account and frozen cohort on historical entries.
ALTER TABLE placement_outcomes
    ALTER COLUMN workspace_student_id SET NOT NULL,
    ADD FOREIGN KEY (organization_id,workspace_student_id) REFERENCES workspace_students,
    DROP CONSTRAINT placement_outcomes_organization_id_cohort_id_user_id_refer_key1,
    ADD UNIQUE NULLS NOT DISTINCT (organization_id,cohort_id,workspace_student_id,reference,previous_id),
    ADD UNIQUE (organization_id,workspace_student_id,reference,id),
    ADD CONSTRAINT workspace_student_revision FOREIGN KEY (organization_id,workspace_student_id,reference,previous_id)
        REFERENCES placement_outcomes(organization_id,workspace_student_id,reference,id);

DROP VIEW placement_summary, placement_students, current_placement_groups, current_placement_members;

CREATE VIEW current_placement_members WITH (security_invoker=true) AS
WITH synced AS (
    SELECT DISTINCT ON (organization_id,workspace_student_id) organization_id,workspace_student_id,
        nullif(btrim(attributes->>'department'),'') AS department,
        CASE WHEN attributes->>'graduationYear' ~ '^[0-9]{4}$'
             THEN (attributes->>'graduationYear')::int END AS yr
    FROM synced_student_records
    ORDER BY organization_id,workspace_student_id,last_seen_at DESC,source
), legacy AS (
    SELECT DISTINCT ON (organization_id,user_id) organization_id,user_id,department,
        graduation_year AS yr,exclusion
    FROM cohort_members ORDER BY organization_id,user_id,cohort_id DESC
), roster AS (
    SELECT w.organization_id,w.id AS workspace_student_id,w.user_id,
        CASE WHEN s.workspace_student_id IS NULL THEN l.department ELSE s.department END AS department,
        CASE WHEN s.workspace_student_id IS NULL THEN l.yr ELSE s.yr END AS yr,
        CASE WHEN l.exclusion NOT IN ('Missing graduation year','Different graduation year')
             THEN l.exclusion ELSE '' END AS exclusion
    FROM workspace_students w
    LEFT JOIN synced s ON s.organization_id=w.organization_id AND s.workspace_student_id=w.id
    LEFT JOIN legacy l ON l.organization_id=w.organization_id AND l.user_id=w.user_id
    WHERE w.organization_id=active_organization_id()
      AND (s.workspace_student_id IS NOT NULL OR
           (l.user_id IS NOT NULL AND EXISTS (SELECT FROM workspace_users u WHERE u.id=w.user_id)))
)
SELECT organization_id,CASE WHEN yr BETWEEN 1900 AND 2200 THEN yr ELSE 1 END::bigint AS cohort_id,
       workspace_student_id,user_id,coalesce(department,'Unknown') AS department,
       CASE WHEN yr BETWEEN 1900 AND 2200 THEN yr END AS graduation_year,
       CASE WHEN yr BETWEEN 1900 AND 2200 THEN exclusion ELSE 'Missing graduation year' END AS exclusion
FROM roster;

CREATE VIEW current_placement_groups WITH (security_invoker=true) AS
SELECT DISTINCT organization_id,cohort_id AS id,graduation_year,
       coalesce('Class of '||graduation_year,'Missing graduation year') AS name
FROM current_placement_members;

CREATE VIEW placement_students WITH (security_invoker=true) AS
WITH latest AS (
    SELECT DISTINCT ON (organization_id,workspace_student_id,reference)
           organization_id,workspace_student_id,reference,id,state
    FROM placement_outcomes
    ORDER BY organization_id,workspace_student_id,reference,id DESC
), totals AS (
    SELECT organization_id,workspace_student_id,
        count(*) FILTER (WHERE state IN ('offered','accepted')) AS offers,
        count(*) FILTER (WHERE state='accepted') AS acceptances,
        max(id) FILTER (WHERE state='unplaced') > coalesce(max(id) FILTER (WHERE reference<>''),0) AS reviewed_unplaced
    FROM latest GROUP BY organization_id,workspace_student_id
)
SELECT m.*,
    CASE WHEN exclusion='' THEN coalesce(t.offers,0) ELSE 0 END AS offers,
    CASE WHEN exclusion='' THEN coalesce(t.acceptances,0) ELSE 0 END AS acceptances,
    CASE WHEN m.exclusion<>'' THEN 'excluded'
         WHEN t.acceptances>0 THEN 'placed'
         WHEN t.reviewed_unplaced THEN 'unplaced'
         ELSE 'unknown' END AS status
FROM current_placement_members m LEFT JOIN totals t USING (organization_id,workspace_student_id);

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
