package jobs

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/SufyaanKhateeb/college-placement-app-api/middlewares"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/forms"
	"github.com/jackc/pgx/v5"
)

const deliveredJobs = ` FROM job_deliveries d
	JOIN job_opportunities j ON j.id=d.job_id
	JOIN app_user u ON u.id=d.user_id
	LEFT JOIN job_applications a ON a.user_id=d.user_id AND a.job_id=d.job_id
	WHERE d.user_id=$1 AND j.published_at IS NOT NULL AND ` + placementVerifiedSQL

const publishedOpportunitySQL = `j.published_at IS NOT NULL AND j.post_kind='job'`
const acceptsApplicationsSQL = `j.post_kind='job' AND (j.deadline IS NULL OR j.deadline > statement_timestamp())`
const selectDelivered = `SELECT ` + visibleColumns + `, (` + acceptsApplicationsSQL + `),
	a.applied_at, COALESCE(a.form_self_reported, false)` + deliveredJobs

var errApplicationsClosed = errors.New("this opportunity is closed to applications")
var errApplicationFormChanged = errors.New("the application form changed. Open the current form before applying")

type applicationReceipt struct {
	AppliedAt        time.Time `json:"appliedAt"`
	FormSelfReported bool      `json:"formSelfReported,omitempty"`
}

type applicationView struct {
	Form      *forms.PublishedForm       `json:"form,omitempty"`
	AppliedAt *time.Time                 `json:"appliedAt,omitempty"`
	Values    map[string]json.RawMessage `json:"values,omitempty"`
	JobTitle  string                     `json:"jobTitle,omitempty"`
	Company   string                     `json:"company,omitempty"`
}

func (h handler) getApplication(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id, ok := readPositive(w, r.PathValue("id"), "job ID")
	if !ok {
		return
	}
	ctx := r.Context()
	session, _ := middlewares.Session(ctx)
	var result applicationView
	var accepts bool
	var form forms.PublishedForm
	var definition *forms.Definition
	err := h.db.QueryRow(ctx, "SELECT "+acceptsApplicationsSQL+`, j.title, j.company, a.applied_at, a.answers,
		COALESCE(v.form_id,0), COALESCE(v.version,0), v.definition
		FROM job_deliveries d
		JOIN job_opportunities j ON j.id=d.job_id
		JOIN app_user u ON u.id=d.user_id
		LEFT JOIN job_applications a ON a.user_id=d.user_id AND a.job_id=d.job_id
		LEFT JOIN form_versions v ON (v.form_id,v.version)=(
			CASE WHEN a.id IS NULL THEN j.application_form_id ELSE a.form_id END,
			CASE WHEN a.id IS NULL THEN j.application_form_version ELSE a.form_version END)
		WHERE d.user_id=$1 AND d.job_id=$2 AND `+publishedOpportunitySQL+" AND "+placementVerifiedSQL, session.Id, id).
		Scan(&accepts, &result.JobTitle, &result.Company, &result.AppliedAt, &result.Values, &form.ID, &form.Version, &definition)
	if err == nil {
		switch {
		case result.AppliedAt == nil && !accepts:
			err = errApplicationsClosed
		case definition != nil:
			form.Definition = *definition
			result.Form = &form
		case result.AppliedAt == nil:
			err = pgx.ErrNoRows
		}
	}
	respond(w, http.StatusOK, result, err)
}

func (h handler) apply(w http.ResponseWriter, r *http.Request) {
	id, ok := readPositive(w, r.PathValue("id"), "job ID")
	if !ok {
		return
	}
	var input struct {
		FormID  int64                      `json:"formId"`
		Version int                        `json:"version"`
		Values  map[string]json.RawMessage `json:"values"`
	}
	if r.ContentLength != 0 && !readInputWithLimit(w, r, &input, 3<<20) {
		return
	}
	ctx := r.Context()
	session, _ := middlewares.Session(ctx)
	var result applicationReceipt
	err := pgx.BeginFunc(ctx, h.db, func(tx pgx.Tx) error {
		var accepts bool
		var receivedAt time.Time
		var formID *int64
		var formVersion *int
		var appliedAt *time.Time
		err := tx.QueryRow(ctx, "SELECT "+acceptsApplicationsSQL+", statement_timestamp(), j.application_form_id, j.application_form_version, "+
			"a.applied_at, COALESCE(a.form_self_reported, false)"+deliveredJobs+
			" AND d.job_id=$2 FOR SHARE OF j FOR KEY SHARE OF d", session.Id, id).
			Scan(&accepts, &receivedAt, &formID, &formVersion, &appliedAt, &result.FormSelfReported)
		if err != nil {
			return err
		}
		if appliedAt != nil {
			result.AppliedAt = *appliedAt
			return nil
		}
		if !accepts {
			return errApplicationsClosed
		}
		var answers any
		if formID != nil {
			if input.FormID != *formID || input.Version != *formVersion || input.Values == nil {
				return errApplicationFormChanged
			}
			form, err := readApplicationForm(ctx, tx, *formID, *formVersion)
			if err != nil {
				return err
			}
			answers, err = forms.CheckAnswers(form.Definition, input.Values)
			if err != nil {
				return err
			}
		} else if input.FormID != 0 || input.Version != 0 || input.Values != nil {
			return errApplicationFormChanged
		}

		err = tx.QueryRow(ctx, `
			INSERT INTO job_applications (user_id, job_id, applied_at, form_id, form_version, answers) VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (user_id, job_id) DO NOTHING RETURNING applied_at, form_self_reported
		`, session.Id, id, receivedAt, formID, formVersion, answers).Scan(&result.AppliedAt, &result.FormSelfReported)
		if errors.Is(err, pgx.ErrNoRows) {
			// A separate statement also sees a concurrent insert that just won the conflict.
			return tx.QueryRow(ctx, `SELECT applied_at, form_self_reported FROM job_applications WHERE user_id=$1 AND job_id=$2`,
				session.Id, id).Scan(&result.AppliedAt, &result.FormSelfReported)
		}
		return err
	})
	respond(w, http.StatusOK, result, err)
}

type applicant struct {
	ID               int64     `json:"id"`
	UserID           int       `json:"userId"`
	FirstName        string    `json:"firstName"`
	LastName         string    `json:"lastName"`
	Email            string    `json:"email"`
	AppliedAt        time.Time `json:"appliedAt"`
	FormSelfReported bool      `json:"formSelfReported,omitempty"`
	HasAnswers       bool      `json:"hasAnswers,omitempty"`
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
		SELECT a.id, a.user_id, u.firstname, u.lastname, u.email, a.applied_at, a.form_self_reported, a.answers IS NOT NULL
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

func (h handler) applicantAnswers(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	jobID, ok := readPositive(w, r.PathValue("id"), "job ID")
	if !ok {
		return
	}
	applicantID, ok := readPositive(w, r.PathValue("applicantId"), "applicant ID")
	if !ok {
		return
	}
	var result applicationView
	var form forms.PublishedForm
	err := h.db.QueryRow(r.Context(), `
		SELECT a.applied_at, a.answers, v.form_id, v.version, v.definition
		FROM job_applications a
		JOIN job_opportunities j ON j.id=a.job_id
		JOIN form_versions v ON v.form_id=a.form_id AND v.version=a.form_version
		WHERE a.job_id=$1 AND a.id=$2 AND `+publishedOpportunitySQL, jobID, applicantID).
		Scan(&result.AppliedAt, &result.Values, &form.ID, &form.Version, &form.Definition)
	result.Form = &form
	respond(w, http.StatusOK, result, err)
}
