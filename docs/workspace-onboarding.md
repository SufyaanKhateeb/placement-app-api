# College onboarding

**Release gate remains closed.** This implementation has not been rehearsed against a restored environment. Installing the migration creates no new college. Keep PLACEMENT_ORGANIZATION_ONBOARDING unset. Enabling it allows membership writes. Disabling it later pauses invitation, acceptance and removal while preserving current members and switching.

## Ownership and rehearsal

The deployment operator owns backups, isolation, credentials, incident response and capacity. The college coordinator approves the initial role manager, handles member requests and confirms correct placement data. Record both names and escalation contacts in the change record. Stop if either is missing.

1. Pause writes, sync, workers and scheduled exports. Capture a consistent database snapshot, migration version, scoped object storage version and configuration references. Encrypt backups and restrict restore privileges to the operator. Record row counts from the ownership reconciliation and inspect quarantined rows.
2. Restore to a new isolated database and private storage prefix. Disable outbound delivery and external connectors. Verify counts, account identity and object ownership. Run migrations in order. Use a runtime role with no superuser, DDL, role-switching or row security bypass privileges. Grant onboarding script privileges only to the operator.
3. In the copy, choose an existing verified user. Run the operator script below with a rehearsal ticket reference. Confirm creation rolls back on missing or ambiguous identity or a repeated slug. The owner gains admin mode and role management only in the new college. Existing roles, sources and student records are never copied. Grant posting or applicant permissions separately through Roles and access.
4. Enable membership changes in the copy. Invite a verified user from Roles and access. Check Workspaces in the signed-in user session. Verify an unrelated account cannot discover or accept the offer, including with a forged organization header. Try withdrawal, expiry, double acceptance and inviter privilege loss. Check the recipient only gets the Member role. Switch colleges, refresh, go back, then sign out and in as another user. Check all lists, direct IDs, assets, exports, search, caches and admin actions using both identities. Test source and legacy invitation routes are blocked in the new college.
5. Assign another Role Manager before removing that role from the original owner. Remove a member. Confirm stale sessions lose workspace access immediately, old approvals stay revoked on rejoin, other memberships remain usable and past records still reconcile. Restore again, verify counts and measure data loss window and recovery time against agreed targets. Attach evidence, date and approvals to the change record before a live cutover.

## Operator command

Run from the API root with psql connected to the intended database using protected connection settings. Replace all example values.

```sh
psql -X -v slug=example-college -v name='Example College' \
  -v owner=owner@example.edu -v rehearsal=CHANGE-123 \
  -f cmd/migrate/onboard-organization.sql
```

During a planned write pause, repeat the approved steps with a fresh backup and the recorded rehearsal reference. Adding the first nonlegacy college ends automatic legacy enrollment. Confirm registration, role management and workspace access before enabling PLACEMENT_ORGANIZATION_ONBOARDING=enabled on all API instances. College members get in-app invitations by exact verified email. No email is sent. Acceptance rechecks the inviter's role. Invitations expire in seven days. The workspace limit is 1,000 pending addresses. Reissuing replaces the previous invitation. Withdraw by entering the address again.

## Failures and capacity

A failed operator transaction rolls back. Check the slug and scoped audit entry before retrying an interrupted connection. Never remove an organization to undo enrollment. On suspected cross-college exposure, the operator takes the affected service and workers offline, preserves logs and audit history, notifies impacted coordinators and closes the onboarding gate. Restore into an isolated copy, reconcile changes since the snapshot with both coordinators and verify isolation before switching traffic. Keep the failed instance isolated. Restoring a shared database affects every college.

Before adding a college record its expected student count, object and export budget, concurrent connections and peak request rate. Reserve capacity and configure storage alerts, statement timeouts and gateway limits before opening enrollment. Apart from invitations, this feature adds no hard tenant quotas. Pause the affected imports or exports first if limits are exceeded. Recheck queue lag and database latency before resuming.
