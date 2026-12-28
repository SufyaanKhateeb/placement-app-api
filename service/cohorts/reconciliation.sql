-- Disposable, migrated test database only. Verify both the distinct numerator
-- and the post-revocation coverage gap with the product's 100-person fixture.
BEGIN;
DO $$
DECLARE
    cohort bigint;
    summary record;
BEGIN
    INSERT INTO cohorts(name,graduation_year,source,frozen_by_type,frozen_by_id)
    VALUES ('Worked example '||txid_current(),2026,'Fixture','admin',1) RETURNING id INTO cohort;
    INSERT INTO cohort_members(cohort_id,user_id,department,graduation_year)
    SELECT cohort,i,'Unknown',2026 FROM generate_series(1,100) i;
    INSERT INTO placement_outcomes(cohort_id,user_id,reference,state,source,evidence,effective_on,verifier_type,verifier_id)
    SELECT cohort,i,CASE WHEN i<=20 THEN 'A' ELSE '' END,CASE WHEN i<=20 THEN 'accepted' ELSE 'unplaced' END,
           'Fixture','Review',current_date,'admin',1 FROM generate_series(1,85) i
    UNION ALL SELECT cohort,i,'B','accepted','Fixture','Review',current_date,'admin',1 FROM generate_series(1,5) i;
    SELECT * INTO STRICT summary FROM placement_summary WHERE cohort_id=cohort;
    IF (summary.placed,summary.unplaced,summary.unknown,summary.acceptances,summary.offered_students)<>(20,65,15,25,20)
        THEN RAISE EXCEPTION 'Invalid initial summary %',summary; END IF;
    INSERT INTO placement_outcomes(cohort_id,user_id,reference,state,source,evidence,effective_on,verifier_type,verifier_id,previous_id,reason)
    SELECT cohort,20,'A','revoked','Fixture','Correction',current_date,'admin',1,id,'Employer withdrew offer'
    FROM placement_outcomes WHERE cohort_id=cohort AND user_id=20;
    SELECT * INTO STRICT summary FROM placement_summary WHERE cohort_id=cohort;
    IF (summary.placed,summary.unplaced,summary.unknown,summary.acceptances)<>(19,65,16,24)
        THEN RAISE EXCEPTION 'Invalid revised summary %',summary; END IF;
END $$;
ROLLBACK;
