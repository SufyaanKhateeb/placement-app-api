# Legacy organization ownership — PLA-46

Migration `20261223010000` is an expansion of the single-college schema. The designated legacy organization is `1`, slug `legacy`, initially named Placement Office. A database containing multiple institutions with unclear record boundaries must be separated or reconciled by the data owner before this migration. The migration assigns no institution by email, source domain or similarity of names.

## Ownership inventory

| Boundary | Relations and assets | Decision |
| --- | --- | --- |
| Global authentication | app_user, admin_user, oidc_identity, access_accounts, verified_user_emails, email_verifications, email_verification_challenges | Retain IDs, password and verification material, and external account links. The combination of account type and account ID identifies a principal. |
| Global permission catalog | access_permissions | Keep stable permission names. A catalog entry grants nothing on its own. |
| Membership | organization_memberships | Add one active membership per access_accounts row. The migration timestamp denotes enrollment in the workspace. An admin-mode user remains the same user principal. |
| Staff and grants | access_roles, access_role_permissions, access_assignments, access_bootstrap, access_legacy_approval_roles, access_audit, admin_memberships, admin_membership_roles, admin_invitations | Preserve historical bootstrap winner, audit actor, grant and invitation semantics. Scope all existing rows to 1. |
| Forms | user_verification_request, forms, form_versions, form_submissions, form_verifications | Preserve verification decisions, exact form revisions, submissions and approval grants. |
| Academic data | synced_student_records, student_sync_runs, audience_fields, saved_audiences | Scope all source IDs and filters to 1. Unknown academic attributes stay missing. Preserve source keys and last-seen timestamps. |
| Recruitment | job_opportunities, job_deliveries, job_applications, job_application_history | Preserve job IDs, authors, publisher snapshots, deliveries, receipt times, original submissions and later updates, including removed posts. |
| Inbox | notifications | Preserve recipient identity, target kind and ID, revision and read time. |
| Files and sources | Student connector URLs and tokens, scheduled pulls, remote company icons and links in text | No local applicant-file or object-store inventory exists at this baseline. Existing deployment-level student connectors belong only to workspace 1. Keep tokens out of reports. Remote resources and their URLs confer no workspace membership. |

The existing permissions are `forms.browse`, `forms.browse_restricted`, `submissions.own`, `forms.manage`, `submissions.review`, `roles.manage`, `admins.invite`, `admins.promote`, `jobs.publish`, `jobs.applicants.view` and `students.sync`. Retain the split between publishers and reviewers. Membership alone grants none of these capabilities. Legacy direct assignments, promoted-user roles and approval-linked roles remain authoritative.

## Rehearsal and cutover

1. Use a disposable copy at clean version `20261218100000`. Confirm a recoverable backup and the intended institution with the owner. Use the database owner connection. Keep other tenants disabled.
2. Run the read-only [audit](../cmd/migrate/ownership-audit.sql) before and after the migration with writes and scheduled imports paused. With psql configured for the rehearsal database, run `psql -X -v ON_ERROR_STOP=1 -f cmd/migrate/ownership-audit.sql`. Retain the counts with the migration record. Compare source IDs against the configured [connector inventory](student-sync.md).
3. Run the repository migration runner targeting this revision in the rehearsal checkout. The expansion uses one transaction and a ten-second lock acquisition timeout. PostgreSQL applies a constant default to existing records without rewriting every business row. Expect full scans for counts, validation and the new job key. Budget downtime using measurements on the copy.
4. Compare every row total and source count. The migration compares counts under lock before enforcing ownership constraints. Each original principal must have either a typed membership or a missing-account quarantine record. The following reports must match the preflight projections, treating absent groups as zero.

```sql
SELECT account_type, count(*) FROM organization_memberships
WHERE organization_id=1 AND revoked_at IS NULL GROUP BY account_type;
SELECT relation_name, reason, count(*) FROM organization_ownership_quarantine
WHERE organization_id=1 GROUP BY relation_name, reason;
```

5. The quarantine records unresolved references by table, key and reason. Missing access accounts receive no membership. Deleted actors and absent post creators remain unattributed. System audit events without an actor are expected. Unknown authors receive no self-service ownership. Investigate the original records with the data owner, record any verified repairs in an audited change, and preserve unresolved history. Never infer an author from a publisher or merge equal emails.
6. Compare representative grant history, approved form versions, application receipts and submitted answers with the backup. Require the isolation changes in PLA-47 before enabling any additional organization. The compatibility default and account-insert trigger intentionally apply only during the single-college transition.

## Recovery

A transaction failure rolls back the DDL and membership inserts. Check `schema_migrations` and catalog state before retrying. If the runner marked the version dirty, stop writers and establish whether PostgreSQL committed. Only after confirming a fully rolled-back transaction may an operator restore the previous migration marker with `go run ./cmd/migrate force 20261218100000` and retry. For a committed transaction with a missing success marker, reconcile it before repairing the marker. Never force through partial or uncertain state.

At clean version `20261223010000`, after exporting the quarantine findings, an authorized operator can use `go run ./cmd/migrate down-one` on the rehearsal database. This removes the new ownership metadata while keeping legacy rows. The rollback refuses multiple organizations, revoked memberships and missing membership coverage. After onboarding, use a scoped forward repair or a verified backup with a data recovery plan. Never restore unscoped application access to a shared database.
