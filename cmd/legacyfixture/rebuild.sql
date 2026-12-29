CREATE TABLE IF NOT EXISTS college.departments (
    department_id int PRIMARY KEY,
    name text UNIQUE NOT NULL
);
CREATE TABLE IF NOT EXISTS college.programs (
    program_id int PRIMARY KEY,
    department_id int NOT NULL REFERENCES college.departments,
    name text UNIQUE NOT NULL
);
CREATE TABLE IF NOT EXISTS college.students (
    student_no text PRIMARY KEY,
    college_email text NOT NULL UNIQUE,
    given_name text NOT NULL,
    family_name text NOT NULL
);
CREATE TABLE IF NOT EXISTS college.enrollments (
    student_no text REFERENCES college.students,
    started_on date,
    ended_on date,
    program_id int REFERENCES college.programs,
    graduation_year int,
    PRIMARY KEY (student_no, started_on)
);
CREATE TABLE IF NOT EXISTS college.term_results (
    student_no text REFERENCES college.students,
    term_no int,
    cgpa numeric(4,2),
    grade_scale int,
    PRIMARY KEY (student_no, term_no)
);
CREATE TABLE IF NOT EXISTS college.backlogs (
    student_no text REFERENCES college.students,
    course_code text,
    cleared_on date,
    PRIMARY KEY (student_no, course_code)
);

TRUNCATE college.backlogs, college.term_results, college.enrollments,
         college.students, college.programs, college.departments;

INSERT INTO college.departments VALUES
    (1, 'Computer Science'), (2, 'Electronics'), (3, 'Mechanical Engineering'),
    (4, 'Information Technology'), (5, 'Civil Engineering'), (6, 'Electrical Engineering');
INSERT INTO college.programs
SELECT department_id, department_id, 'B.Tech. ' || name FROM college.departments;

-- The first 600 rows are supplied by the read-only Campus SIS snapshot.
INSERT INTO roster
SELECT 'UG' || (2023 + n % 4) || lpad(n::text, 4, '0'),
       'student' || n || '@campus.example.test',
       (ARRAY['Ananya','Kabir','Priya','Ishaan','Meera','Dev','Tara','Arjun','Isha','Vikram','Riya'])[1+n%11],
       (ARRAY['Patel','Singh','Rao','Das','Shah','Khan','Nair','Gupta','Bose','Jain'])[1+(n/11)%10],
       d.name, 2027 + n % 4,
       CASE WHEN n % 41 <> 0 THEN 5.50 + (n * 73 % 451) / 100.0 END,
       CASE WHEN n % 41 <> 0 THEN 10 END,
       CASE WHEN n % 7 = 0 THEN 1 + n % 3 ELSE 0 END
FROM generate_series(601, 5000) n
JOIN college.departments d ON d.department_id = 1 + n % 6;

INSERT INTO college.students
SELECT student_id, email, first_name, last_name FROM roster;

-- Include a prior program for transfers, with one open enrollment per student.
INSERT INTO college.enrollments
SELECT student_id, make_date(admitted, 8, 1), NULL, program_id, graduation_year
FROM roster LEFT JOIN college.departments d ON d.name = department
LEFT JOIN college.programs USING (department_id)
UNION ALL
SELECT student_id, make_date(admitted-1, 8, 1), make_date(admitted, 7, 31),
       1 + program_id % 6, graduation_year-1
FROM roster JOIN college.departments d ON d.name = department
JOIN college.programs USING (department_id)
WHERE right(student_id, 1) = '0';

INSERT INTO college.term_results
SELECT student_id, term,
       CASE WHEN term = 2 THEN cgpa ELSE 5 + (right(student_id,4)::int % 500)/100.0 END,
       CASE WHEN term = 2 THEN cgpa_scale ELSE 10 END
FROM roster CROSS JOIN generate_series(1, 2) term;

INSERT INTO college.backlogs
SELECT student_id, 'ENG-' || (100 + course), NULL::date
FROM roster CROSS JOIN LATERAL generate_series(1, active_backlog_count) course
UNION ALL
SELECT student_id, 'MATH-101', make_date(admitted+1, 6, 1)
FROM roster WHERE right(student_id, 1) IN ('0', '5');
