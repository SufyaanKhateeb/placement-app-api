# Placement App API v1

All paths below are relative to `/api/v1`. Authenticated requests use the existing access and refresh cookies. The API resolves permissions for the current session on each protected request. Clients should send JSON on JSON write routes and include credentials on cross-origin requests from the configured frontend.

## Old and new API comparison

| Operation | Legacy contract | Canonical contract |
| --- | --- | --- |
| Password registration | `POST /register` → `202` pending verification | `POST /users` → `202` pending verification |
| Password sign-in | `POST /login` or `POST /login-admin` → `200` with JSON `null` and cookies, or `202` pending verification. Rejected credentials return `400`. | `POST /auth/sessions` with `{email,password,mode}`, where `mode` is `user` or `admin`. Returns empty `204` with cookies for completed sign-in or `202` for pending verification. Rejected credentials return `401 invalid_credentials`. |
| Read profile | `GET /user` → `200` profile | `GET /users/me` → `200` with the same profile, including `accountType`, `role`, `uType`, and permissions |
| Renew session | `POST /refresh` → `200` profile, with a new access cookie when renewing from the refresh cookie | `POST /auth/sessions/current/renewals` → same status, representation, and cookie rules |
| End session | `POST /logout` → `202` JSON `null` and clears cookies | `DELETE /auth/sessions/current` → empty `204` and clears cookies |
| Confirm email | `POST /auth/email-verification/confirm` with `{code}` → `200` with session cookies | `POST /auth/email-verifications/current/confirmations` → `201` with `Location: /api/v1/users/me` and cookies for account creation, or empty `204` with cookies for an existing account |
| Resend email code | `POST /auth/email-verification/resend` → `202` | `POST /auth/email-verifications/current/deliveries` → `202`. The pending response has `verificationRequired: true` and includes `deliveryWarning` if delivery failed. Legacy pending responses retain the `error` warning field. |
| Invitation-based registration | `POST /auth/admin-invitation/register` → `201` with cookies | Same route and response with `Location: /api/v1/users/me` |
| Create or read a role | `POST /admin/access/roles` → `201` with `{id}`. Roles are listed in `GET /admin/access`. | The create response also supplies `Location: /api/v1/admin/access/roles/{role}`. Follow with `GET /admin/access/roles/{role}` for the role representation. Both operations require Manage Roles. |
| Promote a user | `POST /admin/access/accounts/user/{id}/promote` with `{email}` → `204` | `PATCH /admin/access/accounts/user/{id}` with `{admin:true,email}` → `204`. Requires Promote Admins and confirms the current account email. |
| Create a form | `POST /admin/forms` with `{}` → `201` editor representation | Same route and body with `Location: /api/v1/admin/forms/{id}` |
| Open a draft from the published version | `POST /admin/forms/{id}/draft` with `{revision}` → `200` editor representation | `POST /admin/forms/{id}/drafts` → `201` with the editor representation and `Location: /api/v1/admin/forms/{id}/draft`. GET on that location returns `{revision,draft}`. Draft replacement remains `PUT /admin/forms/{id}/draft`. |
| Publish a draft | `POST /admin/forms/{id}/publish` with `{revision}` → `200` editor representation | `POST /admin/forms/{id}/versions` → `201` with the editor representation and `Location: /api/v1/admin/forms/{id}/versions/{version}`. GET on that location returns `{id,version,definition}` under Manage Forms. |
| Create a submission | `POST /forms/{id}/submission` with `{version,values}` → `201` receipt | `POST /forms/{id}/submissions` → `201` receipt and `Location: /api/v1/forms/{id}/submissions/mine` |
| Read or resubmit your submission | `GET /forms/{id}/submission` → `200` receipt or `null`. PUT with `{version,revision,values}` → `200` receipt. | `GET` and `PUT /forms/{id}/submissions/mine` keep those responses. The session identifies the owner. PUT requires a change request and the original version. |
| Decide a submission review | `PUT /admin/submissions/{id}/review` → `200` review | `PATCH /admin/submissions/{id}` takes the existing decision payload with its revision and returns `200`. Only submissions awaiting review can be decided. |

The caller must use the same authenticated context when following caller-scoped locations such as `/users/me` and `/forms/{id}/submissions/mine`.

## Other API operations

