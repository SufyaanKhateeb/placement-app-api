package studentsync

import (
	"context"
	"errors"
	"log/slog"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	lockNamespace = 5262601
	maxIssues     = 100
)

var (
	errBusy   = errors.New("a sync is already running for this source")
	errNotDue = errors.New("this source is not due to sync")
)

type issue struct {
	Row  int    `json:"row"`
	Code string `json:"code"`
}

type runResult struct {
	Trigger    string    `json:"trigger"`
	Status     string    `json:"status"`
	StartedAt  time.Time `json:"startedAt"`
	FinishedAt time.Time `json:"finishedAt"`
	Updated    int       `json:"updated"`
	Unchanged  int       `json:"unchanged"`
	Rejected   int       `json:"rejected"`
	Failure    *string   `json:"failure,omitempty"`
	Issues     []issue   `json:"issues"`
}

func (result *runResult) reject(row int, code string) {
	result.Rejected++
	if len(result.Issues) < maxIssues {
		result.Issues = append(result.Issues, issue{Row: row, Code: code})
	}
}

func status(result runResult) string {
	switch {
	case result.Failure != nil:
		return "failed"
	case result.Rejected > 0 && result.Updated+result.Unchanged == 0:
		return "failed"
	case result.Rejected > 0:
		return "partial"
	default:
		return "succeeded"
	}
}

