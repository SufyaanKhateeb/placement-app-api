UPDATE workspace_students w SET college_email=p.email, first_name=p.first_name, last_name=p.last_name
FROM plan p WHERE p.campus AND w.id=p.id;

INSERT INTO workspace_students(college_email,first_name,last_name)
SELECT email,first_name,last_name FROM plan WHERE id IS NULL ORDER BY student_id;

INSERT INTO student_source_keys(source,student_id,workspace_student_id)
SELECT 'Legacy College',p.student_id,w.id FROM plan p JOIN workspace_students w ON w.college_email=p.email;

-- Preserve the original source, timestamp and extra attributes of exact matches.
INSERT INTO synced_student_records(source,student_id,workspace_student_id,cgpa,cgpa_scale,active_backlog_count,attributes,last_seen_at)
SELECT k.source,k.student_id,k.workspace_student_id,p.cgpa,p.cgpa_scale,p.backlogs,
       jsonb_strip_nulls(jsonb_build_object('department',p.department,'graduationYear',p.graduation_year)),now()
FROM plan p JOIN student_source_keys k USING(student_id)
WHERE k.source='Legacy College' AND NOT p.campus;

DO $$
BEGIN
    IF (SELECT count(*) FROM student_source_keys WHERE source='Legacy College')<>5000
       OR (SELECT count(*) FROM synced_student_records WHERE source='Legacy College' AND user_id IS NULL)<>4400
       OR (SELECT count(*) FROM placement_outcomes)<>768 THEN
        RAISE EXCEPTION 'Unexpected post-import totals';
    END IF;
END $$;