| Method and path | Access and response |
| --- | --- |
| `POST /register-admin` | `410`. Use an admin invitation or promotion. |
| `GET /auth/providers` | Public `200` with `{google}`. |
| `GET /auth/google`, `GET /auth/google/admin`, `GET /auth/google/invitation` | Browser entry points when Google is enabled, normally `302` to Google. The invitation flow requires the grant cookie. |
| `GET /auth/google/callback` | `303` to the UI, including browser error redirects. Register the exact existing Google redirect URI. |
| `GET` and `POST /auth/google/link`, `GET` and `POST /auth/google/admin/link` | Appropriate account session required. GET returns `200` link status. POST requires an allowed origin and password confirmation, then returns `200` with the provider URL. |
| `POST /auth/admin-invitation/open`, `GET /auth/admin-invitation`, `POST /auth/admin-invitation/accept` | Open exchanges the token for a grant cookie. Open and read return `200` with `{email,enrolled}`. The signed-in recipient accepts with `204`. |
| `GET /admin/access`, `GET /admin/access/accounts?q=…`, `GET /admin/access/accounts/{kind}/{id}/roles`, `GET /admin/access/audit?before=…` | Manage Roles. `200` catalog, matching accounts, account grants, or audit events. |
| `PUT /admin/access/roles/{role}` | Manage Roles. `200` with `{id}`. |
| `PUT` and `DELETE /admin/access/accounts/{kind}/{id}/roles/{role}`, `DELETE /admin/access/accounts/user/{id}/approvals/{submission}`, `PUT /admin/access/legacy-approval-roles/{key}` | Manage Roles. Empty `204` for completed changes. Last-manager, ownership, and approval rules apply. |
| `POST /admin/access/invitations` | Invite Admins. Empty `202` after successful delivery. |
| `GET /forms`, `GET /forms/{id}` | Browse Forms. `200` list or published definition. Restricted and follow-up form access is checked on read. |
| `GET /admin/forms`, `GET /admin/forms/{id}`, `GET /admin/forms/approval-roles` | Manage Forms. `200` list, editor representation, or eligible role choices. |
| `POST /admin/forms/preview` | Manage Forms. `200` with `{valid,errors}` for a valid preview request, including when the sample answers fail validation. |
| `GET /admin/submissions`, `GET /admin/submissions/{id}` | Review Submissions. `200` with `{items,nextBefore?}` or the review representation. The list accepts `q` (case-insensitive substring in form title, submitter name, or email), `status` (`submitted`, `changes_requested`, or `approved`), and the `before` cursor. Keep the same filters when requesting the next page. |
| `GET /admin/jobs?before=…`, `GET /admin/jobs/{id}`, `GET /admin/jobs/audience-roles` | Admin session with Publish Jobs (`jobs.publish`). Returns a page of drafts and publications, one admin job representation, or available roles. |
| `POST /admin/jobs`, `PUT /admin/jobs/{id}/draft` | Publish Jobs. Create or replace a draft. Create returns `201` with its admin `Location`. Replace also requires the current `revision` and returns `200`. |
| `POST /admin/jobs/audience-preview` | Publish Jobs. Accepts `{verifiedUsers,roleIds}` and returns the estimated unique `recipientCount` using the delivery rules. |
| `PUT /admin/jobs/{id}/publication` | Publish Jobs. Accepts `{revision,audience:{verifiedUsers,roleIds}}` and returns `200` with publication time, publisher, audience, and unique recipient count. Repeating the same publication returns the original receipt. |
| `GET /admin/jobs/application-forms` | Publish Jobs. Lists the latest published versions of job application forms. Preview a specific version at `/admin/jobs/application-forms/{formId}/{version}`. |
| `PUT /admin/jobs/{id}/application-details` | Publish Jobs. Updates notes and the attached form version in place. Pass the job's `applicationRevision` as `revision` with `applicationInstructions`, `applicationFormId`, and `applicationFormVersion`. Omit the form fields to detach the form. |
| `GET /jobs?before=…&q=…`, `GET /jobs/{id}` | User account. Only a placement-verified caller can see published jobs delivered to their account. The list returns `{items,nextBefore?}`. Optional `q` filters by job title or company, case-insensitively, before pagination. Both jobs lists order by descending ID and accept the previous page’s cursor. |
| `GET /jobs/{id}/company-icon`, `GET /admin/jobs/company-icon?domain=…` | A delivered, placement-verified user can load a job's source-domain favicon. An admin with Publish Jobs can preview an entered domain. These endpoints return PNG bytes or `404` if the source is absent, ambiguous, inaccessible or has no favicon. |
| `GET /jobs/application-updates?before=…` | Placement-verified user. Returns `{items,nextBefore?}` with `{id,title,company}` for delivered, open jobs whose current questions need an update from this applicant. Pagination is independent of the Jobs feed. |
| `GET /jobs/{id}/application` | Delivered, placement-verified user. Returns the attached form before applying, or the applicant's saved answers and receipt after applying. When `updatePending` is true, the view includes the current form, the original receipt, and answers carried forward for unchanged fields. |
| `PUT /jobs/{id}/application` | Delivered, placement-verified user. Submit `{formId,version,values}` for an attached form. Send an empty request for one-click Apply. Send `update:true` with the current form and answers to update an existing application while the job is open. A retry for the already saved current version returns the original receipt. Stale forms return `409 version_changed`. |
| `GET /admin/jobs/{id}/applicants/{applicantId}/answers` | View Job Applicants. Returns the applicant's submitted answers and their form version. The ID is the application row ID from the job's applicant list. |

