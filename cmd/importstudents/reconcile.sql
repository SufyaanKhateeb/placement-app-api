-- This one-time import accepts only the reconciled, fictional baseline.
-- A conflicting identity or changed baseline aborts the entire transaction.
CREATE TEMP TABLE plan ON COMMIT DROP AS
SELECT i.*, c.student_id IS NOT NULL AS campus, k.student_id IS NOT NULL AS mapped,
       coalesce(k.workspace_student_id,c.workspace_student_id) AS id
FROM incoming i
LEFT JOIN synced_student_records c ON c.source='Campus SIS' AND c.student_id=i.student_id
LEFT JOIN student_source_keys k ON k.source='Legacy College' AND k.student_id=i.student_id;

DO $$
BEGIN
    IF (SELECT count(*) FROM synced_student_records WHERE source='Campus SIS') <> 600
    OR EXISTS (
        SELECT FROM plan p
        LEFT JOIN workspace_students w ON w.id=p.id
        LEFT JOIN synced_student_records s ON s.workspace_student_id=w.id
         AND s.source=CASE WHEN campus THEN 'Campus SIS' ELSE 'Legacy College' END
        WHERE p.email !~ '^[a-z0-9._-]+@campus\.example\.test$'
           OR (NOT campus AND p.email !~ '^student[0-9]+@')
           OR btrim(p.student_id)='' OR btrim(p.first_name)='' OR btrim(p.last_name)=''
           OR EXISTS (SELECT FROM admin_user WHERE lower(email)=p.email)
           OR EXISTS (SELECT FROM app_user WHERE lower(email)=p.email AND id IS DISTINCT FROM w.user_id)
           OR EXISTS (SELECT FROM workspace_students WHERE college_email=p.email AND id IS DISTINCT FROM p.id)
           OR (campus AND NOT EXISTS (SELECT FROM app_user WHERE id=w.user_id AND lower(email)=p.email))
           OR (mapped AND (w.college_email,w.first_name,w.last_name)
               IS DISTINCT FROM (p.email,p.first_name,p.last_name))
           OR (p.id IS NOT NULL AND
               (s.student_id,s.cgpa,s.cgpa_scale,s.active_backlog_count,s.attributes->>'department',s.attributes->>'graduationYear')
               IS DISTINCT FROM (p.student_id,p.cgpa,p.cgpa_scale,p.backlogs,p.department,p.graduation_year::text))
    ) THEN RAISE EXCEPTION 'Legacy roster conflicts with the approved development baseline'; END IF;
END $$;
