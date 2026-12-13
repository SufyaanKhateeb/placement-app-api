# Organization student data connector

An organization publishes normalized records from its own data store. The app pulls an HTTPS endpoint that returns HTTP 200 with a JSON snapshot. The adapter can be implemented in any language and can read any upstream store. The app sends an optional bearer token and rejects redirects. A deployment can configure multiple independent source feeds.

## Snapshot version 1

The response is an object with `"version": 1` and a non-null `records` array. An empty array is valid. The complete response is limited to 4 MiB and 10,000 records per source. The connector has 10 seconds to respond, including reading the body.

| Field | Meaning |
| --- | --- |
| `studentId` | Required stable, case-sensitive organization identifier. Use at most 128 UTF-8 bytes with no surrounding whitespace, tabs, line breaks, or NUL. Keep it stable when names or email addresses change. |
| `email` | Placement App account email. Required on the first match. Trimmed and compared case-insensitively against current account addresses. Use `null` or omit it to reuse an established source link. |
| `cgpa` | Object with numeric `value` and `scale`. The scale is the maximum grade, greater than zero. The value must be between zero and the scale, inclusive. Use `null` or omit the whole object when unknown. |
| `activeBacklogCount` | Integer from zero through 2,147,483,647. Zero means clear and any positive number means active. Use `null` or omit it when unknown. |
| `department` | Optional department name, up to 128 UTF-8 bytes. The Engineering starter checks for an exact case-insensitive match with Engineering. |
| `currentYear`, `graduationYear` | Optional four-digit calendar years. Supply the current academic calendar year on each sync. |
| `yearOfStudy`, `programYears` | Optional one-based year in the program and program length in years (1–100). |
| `custom` | Optional object containing up to 50 publisher-filterable attributes. Use ASCII letters, digits and underscores in keys, starting with a letter (64 characters maximum). Values may be text (256 UTF-8 bytes maximum), numbers, booleans or null. |

See the [version 1 fixture](../examples/student-sync/students-v1.json) and [sample HTTP adapter](../examples/student-sync/main.go). Run the sample with `go run ./examples/student-sync`. Its synthetic records can be matched by creating local app accounts with the corresponding verified fixture addresses.

## Saved audiences

Admins with `jobs.publish` can browse user names, emails and placement verification, and filter by profile and student attributes. Only provide `custom` values authorized for those admins. For example, a connector can send the following record.

```json
{"studentId":"S1","email":"student@example.org","department":"Engineering","yearOfStudy":4,"programYears":4,"custom":{"campus":"North","honours":true}}
```

The final-year condition compares calendar years when both exist, otherwise it compares year of study with program length. With neither pair it is missing. Omitted fields, nulls, blank text and zero year values count as missing. Custom keys remain available after values clear. Changing a key's type creates a separate filter field, so an existing filter never silently changes type.

A whole rule must match one record. Include a source condition for source-specific grading scales or datasets. Users without records can still match profile or missing-value conditions. Preview counts distinct users before placement verification. Publication unions selected audiences and roles, requires placement verification and records the evaluated filters and deliveries. Job application eligibility remains independent.

## Matching and updates

An initial email must identify exactly one existing Placement App user with a verified address. Password email verification and verified Google sign-in are supported. Names, app verification status, and admin accounts do not participate. Sync rejects duplicate source student IDs, ambiguous matches, and links that disagree with an existing source ID or account. Correct the feed and run it again. If both new rows resolve to the same account in one snapshot, both are rejected.

Accepted rows write to `synced_student_records`, keyed by source and organization student ID. Each user can have one record per source. The app records the CGPA scale, nullable backlog count, and `last_seen_at` for future eligibility checks. A repeat of identical academic values counts as unchanged and refreshes `last_seen_at`. Missing academic values on an accepted row clear the corresponding synced values. A rejected or absent row retains its previous data and freshness timestamp. Sources are independent, so consumers that use academic data must choose the applicable source explicitly.

Accepted rows and the run result commit together. Invalid, ambiguous, and unmatched rows are counted and reported by their one-based position in the submitted snapshot. The latest result lists up to 100 rejection details. Source read errors or invalid snapshots produce a failed run. A lost database connection may prevent recording a result, and its uncommitted writes roll back.

## Deployment configuration

Set the following environment variables on the API. Keep the source ID unchanged across endpoint or credential changes.

```text
STUDENT_SYNC_SOURCES=[{"id":"registrar","url":"https://data.example.edu/students","token":"<connector-secret>","intervalMinutes":60}]
STUDENT_SYNC_SCHEDULER_TOKEN=<independent-random-secret-of-at-least-32-characters>
```

The connector token is optional. An omitted or zero interval enables manual runs only. For the sample adapter, use `http://127.0.0.1:8095/students` on the same machine as the API. The scheduler token is required when an interval is configured.

The Vercel API is request-based. Configure a recurring HTTP job on the organization's scheduler for each scheduled source. Set its recurrence to the desired interval or shorter and use the same interval in `STUDENT_SYNC_SOURCES`. For example, poll the source above every five minutes. The API enforces the 60-minute interval.

```sh
curl --fail --request POST \
  --header "Authorization: Bearer $STUDENT_SYNC_SCHEDULER_TOKEN" \
  "$PLACEMENT_API_ORIGIN/api/v1/internal/student-sync/registrar"
```

The first tick runs immediately. Later ticks are due when the configured interval has elapsed since the most recent manual or scheduled attempt started. A tick returns HTTP 204 if the interval has not elapsed, scheduling is disabled, or another run holds the source lock. A successful or partial scheduled run returns HTTP 200 with counts. A failed run returns a 5xx with the recorded result when available. A PostgreSQL transaction lock covers the complete run so manual and scheduled requests cannot overlap for the same source across API instances.

A Super Admin can open **Student data sync** in the admin navigation to trigger a source immediately and check its latest run and counts. Manual requests can run before the next scheduled attempt is due.
