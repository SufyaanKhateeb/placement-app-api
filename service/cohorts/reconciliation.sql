-- Run in a migrated test workspace. All fixture changes roll back.
BEGIN;
DO $$
DECLARE
    summary record;
    claimed integer;
    student bigint;
    frozen bigint;
BEGIN
    WITH students AS (
        INSERT INTO app_user(firstname,lastname,email,password)
        SELECT 'Test',i::text,'placement-'||txid_current()||'-'||i||'@example.test','!disabled'
        FROM generate_series(2,100) i RETURNING id,lastname
    )
    INSERT INTO synced_student_records(source,student_id,user_id,last_seen_at,attributes)
    SELECT 'Reconciliation',lastname,id,now(),'{"graduationYear":2198}' FROM students;

    -- One unclaimed student has two offers and two sources.
    INSERT INTO workspace_students(college_email) VALUES ('claim-'||txid_current()||'@example.test') RETURNING id INTO student;
    INSERT INTO synced_student_records(source,student_id,workspace_student_id,last_seen_at,attributes)
    VALUES ('Reconciliation','1',student,now(),'{"graduationYear":2198}'),
           ('Older','1',student,now()-interval '1 day','{"graduationYear":2199}');

    WITH fixture AS MATERIALIZED (
        SELECT workspace_student_id,student_id::int AS n FROM synced_student_records WHERE source='Reconciliation'
    )
    INSERT INTO placement_outcomes(workspace_student_id,reference,state,source,evidence,effective_on,verifier_type,verifier_id,reason)
    SELECT workspace_student_id,CASE WHEN n<=20 THEN 'A' ELSE '' END,
           CASE WHEN n<=20 THEN 'accepted' ELSE 'unplaced' END,
           'Fixture','Review',current_date,'admin',1,''
    FROM fixture WHERE n<=85
    UNION ALL SELECT workspace_student_id,'B','accepted','Fixture','Review',current_date,'admin',1,''
    FROM fixture WHERE n<=5;

    SELECT * INTO STRICT summary FROM placement_summary WHERE cohort_id=2198;
    IF (summary.placed,summary.unplaced,summary.unknown,summary.acceptances,summary.offered_students)<>(20,65,15,25,20)
        THEN RAISE EXCEPTION 'Invalid initial summary %',summary; END IF;

    INSERT INTO placement_outcomes(workspace_student_id,reference,state,source,evidence,effective_on,verifier_type,verifier_id,previous_id,reason)
    SELECT workspace_student_id,'A','revoked','Fixture','Correction',current_date,'admin',1,o.id,'Employer withdrew offer'
    FROM placement_outcomes o JOIN synced_student_records s USING (workspace_student_id)
    WHERE s.source='Reconciliation' AND s.student_id='20';
    SELECT * INTO STRICT summary FROM placement_summary WHERE cohort_id=2198;
    IF (summary.placed,summary.unplaced,summary.unknown,summary.acceptances)<>(19,65,16,24)
        THEN RAISE EXCEPTION 'Invalid revised summary %',summary; END IF;

    INSERT INTO app_user(firstname,lastname,email,password)
    SELECT 'Claim','Test',college_email,'!disabled' FROM workspace_students WHERE id=student RETURNING id INTO claimed;
    UPDATE workspace_students SET user_id=claimed WHERE id=student;
    IF summary IS DISTINCT FROM (SELECT p FROM placement_summary p WHERE cohort_id=2198)
        THEN RAISE EXCEPTION 'Claim changed totals'; END IF;

    UPDATE synced_student_records SET attributes='{"graduationYear":2199}'
    WHERE source='Reconciliation' AND student_id='1';
    SELECT * INTO STRICT summary FROM placement_summary WHERE cohort_id=2198;
    IF (summary.placed,summary.unplaced,summary.unknown,summary.acceptances,summary.offers,summary.offered_students)<>(18,65,16,22,22,18)
        THEN RAISE EXCEPTION 'Invalid prior year %',summary; END IF;
    SELECT * INTO STRICT summary FROM placement_summary WHERE cohort_id=2199;
    IF (summary.placed,summary.unplaced,summary.unknown,summary.acceptances,summary.offered_students)<>(1,0,0,2,1)
        THEN RAISE EXCEPTION 'Invalid new year %',summary; END IF;
    IF (SELECT count(*) FROM placement_outcomes WHERE workspace_student_id=student)<>2
        THEN RAISE EXCEPTION 'Offer history lost'; END IF;

    UPDATE synced_student_records SET attributes='{}'
    WHERE source='Reconciliation' AND student_id='1';
    IF NOT EXISTS (SELECT FROM placement_students WHERE workspace_student_id=student
        AND graduation_year IS NULL AND department='Unknown' AND exclusion='Missing graduation year'
        AND status='excluded' AND offers=0 AND acceptances=0)
        THEN RAISE EXCEPTION 'Missing academics counted or inferred'; END IF;

    INSERT INTO cohorts(name,graduation_year,source,frozen_by_type,frozen_by_id)
    VALUES ('Reconciliation',2198,'Manual','admin',1) RETURNING id INTO frozen;
    INSERT INTO cohort_members(cohort_id,user_id,department,graduation_year,exclusion)
    VALUES (frozen,claimed,'Former department',2198,'Opted out');
    UPDATE synced_student_records SET attributes='{"graduationYear":2199}'
    WHERE source='Reconciliation' AND student_id='1';
    IF NOT EXISTS (SELECT FROM placement_students WHERE workspace_student_id=student
        AND graduation_year=2199 AND department='Unknown' AND exclusion='Opted out'
        AND status='excluded' AND offers=0 AND acceptances=0)
        THEN RAISE EXCEPTION 'Explicit exclusion lost'; END IF;
END $$;
ROLLBACK;
