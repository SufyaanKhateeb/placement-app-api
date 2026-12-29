WITH current_enrollment AS (
    SELECT DISTINCT ON (student_no) student_no, program_id, graduation_year
    FROM college.enrollments
    WHERE ended_on IS NULL
    ORDER BY student_no, started_on DESC
), latest_result AS (
    SELECT DISTINCT ON (student_no) student_no, cgpa, grade_scale
    FROM college.term_results
    ORDER BY student_no, term_no DESC
), active AS (
    SELECT student_no, count(*)::int AS backlog_count
    FROM college.backlogs
    WHERE cleared_on IS NULL
    GROUP BY student_no
)
SELECT s.student_no AS student_id, s.college_email AS email,
       s.given_name AS first_name, s.family_name AS last_name,
       d.name AS department, e.graduation_year,
       r.cgpa, r.grade_scale AS cgpa_scale,
       coalesce(a.backlog_count, 0) AS active_backlog_count
FROM current_enrollment e
JOIN college.students s USING (student_no)
LEFT JOIN college.programs p USING (program_id)
LEFT JOIN college.departments d USING (department_id)
LEFT JOIN latest_result r USING (student_no)
LEFT JOIN active a USING (student_no)
ORDER BY s.student_no;
