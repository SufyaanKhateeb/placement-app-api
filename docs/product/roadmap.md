# Delivery roadmap

[Product plan](README.md) · [Planning issue PLA-45](https://linear.app/placement-app/issue/PLA-45)

## First decision

Start with an ownership inventory. Determine which institution owns every existing record, how to handle unknown owners and which actions need a workspace context. Keep current sign-in, application and publishing flows usable during migration. The first deliverable is a reconciled migration plan, before switching any production traffic.

## Delivery order

The order reflects product priority. After tenant isolation, the event contract, feed and profile work can proceed independently. Capture the first pilot events on existing job cards. Outcome recording can begin while dashboards are being designed. Public work remains conditional.

### 1. [Organization workspaces and isolation](https://linear.app/placement-app/project/organization-workspaces-and-isolation-3f3991e70052)

Give each college its own members, grants and records while preserving existing placements and access. See [design notes](architecture.md).

- [PLA-46](https://linear.app/placement-app/issue/PLA-46) — Map legacy records to an organization and reconcile ownership
- [PLA-47](https://linear.app/placement-app/issue/PLA-47) — Enforce workspace isolation across reads and writes (after [PLA-46](https://linear.app/placement-app/issue/PLA-46))
- [PLA-48](https://linear.app/placement-app/issue/PLA-48) — Onboard a second college and support workspace switching (after [PLA-47](https://linear.app/placement-app/issue/PLA-47))

**Exit criteria**

A second college can onboard without any cross-college data exposure. A migration rehearsal reconciles all legacy records.

### 2. [Opportunity engagement measurement](https://linear.app/placement-app/project/opportunity-engagement-measurement-517a4d184259)

Measure the journey from delivery through an internal receipt or an external referral with clear provenance. See [design notes](analytics.md).

- [PLA-49](https://linear.app/placement-app/issue/PLA-49) — Define the event contract and privacy controls (after [PLA-47](https://linear.app/placement-app/issue/PLA-47))
- [PLA-50](https://linear.app/placement-app/issue/PLA-50) — Measure feed visibility, active reading and Apply actions (after [PLA-49](https://linear.app/placement-app/issue/PLA-49))
- [PLA-51](https://linear.app/placement-app/issue/PLA-51) — Separate receipts, external referrals and student confirmations (after [PLA-49](https://linear.app/placement-app/issue/PLA-49))

**Exit criteria**

Replayed events, missing tracking and external clicks produce explainable counts. Optional collection stays off until approved.

### 3. [Student and coordinator feeds](https://linear.app/placement-app/project/student-and-coordinator-feeds-5f5c772de4d8)

Deliver rich posts to eligible students and give authorized coordinators a shared view of published content. See [design notes](journeys.md).

- [PLA-52](https://linear.app/placement-app/issue/PLA-52) — Build a shared chronological feed with role-aware visibility (after [PLA-47](https://linear.app/placement-app/issue/PLA-47))
- [PLA-53](https://linear.app/placement-app/issue/PLA-53) — Integrate rich posts, accessible media and private attachments into feeds (after [PLA-52](https://linear.app/placement-app/issue/PLA-52))
- [PLA-54](https://linear.app/placement-app/issue/PLA-54) — Support saving posts, reactions and safe discussion across audiences (after [PLA-52](https://linear.app/placement-app/issue/PLA-52))

**Exit criteria**

One publication reaches overlapping audiences once. Staff see only their own organization. Attachments respect post visibility.

### 4. [Student profiles and career settings](https://linear.app/placement-app/project/student-profiles-and-career-settings-6681767f2e37)

Give students control of a Markdown profile, career preferences and private resume versions. See [design notes](permissions.md).

- [PLA-55](https://linear.app/placement-app/issue/PLA-55) — Build a Markdown profile editor with visibility previews (after [PLA-47](https://linear.app/placement-app/issue/PLA-47))
- [PLA-56](https://linear.app/placement-app/issue/PLA-56) — Organize account, privacy and career preferences (after [PLA-47](https://linear.app/placement-app/issue/PLA-47))
- [PLA-57](https://linear.app/placement-app/issue/PLA-57) — Manage private resume versions and submission access (after [PLA-47](https://linear.app/placement-app/issue/PLA-47))

**Exit criteria**

A student can preview each visibility mode and change it without revealing private records or altering prior applications.

### 5. [Placement outcomes and reporting](https://linear.app/placement-app/project/placement-outcomes-and-reporting-7ab25a056207)

Help coordinators reconcile applications, offers and verified student placements with charts and filtered exports. See [design notes](analytics.md).

- [PLA-58](https://linear.app/placement-app/issue/PLA-58) — Freeze placement cohorts and record verified outcomes (after [PLA-47](https://linear.app/placement-app/issue/PLA-47))
- [PLA-59](https://linear.app/placement-app/issue/PLA-59) — Build opening funnels and cohort dashboards (after [PLA-50](https://linear.app/placement-app/issue/PLA-50), [PLA-51](https://linear.app/placement-app/issue/PLA-51), [PLA-58](https://linear.app/placement-app/issue/PLA-58))
- [PLA-60](https://linear.app/placement-app/issue/PLA-60) — Export filtered metrics and support authorized follow-up (after [PLA-59](https://linear.app/placement-app/issue/PLA-59))

**Exit criteria**

A pilot college can reproduce every displayed rate and export against the same cohort and evidence.

### 6. [Public jobs and job seeker experience](https://linear.app/placement-app/project/public-jobs-and-job-seeker-experience-b40a3eeccabb)

Explore public opportunities, employer publishing and resume guidance after the college pilot. See [design notes](architecture.md).

- [PLA-61](https://linear.app/placement-app/issue/PLA-61) — Validate employer publishing and public launch controls (after [PLA-48](https://linear.app/placement-app/issue/PLA-48), [PLA-59](https://linear.app/placement-app/issue/PLA-59))
- [PLA-62](https://linear.app/placement-app/issue/PLA-62) — Publish shareable public jobs with independent application rules (after [PLA-61](https://linear.app/placement-app/issue/PLA-61), [PLA-52](https://linear.app/placement-app/issue/PLA-52), [PLA-51](https://linear.app/placement-app/issue/PLA-51))
- [PLA-63](https://linear.app/placement-app/issue/PLA-63) — Pilot a public seeker feed and resume review before applying (after [PLA-62](https://linear.app/placement-app/issue/PLA-62), [PLA-56](https://linear.app/placement-app/issue/PLA-56), [PLA-57](https://linear.app/placement-app/issue/PLA-57))

**Exit criteria**

Keep public access disabled until isolation, employer verification, removal, privacy and support gates are approved.

## Existing backlog

Build on PLA-25 and the delivered composer, audience and application workflows. Keep the following issues in their original project. The feed integration work connects these features to the new surfaces.

| Existing work | Coordination |
| --- | --- |
| [PLA-36](https://linear.app/placement-app/issue/PLA-36) and [PLA-37](https://linear.app/placement-app/issue/PLA-37) | Rich text and media authoring feed the shared renderer. |
| [PLA-38](https://linear.app/placement-app/issue/PLA-38), [PLA-39](https://linear.app/placement-app/issue/PLA-39) and [PLA-40](https://linear.app/placement-app/issue/PLA-40) | Coordinate conversation access, polls, scheduled publishing and revision history. |
| [PLA-7](https://linear.app/placement-app/issue/PLA-7) and [PLA-11](https://linear.app/placement-app/issue/PLA-11) | Align organization sign-in and file handling with workspace boundaries. |
| [PLA-30](https://linear.app/placement-app/issue/PLA-30) | Email-to-draft import remains independent. Keep explicit human review before publishing. |

## Release decisions

Each issue stays in the backlog until selected for implementation. Use a separate issue branch and chat for each. Record actual verification results when implementation is authorized. The product plan does not authorize a deployment, tracking rollout, production migration or external communication.
