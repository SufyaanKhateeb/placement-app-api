# Legacy college fixture (PLA-64)

The Neon development branch in project `dry-darkness-68328250` hosts
`college_legacy_test` alongside `placement_dev`. The command uses the API's
pinned direct development connection and changes only the database name
for the fixture. It never runs app migrations or imports students.

From the API root, run the read-only check or rebuild and check atomically.
In another worktree append `-env /path/to/api/.env.local` to either command.

```sh
go run ./cmd/legacyfixture
go run ./cmd/legacyfixture -rebuild
```

The rebuild replaces all rows in the six fixture tables. It reads only
organization 1's 600 Campus SIS students with synthetic college emails in
a read-only transaction. Their IDs, emails, names, departments, graduation
years, grades, scales and active backlog counts must match exactly. The
remaining 4,400 students are deterministic. No snapshot is stored on disk.

Run [students.sql](students.sql) against `college_legacy_test` for one row per
open enrollment, with the latest term's grade and only uncleared backlogs.
The baseline has 5,000 distinct IDs and case-insensitive emails, 499 prior
enrollments, 10,000 results and 1,000 cleared backlogs. A missing latest
grade stays null even if the earlier grade exists.

For a temporary correction or conflict, use a transaction on
`college_legacy_test`, run the query in that session and roll back.
For tests across connections, commit the scenario there and use
`-rebuild` to restore the baseline from the current Campus SIS snapshot.

## One-time setup (already provisioned)

If recreating from scratch, verify the development compute matches
`NEON_DEV_HOST` and create the empty database on that branch.

```sh
neon databases create --project-id dry-darkness-68328250 --branch br-long-band-bd8m1qku --name college_legacy_test --owner-name neondb_owner
```

As the database owner in `college_legacy_test` only, run the following
before the first rebuild.

```sql
CREATE SCHEMA college;
GRANT USAGE, CREATE ON SCHEMA college TO placement_developer;
```
