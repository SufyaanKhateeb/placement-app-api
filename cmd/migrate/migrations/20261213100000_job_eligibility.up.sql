ALTER TABLE job_opportunities
    ADD COLUMN academic_source TEXT NOT NULL DEFAULT '',
    ADD COLUMN minimum_cgpa DOUBLE PRECISION,
    ADD COLUMN grading_scale DOUBLE PRECISION,
    ADD COLUMN no_active_backlogs BOOLEAN NOT NULL DEFAULT false,
    ADD CHECK ((academic_source <> '') = (minimum_cgpa IS NOT NULL OR no_active_backlogs)),
    ADD CHECK ((minimum_cgpa IS NULL AND grading_scale IS NULL) OR
        (minimum_cgpa IS NOT NULL AND grading_scale IS NOT NULL AND grading_scale > 0
         AND grading_scale < 'Infinity' AND minimum_cgpa BETWEEN 0 AND grading_scale));
