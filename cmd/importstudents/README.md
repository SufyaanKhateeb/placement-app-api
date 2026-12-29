# Reconcile the PLA-64 development roster

Run after migration 20261229120000. The command reads the PLA-64 query
from `college_legacy_test` on the pinned development branch and checks
workspace 1 in `placement_dev`. Pass `-env /path/to/api/.env.local` from
a separate worktree.

```sh
go run ./cmd/importstudents
go run ./cmd/importstudents -apply <digest-from-preview>
```

The first preview expects 600 Campus SIS matches, 4,400 new students and
768 outcome entries. The command checks the source digest again under a
transaction and refuses a different baseline. Repeating the same import
finds 5,000 existing mappings and skips writes. This is a one-time fixture
import. It does not refresh academic data on later runs.

Use `(organization_id, workspace_students.id)` for student identity.
`student_source_keys` maps the Legacy College student numbers, including
the 600 aliases for existing Campus SIS records. Join academics by
`(organization_id, workspace_student_id)` to retain the original source,
extra fields and freshness timestamp. A claim changes the account link
without changing the student's ID, academic data or account profile.

A verified email can claim one unambiguous record per active membership.
Conflicts remain in `held_student_claims` with a `student.claim_held`
audit event. A retry cannot override a hold. Reporting on unclaimed
students is tracked in PLA-66.
