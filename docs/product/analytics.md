# Events and placement metrics

[Product plan](README.md) · [Access and retention](permissions.md)

A coordinator should be able to answer three questions. Did the intended students see the opportunity? Where did they stop? How many distinct students have a confirmed placement?

## Event contract

Each event carries an event ID, schema version, organization, post and revision where applicable, pseudonymous actor, occurrence and receipt times in UTC, source and permitted surface. Application events also reference a scoped receipt or attempt. Derive organization and actor server-side. Reject unknown fields and invalid references. Record event provenance separately from verification status.

| Event | Record when | Counting rule |
| --- | --- | --- |
| `post_delivered` | Server commits a delivery | Once per recipient and post. A notification retry adds nothing. |
| `post_impression` | At least half the card is visible for one continuous second in a visible tab | Pilot threshold. One impression per card exposure. Count unique viewers separately. |
| `post_opened` | An authorized detail page successfully renders | Include deep links without assuming a preceding feed impression. |
| `active_view` | A visible, focused detail page sends a bounded interval | Pilot heartbeat every 15 seconds. Pause after 60 seconds idle, on blur or hide. Merge overlapping intervals across tabs and discard impossible durations. |
| `post_saved`, `post_unsaved` | Server confirms a bookmark change | Track current saves separately from cumulative activity. |
| `attachment_opened` | An authorized file response starts | Do not imply completion or reading. |
| `apply_clicked` | Student chooses Apply | Include internal or external method. Keep repeated attempts separate from unique students. |
| `application_started` | Internal form becomes ready for input | One per attempt. Exclude preview and staff activity. |
| `external_redirect` | Server issues a redirect to a configured employer destination | Measures referral only. Use an opaque destination ID. |
| `application_self_reported` | Student explicitly confirms an external submission | Report as self-reported. Allow correction and later verification. |
| `application_submitted` | Server accepts the first internal submission or confirms an employer receipt | Once per opening and student. Preserve source. Resolve earlier self-reports to the same application. |
| `application_updated` | A replacement submission is accepted | Count versions separately. Preserve original submission date. |
| `outcome_recorded` | Authorized actor records shortlist, interview, offer, acceptance, rejection, withdrawal or revocation | Record evidence, source and effective time. Only verified qualifying acceptances contribute to placement. |
| `outcome_corrected` | An authorized reviewer corrects a prior outcome | Reference the superseded record and reason. Recalculate affected periods. |

Treat the names as a proposed contract. Reuse committed deliveries and receipts as canonical facts. Do not manufacture historical views, clicks or application start times. Identify legacy confirmations without evidence as unknown or self-reported. Store analytics collection start and completeness per source.

Deduplicate retries by organization and event ID, plus business keys for receipt, delivery and outcome transitions. Keep invalid events out of aggregates and count rejections. Recompute affected daily partitions for late arrivals and corrections. Show the last refresh time and the organization's reporting time zone. Use half-open date ranges and explicit cut-offs.

## Metrics and denominators

For a specific opening, freeze the delivered audience and use activity through the selected cut-off. Deduplicate by person within the opening. Separate public discovery and referrals from the targeted cohort. Never require an observed click before counting a valid receipt.

| Measure | Definition |
| --- | --- |
| Delivery | Distinct committed recipients. Show the estimated audience separately. |
| Observed reach | Recipients with a measured impression or open divided by delivered recipients. Label as observed and show coverage. |
| Open rate | Recipients who opened the detail divided by delivered recipients. |
| Apply intent | Recipients who selected Apply divided by delivered recipients. |
| Internal completion | Distinct internal starters with a confirmed submission divided by observed internal starters. Show submissions without an observed start separately. |
| Confirmed application rate | Distinct recipients with a confirmed receipt divided by delivered recipients. Report self-reports alongside it. |
| External referrals | Unique students redirected to the employer. Completion remains unknown until evidence arrives. |
| Active time | Median of summed valid, merged intervals per observed visitor. Show sample size. Missing observation is unknown. |
| Placement rate | Distinct eligible cohort members with at least one qualifying verified acceptance effective at cut-off divided by the frozen eligible cohort. |
| Placement coverage | Members with an explicitly reviewed outcome, including verified unplaced status, divided by the same cohort. |
| Offers | Distinct valid offers. Show students offered, students placed and total offers separately. |

Use “Unavailable” for zero denominators, suppressed groups and periods with no instrumentation. Distinguish those reasons. A measured count of zero is valid. A change in a student’s department after publication must not rewrite historic cohort membership. A missing department belongs in Unknown. A missing graduating year must be resolved or counted in a visible exclusion report.

### Worked example

A college delivers one job to 120 students. There are 90 distinct observed viewers, 60 Apply clicks from 48 people, 40 observed starters and 32 confirmed first submissions, all from observed starters. Observed reach is 75%, apply intent is 40%, internal completion is 80% and confirmed application rate is 26.7%. Four answer updates leave the confirmed count at 32.

A separate external job records 22 referrals and nine student confirmations. Two confirmations later receive employer evidence. Show 22 referrals, two confirmed applications and seven outstanding self-reports. Never add all three counts together.

In a cohort of 100 eligible students, 25 accepted offers belong to 20 distinct students. Another 65 have a verified unplaced status and 15 are unknown. Placement is 20% and coverage is 85%. If the only acceptance for one student is revoked, recalculate placement as 19% and reassess their coverage status.

## Coordinator screens

- **Opening** shows delivery, reach, Apply actions, internal completion and external referrals in separate paths. Include daily trend lines and a table equivalent. Where stages are not nested, show independent counts rather than a misleading funnel.
- **Cohort** shows placed, verified unplaced, unknown and excluded counts. Filter by organization, graduating cohort, department, company, term and opening. Offer a bar chart for department comparisons and a trend by graduating year. Label partial and suppressed results.
- **Follow-up** shows only permitted fields for students who need assistance. Permit an authorized reviewer to distinguish “no confirmed application” from “did not apply.”
- **Export** offers CSV and XLSX. Include report time, time zone, filters, source coverage, numerator, denominator and metric version. Neutralize spreadsheet formulas, apply the same suppression as the UI, audit access and expire downloads. Generate large files asynchronously.
