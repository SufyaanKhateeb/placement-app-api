-- Run in a migrated test workspace. All fixture changes roll back.
BEGIN;
DO $$
DECLARE
    summary record;
BEGIN
    WITH students AS (
        INSERT INTO app_user(firstname,lastname,email,password)
        SELECT 'Test',i::text,'placement-'||txid_current()||'-'||i||'@example.test','!disabled'
        FROM generate_series(1,100) i RETURNING id,lastname
    )
    INSERT INTO synced_student_records(source,student_id,user_id,last_seen_at,attributes)
    SELECT 'Reconciliation',lastname,id,now(),'{"graduationYear":2198}' FROM students;

    WITH fixture AS MATERIALIZED (
        SELECT user_id,student_id::int AS n FROM synced_student_records WHERE source='Reconciliation'
    )
    INSERT INTO placement_outcomes(user_id,reference,state,source,evidence,effective_on,verifier_type,verifier_id,reason)
    SELECT user_id,CASE WHEN n<=20 THEN 'A' ELSE '' END,
           CASE WHEN n<=20 THEN 'accepted' ELSE 'unplaced' END,
           'Fixture','Review',current_date,'admin',1,''
    FROM fixture WHERE n<=85
    UNION ALL SELECT user_id,'B','accepted','Fixture','Review',current_date,'admin',1,''
    FROM fixture WHERE n<=5;

    SELECT * INTO STRICT summary FROM placement_summary WHERE cohort_id=2198;
    IF (summary.placed,summary.unplaced,summary.unknown,summary.acceptances,summary.offered_students)<>(20,65,15,25,20)
        THEN RAISE EXCEPTION 'Invalid initial summary %',summary; END IF;

    INSERT INTO placement_outcomes(user_id,reference,state,source,evidence,effective_on,verifier_type,verifier_id,previous_id,reason)
    SELECT user_id,'A','revoked','Fixture','Correction',current_date,'admin',1,o.id,'Employer withdrew offer'
    FROM placement_outcomes o JOIN synced_student_records s USING (user_id)
    WHERE s.source='Reconciliation' AND s.student_id='20';
    SELECT * INTO STRICT summary FROM placement_summary WHERE cohort_id=2198;
    IF (summary.placed,summary.unplaced,summary.unknown,summary.acceptances)<>(19,65,16,24)
        THEN RAISE EXCEPTION 'Invalid revised summary %',summary; END IF;

    UPDATE synced_student_records SET attributes='{"graduationYear":2199}'
    WHERE source='Reconciliation' AND student_id='1';
    SELECT * INTO STRICT summary FROM placement_summary WHERE cohort_id=2198;
    IF (summary.placed,summary.unplaced,summary.unknown,summary.acceptances)<>(18,65,16,22)
        THEN RAISE EXCEPTION 'Invalid prior year %',summary; END IF;
    SELECT * INTO STRICT summary FROM placement_summary WHERE cohort_id=2199;
    IF (summary.placed,summary.unplaced,summary.unknown,summary.acceptances,summary.offered_students)<>(1,0,0,2,1)
        THEN RAISE EXCEPTION 'Invalid new year %',summary; END IF;
END $$;
ROLLBACK;
