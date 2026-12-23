# Domain and architecture

[Product plan](README.md) · [Permission matrix](permissions.md) · [Analytics](analytics.md)

## Recommended boundary

Keep the React workspace, versioned Go API and PostgreSQL deployment. Add explicit organization ownership before enrolling another college. Keep shared identity separate from institutional records. Use background work for media processing, large deliveries and report generation only when needed.

| Record | Ownership and invariant |
| --- | --- |
| Identity, Profile, ResumeVersion | One person may have several memberships. Identity owns their public projection and private career files. A resume version referenced by an application is immutable. |
| Organization, Membership, RoleGrant | An active membership connects one identity to one organization. Roles and permissions resolve within that organization. Retain the original principal type and ID when migrating legacy users and admins. |
| StudentRecord, Source, Cohort | An institution owns each source. Match student keys within a source and organization. Freeze dated cohorts with explicit inclusions and exclusions. |
| Post, Revision, Media | A post belongs to one organization and has an author. Keep publisher and revision history distinct. A published revision references approved media. |
| Opening, ApplicationPolicy | Optional job details extend a post. The policy sets who can apply, internal form version or external destination, deadline and eligibility rules. |
| Audience, Delivery | A rule can change. A delivery preserves the publication-time recipient, rule snapshot and time. Deduplicate by organization, post and recipient. |
| Application, Submission | One receipt per opening and applicant. Keep subsequent submissions with their exact form and resume versions. Independent seekers can apply without acquiring a college membership. |
| Outcome, Evidence | Record status, source, verifier, effective time, corrections and supporting evidence. Scope every record to the hiring organization or college responsible for verifying it. |
| EngagementEvent, Aggregate, Export | Scope event and report data by organization and post. Rebuild summaries from retained facts. Store export creator, filters, expiry and access log. |

### Three separate decisions

1. **Visibility** determines who may read a post. Restricted, organization-wide and public are distinct. Default to restricted. The Public choice in the composer changes discoverability.
2. **Delivery** determines whose feed and notifications receive it. Save the resolved audience at publication. Public visibility never means fan-out to every platform account.
3. **Eligibility** determines whether a person may apply now. Recheck the current deadline, form version and applicable verification and academic rules at submission. Explain blocked or unknown eligibility without revealing another person's records.

Example — A college publishes a public career fair, delivers it to graduating engineers and reserves interview registration for verified members. An outsider can read the announcement without gaining form access. A newly eligible member may register if visibility and policy allow, even if they missed the notification.

## Adoption sequence

1. Inventory organization-owned tables, routes, media, notifications, scheduled work and caches. Start with [existing API routes](../api-v1.md), [job publication](../../service/jobs/store.go), [application queries](../../service/jobs/applications.go) and [role resolution](../../service/access/access.go).
2. Create a designated legacy organization and map existing memberships and grants explicitly. Backfill in restartable batches. Reconcile per-table counts, memberships, receipts, form versions and audit links. Quarantine ambiguous identities. Never merge accounts solely by email.
3. Add scoped uniqueness and composite foreign keys wherever organization ownership must agree. Validate constraints before making ownership mandatory. Resolve context from a verified session and active membership. A client-supplied organization ID is a selector only.
4. Scope every list, detail, count, search, file, notification, export and background task. Include organization, identity and effective role in cache keys. Clear stale requests on switches. Consider PostgreSQL row policies as a second layer after checking runtime roles and connection pooling. Use transaction-local context.
5. Compare legacy reads with scoped reads in the first college. Rehearse revocation, rollback and recovery using two isolated fixtures. Before onboarding another tenant, eliminate unscoped reads. After onboarding, rollback must retain tenant filtering or disable affected operations.
6. Retain existing job URLs and IDs. Extend the current job and announcement storage incrementally. Introduce a common post representation before adding media to avoid copying content into a second feed database.

## Read and write paths

- **Publish** commits a revision, its audience snapshot and durable delivery intent together. Use idempotent delivery and notification keys. Direct publication failure leaves no draft. Distinguish queued distribution from completed delivery.
- **Feed** uses a stable descending publication time and ID cursor. Student reads combine authorized deliveries and opt-in public subscriptions without duplicates. The staff feed uses a distinct organization-level permission. Recheck access on detail, saved items and media downloads. Deletion hides the post and revokes its attachments.
- **Media** uses private object storage, bounded uploads, type and size checks, scanning, accessible alternatives and expiring read links. A public derivative requires explicit publication. Media failure must leave an editable draft.
- **Applicant review** keeps the existing 50-row cursor, name/email filtering and single-application answers endpoint. Keep applicant answers, resumes and long content out of list responses. Direct answer navigation should require only one authorized detail lookup.
- **Analytics** records authoritative transitions with the corresponding write. Collect optional browser activity separately, deduplicate it and aggregate outside the request path. Tracking failures must never prevent applying.
- **Public jobs** use a separate, allowlisted read model and stable share URLs. Remove expired or withdrawn opportunities from discovery and invalidate cached previews. Keep the public page free of private audience rules and records.

## Cloud readiness gate

Before a second customer goes live, demonstrate independent onboarding, tenant-aware logging without answer content, storage quotas, failed-job recovery, backup restoration, incident ownership and data removal. Measure a 10,000-applicant opening with realistic media and concurrent dashboard reads. Record query plans, payload sizes and p95 latency before choosing optimization targets. No hosting migration is implied.
