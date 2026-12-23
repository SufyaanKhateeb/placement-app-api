# Permissions and privacy

[Product plan](README.md) · [Architecture](architecture.md)

## Effective access

An account may act as a student in one college and a coordinator in another. Evaluate every operation against the active organization, session mode, grants and target record. Deny by default. Hiding an action in the UI is only a convenience. Recheck access in the API and before serving an exported file.

| Capability | Allowed viewer or actor | Limits |
| --- | --- | --- |
| Read an eligible feed item | Authorized recipient | Recheck current access, verification and deletion. A guessed URL or bookmark grants nothing. |
| Read the common staff feed | Proposed staff feed reader | Published posts in the active organization only. Exclude drafts, student answers and contact lists. |
| Publish or manage posts | Admin with existing `jobs.publish` | Scope to own organization. A regular user may delete only their own posts. Unknown legacy owners remain admin-managed. |
| Review applicants and answers | Admin with existing `jobs.applicants.view` | Access is opening-specific within the organization. Publishing alone never grants access. |
| Manage forms or review submissions | Existing `forms.manage` or `submissions.review` respectively | Standalone reviews and job application answers retain separate checks. |
| Manage roles or sync records | Existing `roles.manage` or `students.sync` respectively | Preserve legacy grant semantics during migration, then limit them to the chosen organization. |
| Read or edit a profile | Owner edits. Other viewers follow published visibility. | Default private. Preview organization and public projections. Never expose sync data or a private resume through a profile. |
| See institutional records | Approved student support staff and the student where appropriate | Source-scoped data. Show only fields required for the task. No cross-college lookup by email. |
| Review aggregate reports | Proposed analytics reader | Apply cohort filters and small-group safeguards. Exclude raw events and student identifiers. |
| Review student participation | Proposed student follow-up grant | Explicit purpose, audit and limited fields. No activity-based student ranking. |
| Record or correct placements | Proposed outcome verifier | Require evidence and an attributable correction history. |
| Export data | Proposed export grant plus relevant read grants | Enforce the same filters and field restrictions at creation and download. A separate decision is required for named exports. |
| Publish publicly | Proposed public publisher plus publishing rights | Verified organization, explicit confirmation, reporting and removal controls. |
| Apply to an opening | Authenticated person meeting that opening’s policy | A public reader, employer or organization member gains no automatic access to other applications. |

## Privacy defaults to approve before rollout

- Give students a plain-language explanation of measured actions, audience, purpose and retention. Keep optional engagement collection off until approved. Respect opt-out and continue to provide application receipts.
- Never put names, emails, resume text, answers, grades, URL query strings or free-form search terms into analytics payloads. Use organization-specific pseudonymous IDs. Keep the mapping separately restricted.
- Collect active time as capped intervals. Skip keystrokes, replay, cross-site tracking and tracking after leaving for an employer. Inactivity is weak evidence and must never determine eligibility.
- Proposed pilot defaults for review are 30 days of raw optional events, 12 months of aggregates and 24 hours for export downloads. The college must separately define receipt, outcome, audit and resume retention. Expiry must cover generated files and derived copies.
- Suppress reporting groups below an approved minimum, initially proposed as five. Prevent reconstruction from totals, adjacent filters and exports. Use a separately authorized workflow for supporting individual students.
- Sanitize README and post Markdown, block executable content and remote tracking embeds, and serve attachments through access-checked URLs. Preview and published rendering must use the same rules.

## Scenarios every affected feature must cover

1. Switch colleges while a report or search is in flight. No previous results appear in the new workspace.
2. Remove a reviewer’s grant while they have a detail link. A fresh read and any outstanding download deny access.
3. Publish to overlapping audiences. The recipient receives one delivery. A non-recipient cannot open a restricted attachment.
4. Change a profile to private or withdraw a public job. Old public links and previews cease exposing the record.
5. Decline optional tracking. The student can still apply and retrieve their receipt. The report shows incomplete measurement coverage.
