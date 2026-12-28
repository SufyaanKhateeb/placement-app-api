# Placement platform branch review

Use `codex/placement-platform-review` in both repositories. The issue branches preserve the individual changes. The review branch includes the migrations and app wiring needed by features that span issues.

## Placement office

Open **Feed** in a staff session with `feed.staff.view`. Publish an update with a narrow audience, an attachment and a poll. Open the delivered post with an eligible student session and use a different student account to check the detail and attachment URLs are restricted. Open **Placement cohorts** to freeze a roster and record an outcome. Check **Placement reports** for the cohort, then record a correction and refresh the report. For an opening, compare internal receipts with employer submissions and self-reports. Use the reminder preview and check the recipients before confirming.

## Student

Open **Feed** to view delivered posts, save a post and use the same bookmark on another device. Open **Profile** to edit and preview Markdown, and **Resumes** to create a private version. Apply to an internal opening with a selected version, then verify the receipt and file in **My applications**. For an employer opening, visit the employer site, return to the post and record or correct a self-report.

Open **Preferences** to opt out of optional activity tracking and application reminders. Verify the application and receipt still load. Optional activity needs an approved workspace policy row ahead of collection. Schedule `cmd/migrate/purge-expired-report-data.sql` with the privileged operations connection to remove expired event details, temporary exports and reminder previews. Start with sample data in a separate environment.

## Pilot verification still pending

- Rehearse migrations and rollback with a representative database. Verify two colleges, overlapping user memberships, role changes, revoked sessions, scoped files and workspace switching. Check the runtime PostgreSQL role can enforce row policies in shared mode.
- Verify the cohort revocation fixture and measure the 10,000-applicant reminder fixture. Review small-group suppression, CSV/XLSX content and application metrics against the agreed examples.
- Configure and exercise the private PDF scanner before accepting PDF resumes. Verify moderation and feed payload limits with representative media.
- College and product owner approval, independent applicant data ownership, and infrastructure readiness are prerequisites to releasing public pages. The public launch decision is documented separately.
