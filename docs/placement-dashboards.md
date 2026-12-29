# Placement dashboards

In Placement reports, customize the overview or create a blank dashboard. Add a panel, run its query and check the table preview before choosing a visualization. Save the panel to update the draft. Save the dashboard to persist the layout and queries. Share the saved link with reporting staff only after enabling sharing.

Admins need `reports.read` to view shared dashboards in their active organization. Authors also need `reports.query` to preview queries and manage their own dashboards. Publishing to other reporting staff requires `reports.share`. Dashboards start private. A stale save fails if another tab has already saved a newer version.

## Count placements

For a bar chart, choose department as the category and placements as the measure.

```sql
SELECT department, SUM(placed) AS placements
FROM analytics.placement_summary
GROUP BY department
ORDER BY placements DESC
```

The year selector filters cohorts by graduation year. Each workspace student counts once in their current year, including before signup. A year correction moves their full outcome history. Missing years are excluded from rates. A cohort with any breakdown below five eligible students returns only a cohort total with a null department. Cohorts below five are omitted. Missing results should never be interpreted as zero.

The source exposes cohort_id, cohort, department, graduation_year, placed, unplaced, unknown, excluded, offers, offered_students, acceptances and placement_rate. The rate is a percentage of placed, unplaced and unknown combined. Avoid averaging group percentages when group sizes differ.

## Compare opening activity

```sql
SELECT company, title, recipients, verified_applications
FROM analytics.openings
WHERE kind = 'internal'
ORDER BY recipients DESC
LIMIT 20
```

Each row represents a published opening with at least five recipients, across all years. Other fields are opening_id, kind (internal or external), employer_confirmed and self_reported. Keep self-reports separate from verified submissions.

## Query limits

Use one SELECT over one of the two sources. Specify named columns, arithmetic or aggregates such as SUM, COUNT(*), AVG, MIN and MAX. Give calculated fields unique aliases with AS. Use WHERE, GROUP BY, ORDER BY and LIMIT as needed. Joins, subqueries and writes are unavailable.

A dashboard holds up to 24 panels. Each query has an 8,192-byte input limit, a 10-second deadline and a maximum of 500 returned rows.
