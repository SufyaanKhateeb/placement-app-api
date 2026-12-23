# People and journeys

[Product plan](README.md) · [Access rules](permissions.md)

## Student

“I want to see opportunities I can act on and know whether my application went through.”

1. Open **Home** for pending updates and deadlines. Open **Feed** for recent posts addressed to you. The first release offers Latest, Jobs and Saved. A job card shows employer, role, location, deadline with time zone, compensation when supplied and application method. Announcements have no Apply action.
2. Open a card to see requirements, attachments and why you received it. If an academic rule cannot be checked, show which data needs correction and a placement office contact. Allow saved posts to expire gracefully.
3. Choose **Apply**. For an internal form, confirm the resume version if required, answer the questions and submit. Show a dated receipt and a link to **My Applications**. A retry returns the same receipt. If questions change, preserve the original answers and show the pending update.
4. For an external job, **Continue to employer** identifies the destination. On return, ask whether the student completed the application. Offer **Applied**, **Still working on it** and **Dismiss**. Label student confirmation as self-reported until independently confirmed.
5. From **My Applications → Application history**, see the receipt, subsequent versions and published outcome changes. An expired or removed job cannot accept new applications. Keep previously submitted history accessible under the applicable retention policy.

### Profile and settings

**Profile → Edit README** accepts pasted Markdown or a README.md upload with a size limit and preview. Include an introduction, projects, skills, links and optional pinned work. Preview the profile as a visitor or a college member before saving. An empty README can be skipped. Preserve the saved version when an edit fails.

**Settings** groups account security, organization memberships, notifications, accessibility, profile visibility, career preferences and resume management. A student can remove a resume from future choices without changing an existing submission. Profile visibility defaults to private. The audience preview must show precisely which fields will be visible. A public profile never inherits student IDs, grades, applications or resumes.

## Placement coordinator

“I need to know who received the opening, who applied and what still needs follow-up.”

1. Choose the college and term. Home shows confirmed placements, cohort coverage, approaching deadlines and applications needing attention. Each metric opens its filtered report. Missing evidence is shown as unknown.
2. **Manage posts → New post** starts locally. Write an announcement or add job details, accessible media, an application method and a deadline. Choose visibility, delivery audience and eligibility separately. Saving is explicit. Preview the actual card, estimated unique recipients and missing-data warnings before publishing.
3. **Feed** shows colleagues’ published posts within the active college for authorized staff. Each card links to delivery details, applicants or analytics according to access. Keep drafts in Manage posts. Provide a student preview using a simulated audience without impersonating a student.
4. **Manage posts → Applicants → Answers** supports server-side name or email search and cursor pagination. Returning from a single submission restores the query and selected row. Reviewers can inspect answers without gaining publishing privileges.
5. **Insights → Opening** compares reach, engagement, receipts and external referrals. Select a drop-off group, preview eligible recipients and send an approved reminder only after explicit confirmation. Exclude completed, withdrawn and opted-out students. Never infer disinterest from an absent tracking signal.
6. **Placement → Offers** records verified outcomes and corrections. **Reports → Cohort** compares unique students placed with accepted offers and exports the exact filtered figures. See [metric definitions](analytics.md).

## Organization administrator

“I need to onboard staff and students without granting another college access.”

Create or join a workspace, confirm its identity, configure sources and invite members. Assign scoped duties, preview effective access, and audit grants. Switching organizations clears cached data, unfinished selections and visible counts. A revoked membership returns the person to a workspace chooser. Their other memberships and personal profile survive.

## Independent job seeker and employer — later expansion

A visitor opens a public job link without an account. The page shows who posted it, whether outsiders may apply, the deadline and a reporting action. Sign-in returns to the same job. A college-only application explains the restriction before requesting a resume. An eligible seeker selects a resume, compares evidence-backed suggestions and approves changes before submitting. No automatic submission.

A verified employer publishes through its own workspace. An employer sees applications explicitly submitted to its opening. A college sharing a public employer link does not grant access to its student directory. An independent seeker can follow an employer and opt out of recommendations.

## Navigation contract

| Workspace | Primary destinations | Example path |
| --- | --- | --- |
| Student | Home, Feed, Jobs, Saved, My Applications, Profile, Settings | Jobs → Opportunity → Application |
| Coordinator | Home, Feed, Manage posts, Audiences, Forms, Submissions, Placement, Insights | Manage posts → Post → Applicants → Answers |
| Organization owner | Members, Roles and access, Data sources, Audit | Settings → Data sources → Sync history |
| Visitor | Public jobs, public profiles, sign-in | Public job → Sign in → Apply |

Show linked parent paths on desktop and mobile, including direct loads. Omit inaccessible editor links for reviewers. Command–K lists authorized destinations. Keep focus visible, respect reduced motion, and provide text alternatives for attachments, status charts and video.