func run(ctx context.Context, db *pgxpool.Pool, source source, actor *int) (runResult, error) {
	// A disconnected browser must not interrupt a run halfway through recording its result.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 25*time.Second)
	defer cancel()
	tx, err := db.Begin(ctx)
	if err != nil {
		return runResult{}, err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}()

	var acquired bool
	err = tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock($1::int, hashtext($2))`, lockNamespace, source.ID).Scan(&acquired)
	if err != nil {
		return runResult{}, err
	}
	if !acquired {
		return runResult{}, errBusy
	}

	result := runResult{Trigger: "manual", Issues: []issue{}}
	var latest *time.Time
	err = tx.QueryRow(ctx, `SELECT clock_timestamp(),
		(SELECT started_at FROM student_sync_runs WHERE source = $1 ORDER BY id DESC LIMIT 1)`, source.ID).
		Scan(&result.StartedAt, &latest)
	if err != nil {
		return runResult{}, err
	}
	if actor == nil {
		result.Trigger = "scheduled"
		if source.Interval == 0 || latest != nil && result.StartedAt.Before(latest.Add(source.Interval)) {
			return runResult{}, errNotDue
		}
	}

	snapshot, err := source.Adapter.Snapshot(ctx)
	switch {
	case errors.Is(err, errInvalidSnapshot):
		setFailure(&result, "invalid_snapshot")
	case err != nil:
		setFailure(&result, "connector_unavailable")
	case snapshot.Version != 1 || snapshot.Records == nil || len(snapshot.Records) > maxRecords:
		setFailure(&result, "invalid_snapshot")
	default:
		savepoint, err := tx.Begin(ctx)
		if err != nil {
			return runResult{}, err
		}
		if err := applySnapshot(ctx, savepoint, source.ID, snapshot, &result); err != nil {
			if rollbackErr := savepoint.Rollback(ctx); rollbackErr != nil {
				return runResult{}, errors.Join(err, rollbackErr)
			}
			slog.Error("Student sync could not store records", "source", source.ID)
			setFailure(&result, "storage_failure")
		} else if err := savepoint.Commit(ctx); err != nil {
			return runResult{}, err
		}
	}
	result.Status = status(result)
	err = tx.QueryRow(ctx, `
		INSERT INTO student_sync_runs
		    (source, trigger, actor_admin_id, started_at, updated, unchanged, rejected, failure, issues)
		VALUES ($1,$2,(SELECT id FROM admin_user WHERE id=$3),$4,$5,$6,$7,$8,$9)
		RETURNING finished_at
	`, source.ID, result.Trigger, actor, result.StartedAt, result.Updated, result.Unchanged,
		result.Rejected, result.Failure, result.Issues).Scan(&result.FinishedAt)
	if err != nil {
		return runResult{}, err
	}
	return result, tx.Commit(ctx)
}

func setFailure(result *runResult, failure string) {
	result.Failure = &failure
	result.Updated, result.Unchanged = 0, 0
}

type inputRecord struct {
	row int
	record
}

type academicRecord struct {
	Attributes audienceAttributes `json:"attributes"`
	StudentID  string             `json:"student_id"`
	UserID     int                `json:"user_id"`
	CGPA       *float64           `json:"cgpa"`
	Scale      *float64           `json:"cgpa_scale"`
	Backlogs   *int32             `json:"active_backlog_count"`
}

func applySnapshot(ctx context.Context, tx pgx.Tx, sourceID string, snapshot Snapshot, result *runResult) error {
	input := make([]inputRecord, 0, len(snapshot.Records))
	studentIDs := []string{}
	emails := []string{}
	occurrences := make(map[string]int)
	for i, raw := range snapshot.Records {
		record, problem := decodeRecord(raw)
		if record.StudentID != "" {
			occurrences[record.StudentID]++
		}
		if problem != "" {
			result.reject(i+1, problem)
			continue
		}
		input = append(input, inputRecord{row: i + 1, record: record})
		studentIDs = append(studentIDs, record.StudentID)
		if record.Email != nil {
			emails = append(emails, *record.Email)
		}
	}
	candidates, err := findCandidates(ctx, tx, emails)
	if err != nil {
		return err
	}
	byStudentID, byUserID, err := existingLinks(ctx, tx, sourceID, studentIDs, candidates)
	if err != nil {
		return err
	}

	matchCounts := make(map[int]int)
	matched := make(map[int]academicRecord)
	for _, row := range input {
		if occurrences[row.StudentID] > 1 {
			result.reject(row.row, "duplicate_student_id")
			continue
		}
		userID, problem := matchAccount(row.record, byStudentID, byUserID, candidates)
		if problem != "" {
			result.reject(row.row, problem)
			continue
		}
		record := academicRecord{Attributes: row.audienceAttributes, StudentID: row.StudentID, UserID: userID, Backlogs: row.Backlogs}
		if row.CGPA != nil {
			record.CGPA, record.Scale = row.CGPA.Value, row.CGPA.Scale
		}
		matchCounts[userID]++
		matched[row.row] = record
	}
	accepted := make([]academicRecord, 0, len(matched))
	for _, row := range input {
		record, ok := matched[row.row]
		if !ok {
			continue
		}
		if matchCounts[record.UserID] > 1 {
			result.reject(row.row, "ambiguous_account")
			continue
		}
		accepted = append(accepted, record)
	}
	sort.Slice(result.Issues, func(i, j int) bool { return result.Issues[i].Row < result.Issues[j].Row })
	if len(accepted) == 0 {
		return nil
	}
	if err := tx.QueryRow(ctx, storeSnapshotSQL, sourceID, accepted, result.StartedAt).Scan(&result.Updated); err != nil {
		return err
	}
	result.Unchanged = len(accepted) - result.Updated
	return nil
}

type candidate struct {
	id       int
	verified bool
}

func findCandidates(ctx context.Context, tx pgx.Tx, emails []string) (map[string][]candidate, error) {
	rows, err := tx.Query(ctx, `
		SELECT lower(u.email), u.id,
		    EXISTS (SELECT 1 FROM verified_user_emails v WHERE v.user_id = u.id AND v.email = lower(u.email))
		    OR EXISTS (SELECT 1 FROM oidc_identity i WHERE i.user_id = u.id AND i.issuer = 'https://accounts.google.com')
		FROM app_user u WHERE lower(u.email) = ANY($1::text[]) FOR SHARE OF u
	`, emails)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string][]candidate)
	for rows.Next() {
		var email string
		var account candidate
		if err := rows.Scan(&email, &account.id, &account.verified); err != nil {
			return nil, err
		}
		result[email] = append(result[email], account)
	}
	return result, rows.Err()
}

func existingLinks(ctx context.Context, tx pgx.Tx, sourceID string, studentIDs []string, candidates map[string][]candidate) (map[string]int, map[int]string, error) {
	userIDs := []int{}
	for _, accounts := range candidates {
		for _, account := range accounts {
			userIDs = append(userIDs, account.id)
		}
	}
	rows, err := tx.Query(ctx, `
		SELECT s.student_id, coalesce(s.user_id,0) FROM synced_student_records s
		WHERE s.source = $1 AND (s.student_id = ANY($2::text[]) OR s.user_id = ANY($3::int[]))
		FOR SHARE OF s
	`, sourceID, studentIDs, userIDs)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	byStudentID, byUserID := make(map[string]int), make(map[int]string)
	for rows.Next() {
		var studentID string
		var userID int
		if err := rows.Scan(&studentID, &userID); err != nil {
			return nil, nil, err
		}
		byStudentID[studentID], byUserID[userID] = userID, studentID
	}
	return byStudentID, byUserID, rows.Err()
}

func matchAccount(r record, byStudentID map[string]int, byUserID map[int]string, candidates map[string][]candidate) (int, string) {
	linked, exists := byStudentID[r.StudentID]
	if exists && linked == 0 {
		return 0, "conflicting_link"
	}
	if r.Email == nil {
		if linked != 0 {
			return linked, ""
		}
		return 0, "missing_match_email"
	}
	accounts := candidates[*r.Email]
	if len(accounts) > 1 {
		return 0, "ambiguous_account"
	}
	if len(accounts) == 0 || !accounts[0].verified {
		return 0, "unmatched_account"
	}
	id := accounts[0].id
	if linked != 0 && linked != id || byUserID[id] != "" && byUserID[id] != r.StudentID {
		return 0, "conflicting_link"
	}
	return id, ""
}

const storeSnapshotSQL = `
	WITH input AS (
	    SELECT * FROM jsonb_to_recordset($2::jsonb)
	    AS x(student_id text, user_id integer, cgpa double precision, cgpa_scale double precision, active_backlog_count integer, attributes jsonb)
	), fields AS (
	    INSERT INTO audience_fields (name, kind)
	    SELECT DISTINCT 'custom.' || jsonb_typeof(value) || '.' || key, jsonb_typeof(value)
	    FROM input CROSS JOIN LATERAL jsonb_each(attributes->'custom')
	    ORDER BY 1 ON CONFLICT DO NOTHING
	), saved AS (
	    INSERT INTO synced_student_records
	        (source, student_id, user_id, cgpa, cgpa_scale, active_backlog_count, attributes, last_seen_at)
	    SELECT $1, student_id, user_id, cgpa, cgpa_scale, active_backlog_count, attributes, $3 FROM input
	    ON CONFLICT (organization_id, source, student_id) DO UPDATE SET
	        cgpa = EXCLUDED.cgpa, cgpa_scale = EXCLUDED.cgpa_scale,
	        active_backlog_count = EXCLUDED.active_backlog_count, attributes = EXCLUDED.attributes, last_seen_at = EXCLUDED.last_seen_at
	)
	SELECT count(*) FROM input i
	LEFT JOIN synced_student_records s ON s.source = $1 AND s.student_id = i.student_id
	WHERE s.student_id IS NULL OR (s.cgpa, s.cgpa_scale, s.active_backlog_count, s.attributes)
	    IS DISTINCT FROM (i.cgpa, i.cgpa_scale, i.active_backlog_count, i.attributes)
`