### Job drafts and delivery

Drafts accept `kind: "post"` for a text post or `kind: "job"` for a job opportunity. Requests that omit `kind` default to a job opportunity. Both kinds support `description` and optional `location`. Job opportunities also accept `company`, `title`, `requirements`, `deadline` (an RFC 3339 timestamp), `contact`, `applicationInstructions`, and the optional pair `applicationFormId` and `applicationFormVersion`. Use optional `sourceDomain` for the employer's email domain when known. Supply only the domain, such as `example.com`. When present, it is normalized and returned in the admin draft and audience-scoped job responses. An in-progress draft may omit fields. Publishing requires a description for either kind and a company and title for job opportunities. A stale revision, an edit to a published draft, or a changed audience on a publication retry returns `409 job_changed`.

Create job application forms through the existing admin form builder with `POST /admin/forms` and `{"jobApplication":true}`. Job forms stay out of the student Forms directory and are answered through Jobs. Changing a form in Manage forms does not change the version attached to a job. Application answers stay associated with the submitted version.

Assign Publish Jobs through Roles and access, then sign in as an admin. Publication takes a snapshot of matching placement-verified users. An account qualifies through its placement verification flag or a form approval record. Direct user roles and active, approval-safe form grants narrow a role-only audience. Selecting all verified users includes anyone who qualifies, even when roles are also selected. The transaction records the publication, its audit event, and one in-app delivery per recipient. Eligibility is checked again when reading the feed or an individual post.

### In-app notifications

| Operation | Behavior |
| --- | --- |
| `GET /notifications?before=…` | Returns `{items,nextBefore?}` for the signed-in account, newest first. Each item has `id`, `kind`, `title`, `href`, `occurredAt`, and nullable `readAt`. Pass `nextBefore` as the next page's cursor. |
| `GET /notifications/unread` | Returns `{count}` for currently visible unread items across all pages. |
| `PATCH /notifications/{id}/read` | Marks a currently visible notification read and returns `204`. A repeat preserves the original read time. Missing or inaccessible notifications return `404`. |

Job publications notify students who receive the job. New or changed application questions notify eligible prior applicants who still need to update their answers. The inbox shows the latest pending update while the job is open. Form submissions and resubmissions notify accounts with Review Submissions. Approval and change requests notify the student who owns the submission and can access its form.

Events are recorded with the source action. Visibility and unread counts follow current access to the destination. Existing records receive notifications from new actions after the migration.

## Errors and migration

API errors include a stable `code`, a human-readable `error`, and `errors` when field-level messages are available.

```json
{
  "code": "invalid_answers",
  "error": "correct the highlighted answers",
  "errors": {"code": "This field is required."}
}
```

Client code should branch on the status and `code`. Typical pairs include `400 invalid_request`, `401 authentication_required`, `403 forbidden`, `404 not_found`, `405 method_not_allowed` with `Allow`, `409 conflict`, `410 gone`, `415 unsupported_media_type`, `422 invalid_answers`, and `429 rate_limited`. Revision and submission conflicts can return `draft_changed`, `already_submitted`, `version_changed`, or `submission_changed`. Expired verification returns `verification_expired`. Delivery can fail with `502` for an admin invitation, while an unconfigured mailer or unavailable API can return `503`.

Legacy routes remain available with their existing success statuses, payloads, and cookies. The JSON `code` field and creation headers are additive. Release the API before or together with the canonical UI. The Vercel release pins the UI commit and verifies signed-out JSON responses from both profile and renewal paths. An older UI can run against the new API, so a rollback to an older API must pair it with an older UI. Confirm external client use and retain legacy routes through the rollback window before choosing a removal date.

### Academic job requirements

Publishers can list configured connector IDs at `GET /admin/jobs/academic-sources`. For example, a job draft can include `{"academicSource":"registrar","minimumCgpa":7.5,"gradingScale":10,"noActiveBacklogs":true}`. Either rule can be used independently. Omit both for unrestricted applications. The minimum and scale must be supplied together. The cutoff is inclusive and proportional to the synced scale, so 3/4 meets 7.5/10. Zero active backlogs passes, including cleared backlogs.

Audience selection still controls delivery. Feed and detail return the rules and a private `eligibilityReason` when blocked. `acceptsApplications` describes the job's open period. Missing required values or a record last seen more than 168 hours ago block applications until refreshed. Form access, new applications and pending updates check the signed-in user's current record for the selected source and return `403 ineligible` with an explanation. Previously recorded applications remain valid.
