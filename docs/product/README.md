# Placement App product plan

[Planning issue PLA-45](https://linear.app/placement-app/issue/PLA-45) · Proposed direction · December 2026

**Students should be able to find an opening, understand whether they qualify and leave with a receipt. Placement coordinators should be able to account for every step from distribution to a verified placement.**

Start with one college running a recruitment drive. A coordinator shares a role with eligible students, learns where applicants drop out, follows up before the deadline and records offers. A student can show their work, decide whether to apply and see what happened. A college can explain its placement numbers, including who was counted and which outcomes are still unknown.

## Where to start

| Reader | Decision | Document |
| --- | --- | --- |
| Product and design | Who needs what, and what does each screen lead to? | [People and journeys](journeys.md) |
| Engineering | Which records belong to whom, and how do we migrate them? | [Domain and architecture](architecture.md) |
| College administrators | Who can see, publish, review and export? | [Permissions and privacy](permissions.md) |
| Coordinators and analysts | What does each number mean? | [Events and metrics](analytics.md) |
| Delivery team | What should we build first and what can wait? | [Roadmap and Linear backlog](roadmap.md) |

## Starting point

The current app supports verified student delivery, announcements and job posts, reusable audiences, academic eligibility, application forms, notifications, applicant review and student application history. A coordinator can see delivery and application records. There is no authoritative placement rate until the college defines the cohort and records outcomes.

See the current [student flow](https://github.com/SufyaanKhateeb/placement-app-ui/blob/main/docs/homepage/student-flow.md), [coordinator flow](https://github.com/SufyaanKhateeb/placement-app-ui/blob/main/docs/homepage/placement-coordinator-flow.md), [student connector](../student-sync.md) and [API guide](../api-v1.md). Everything below the baseline in these product documents is a proposal.

## First pilot

Use a single college, a single graduating cohort and two openings, one with an in-app form and one with an external application. Have a coordinator publish both, reconcile the dashboard against the recipient and receipt lists, and explain the difference between a referral and a completed application. Ask students to find the deadline, explain their eligibility and locate their receipt without help.

Advance when the counts reconcile, the college can explain missing data, and a second isolated college cannot see the first college’s records. Observe how many students complete each task and how long reconciliation takes before setting improvement targets.

## Decisions to settle with the pilot college

- **Placement office** defines cohort membership, cut-off date, accepted offer evidence and treatment of internships, withdrawals and off-campus offers.
- **College data owner** approves event collection, access to identifiable records, retention, deletion and minimum reporting group size before tracking begins.
- **Product owner** decides whether public hiring is justified by employer demand, moderation capacity and college approval. Public posting, public profiles and resume processing each require separate opt-in.

The six phases describe a delivery order. They do not commit a release date, pricing model, hosting change or public launch.
