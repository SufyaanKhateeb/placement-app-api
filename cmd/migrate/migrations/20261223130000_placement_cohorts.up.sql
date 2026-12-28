BEGIN;
INSERT INTO access_permissions(key,label) VALUES ('placements.manage','Freeze cohorts and verify placement outcomes');

CREATE TABLE cohorts (
    organization_id bigint NOT NULL DEFAULT active_organization_id() REFERENCES organizations,
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name text NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
    graduation_year int NOT NULL CHECK (graduation_year BETWEEN 1900 AND 2200),
    source text NOT NULL,
    frozen_at timestamptz NOT NULL DEFAULT now(),
    frozen_by_type text NOT NULL,
    frozen_by_id integer NOT NULL,
    UNIQUE (organization_id,id),
    UNIQUE (organization_id,name)
);
CREATE TABLE cohort_members (
    organization_id bigint NOT NULL DEFAULT active_organization_id(),
    cohort_id bigint NOT NULL,
    user_id integer NOT NULL,
    department text NOT NULL CHECK (length(department) BETWEEN 1 AND 200),
    graduation_year int,
    exclusion text NOT NULL DEFAULT '',
    PRIMARY KEY (organization_id,cohort_id,user_id),
    FOREIGN KEY (organization_id,cohort_id) REFERENCES cohorts(organization_id,id),
    CHECK (graduation_year IS NOT NULL OR exclusion<>'')
);
-- A blank offer reference denotes a reviewed student status independent of
-- offers. A nonblank reference is unique per student and represents one offer.
CREATE TABLE placement_outcomes (
    organization_id bigint NOT NULL DEFAULT active_organization_id(),
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    cohort_id bigint NOT NULL,
    user_id integer NOT NULL,
    reference text NOT NULL CHECK (length(reference)<=120),
    state text NOT NULL CHECK (
        (reference='' AND state IN ('unplaced','unknown')) OR
        (reference<>'' AND state IN ('offered','accepted','withdrawn','revoked'))
    ),
    source text NOT NULL CHECK (length(source) BETWEEN 1 AND 160),
    evidence text NOT NULL CHECK (length(evidence) BETWEEN 1 AND 500),
    effective_on date NOT NULL,
    verified_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    verifier_type text NOT NULL,
    verifier_id integer NOT NULL,
    previous_id bigint,
    reason text NOT NULL CHECK (length(reason)<=500 AND (previous_id IS NULL OR reason<>'')),
    FOREIGN KEY (organization_id,cohort_id,user_id) REFERENCES cohort_members,
    UNIQUE (organization_id,cohort_id,user_id,reference,id),
    FOREIGN KEY (organization_id,cohort_id,user_id,reference,previous_id)
        REFERENCES placement_outcomes(organization_id,cohort_id,user_id,reference,id),
    UNIQUE NULLS NOT DISTINCT (organization_id,cohort_id,user_id,reference,previous_id)
);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['cohorts','cohort_members','placement_outcomes'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY',t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY',t);
        EXECUTE format('CREATE POLICY scoped_read ON %I FOR SELECT USING (organization_id=active_organization_id())',t);
        EXECUTE format('CREATE POLICY scoped_insert ON %I FOR INSERT WITH CHECK (organization_id=active_organization_id())',t);
    END LOOP;
END $$;

CREATE VIEW placement_students WITH (security_invoker=true) AS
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
