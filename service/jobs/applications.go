package jobs

import (
	"errors"
	"net/http"
	"time"

	"github.com/SufyaanKhateeb/college-placement-app-api/middlewares"
	"github.com/jackc/pgx/v5"
)

const deliveredJobs = ` FROM job_deliveries d
	JOIN job_opportunities j ON j.id=d.job_id
	JOIN app_user u ON u.id=d.user_id
	WHERE d.user_id=$1 AND j.published_at IS NOT NULL AND ` + placementVerifiedSQL

const publishedOpportunitySQL = `j.published_at IS NOT NULL AND j.post_kind='job'`
const acceptsApplicationsSQL = `j.post_kind='job' AND (j.deadline IS NULL OR j.deadline > statement_timestamp())`
const selectDelivered = `SELECT ` + visibleColumns + `, (` + acceptsApplicationsSQL + `),
	(SELECT applied_at FROM job_applications a WHERE a.user_id=d.user_id AND a.job_id=d.job_id)` + deliveredJobs

var errApplicationsClosed = errors.New("this opportunity is closed to applications")

type applicationReceipt struct {
	AppliedAt time.Time `json:"appliedAt"`
}

func (h handler) apply(w http.ResponseWriter, r *http.Request) {
	id, ok := readPositive(w, r.PathValue("id"), "job ID")
	if !ok {
		return
	}
	ctx := r.Context()
	session, _ := middlewares.Session(ctx)
	var result applicationReceipt
	err := pgx.BeginFunc(ctx, h.db, func(tx pgx.Tx) error {
		var accepts bool
		var receivedAt time.Time
		err := tx.QueryRow(ctx, "SELECT "+acceptsApplicationsSQL+", statement_timestamp()"+deliveredJobs+
			" AND d.job_id=$2 FOR KEY SHARE OF d", session.Id, id).Scan(&accepts, &receivedAt)
		if err != nil {
			return err
		}
		if !accepts {
			return errApplicationsClosed
		}

		err = tx.QueryRow(ctx, `
			INSERT INTO job_applications (user_id, job_id, applied_at) VALUES ($1, $2, $3)
			ON CONFLICT (user_id, job_id) DO NOTHING RETURNING applied_at
		`, session.Id, id, receivedAt).Scan(&result.AppliedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			// A separate statement also sees a concurrent insert that just won the conflict.
			return tx.QueryRow(ctx, `SELECT applied_at FROM job_applications WHERE user_id=$1 AND job_id=$2`,
				session.Id, id).Scan(&result.AppliedAt)
		}
		return err
	})
	respond(w, http.StatusOK, result, err)
}

type applicant struct {
	ID        int64     `json:"id"`
	UserID    int       `json:"userId"`
	FirstName string    `json:"firstName"`
	LastName  string    `json:"lastName"`
	Email     string    `json:"email"`
	AppliedAt time.Time `json:"appliedAt"`
}

type applicantPage struct {
	Title   string `json:"title"`
	Company string `json:"company"`
	page[applicant]
}

func (h handler) applicants(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id, ok := readPositive(w, r.PathValue("id"), "job ID")
	if !ok {
		return
	}
	cursor, ok := readCursor(w, r)
	if !ok {
		return
	}

	ctx := r.Context()
	var result applicantPage
	err := h.db.QueryRow(ctx, "SELECT j.title, j.company FROM job_opportunities j WHERE j.id=$1 AND "+publishedOpportunitySQL,
		id).Scan(&result.Title, &result.Company)
	if err != nil {
		respond(w, http.StatusOK, nil, err)
		return
	}

	rows, err := h.db.Query(ctx, `
		SELECT a.id, a.user_id, u.firstname, u.lastname, u.email, a.applied_at
		FROM job_applications a JOIN app_user u ON u.id=a.user_id
		WHERE a.job_id=$1 AND ($2::bigint=0 OR a.id<$2)
		ORDER BY a.id DESC LIMIT $3
	`, id, cursor, pageSize+1)
	if err == nil {
		result.Items, err = pgx.CollectRows(rows, pgx.RowToStructByPos[applicant])
		if len(result.Items) > pageSize {
			result.Items = result.Items[:pageSize]
			result.NextBefore = result.Items[pageSize-1].ID
		}
	}
	respond(w, http.StatusOK, result, err)
}
