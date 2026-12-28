package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/SufyaanKhateeb/college-placement-app-api/middlewares"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/forms"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/resumes"
	"github.com/jackc/pgx/v5"
)

type eligibilityError string

func (e eligibilityError) Error() string { return string(e) }

// Evaluate the same private decision for the feed, form and submission.
// Cross multiplication avoids rounding the converted CGPA at the cutoff.
const eligibilitySQL = `CASE
 WHEN j.academic_source='' THEN ''
 WHEN s.user_id IS NULL THEN 'Student information is missing. Contact the placement office.'
 WHEN s.last_seen_at < statement_timestamp() - interval '168 hours' THEN 'Student information is over seven days old. Request a refresh from the placement office.'
 WHEN j.minimum_cgpa IS NOT NULL AND s.cgpa IS NULL THEN 'CGPA is missing. Contact the placement office.'
 WHEN j.no_active_backlogs AND s.active_backlog_count IS NULL THEN 'Backlog status is missing. Contact the placement office.'
 WHEN s.cgpa::numeric * j.grading_scale::numeric < j.minimum_cgpa::numeric * s.cgpa_scale::numeric THEN 'You do not meet the minimum CGPA.'
 WHEN j.no_active_backlogs AND s.active_backlog_count > 0 THEN 'This job requires no active backlogs.'
 ELSE '' END`

const deliveredJoins = ` FROM job_deliveries d
	JOIN job_opportunities j ON j.id=d.job_id
	JOIN workspace_users u ON u.id=d.user_id
	LEFT JOIN synced_student_records s ON s.source=j.academic_source AND s.user_id=d.user_id
 LEFT JOIN job_applications a ON a.user_id=d.user_id AND a.job_id=d.job_id`
const deliveredEligibilitySQL = `j.deleted_at IS NULL AND j.published_at IS NOT NULL AND ` + placementVerifiedSQL
const deliveredScope = ` WHERE d.user_id=$1 AND ` + deliveredEligibilitySQL
const deliveredJobs = deliveredJoins + deliveredScope

const publishedOpportunitySQL = `j.deleted_at IS NULL AND j.published_at IS NOT NULL AND j.post_kind='job'`
const acceptsApplicationsSQL = `j.deleted_at IS NULL AND j.post_kind='job' AND (j.deadline IS NULL OR j.deadline > statement_timestamp())`
const applicationFormJoins = `
	LEFT JOIN form_versions current_form ON (current_form.form_id,current_form.version)=(j.application_form_id,j.application_form_version)
	LEFT JOIN form_versions saved_form ON (saved_form.form_id,saved_form.version)=(a.form_id,a.form_version)`

// Compare questions independently of their order and the form title or description.
const applicationQuestionsMatchSQL = `(
		(current_form.definition->'fields') @> (saved_form.definition->'fields') AND
		(current_form.definition->'fields') <@ (saved_form.definition->'fields')
	)`

const applicationUpdatePendingSQL = `(` + acceptsApplicationsSQL + ` AND a.id IS NOT NULL AND current_form.form_id IS NOT NULL
	AND (saved_form.form_id IS NULL OR NOT ` + applicationQuestionsMatchSQL + `))`

const selectDelivered = `SELECT ` + visibleColumns + `, (` + acceptsApplicationsSQL + `),
	a.applied_at, COALESCE(a.form_self_reported, false), ` + eligibilitySQL + deliveredJobs

var errApplicationsClosed = errors.New("this opportunity is closed to applications")
var errApplicationFormChanged = errors.New("the application form changed. Open the current form before submitting")
var errNoApplicationUpdate = errors.New("no application update is pending")

type applicationReceipt struct {
	AppliedAt        time.Time `json:"appliedAt"`
	FormSelfReported bool      `json:"formSelfReported,omitempty"`
}

type applicationView struct {
	Form          *forms.PublishedForm       `json:"form,omitempty"`
	AppliedAt     *time.Time                 `json:"appliedAt,omitempty"`
	Values        map[string]json.RawMessage `json:"values,omitempty"`
	JobTitle      string                     `json:"jobTitle,omitempty"`
	Company       string                     `json:"company,omitempty"`
	UpdatePending bool                       `json:"updatePending,omitempty"`
}

type pendingApplicationUpdate struct {
	ID      int64  `json:"id"`
	Title   string `json:"title"`
	Company string `json:"company"`
}

func (h handler) pendingApplicationUpdates(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	cursor, ok := readCursor(w, r)
	if !ok {
		return
	}
	session, _ := middlewares.Session(r.Context())
	rows, err := h.db.Query(r.Context(), "SELECT j.id, j.title, j.company"+deliveredJoins+applicationFormJoins+deliveredScope+
		" AND "+applicationUpdatePendingSQL+" AND ($2::bigint=0 OR j.id<$2) ORDER BY j.id DESC LIMIT $3",
		session.Id, cursor, pageSize+1)
	var result page[pendingApplicationUpdate]
	if err == nil {
		result.Items, err = pgx.CollectRows(rows, pgx.RowToStructByPos[pendingApplicationUpdate])
		if len(result.Items) > pageSize {
			result.Items = result.Items[:pageSize]
			result.NextBefore = result.Items[pageSize-1].ID
		}
	}
	respond(w, http.StatusOK, result, err)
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
	var blocked string
	var accepts bool
	var current, saved forms.PublishedForm
	var currentDefinition, savedDefinition *forms.Definition
	err := h.db.QueryRow(ctx, "SELECT "+eligibilitySQL+", "+acceptsApplicationsSQL+", "+applicationUpdatePendingSQL+`,
		j.title, j.company, a.applied_at, a.answers,
		COALESCE(current_form.form_id,0), COALESCE(current_form.version,0), current_form.definition,
		COALESCE(saved_form.form_id,0), COALESCE(saved_form.version,0), saved_form.definition`+
		deliveredJoins+applicationFormJoins+deliveredScope+" AND d.job_id=$2 AND j.post_kind='job'", session.Id, id).
		Scan(&blocked, &accepts, &result.UpdatePending, &result.JobTitle, &result.Company, &result.AppliedAt, &result.Values,
			&current.ID, &current.Version, &currentDefinition, &saved.ID, &saved.Version, &savedDefinition)
	if err == nil {
		switch {
		case result.AppliedAt == nil && !accepts:
			err = errApplicationsClosed
		case blocked != "" && (result.AppliedAt == nil || result.UpdatePending):
			err = eligibilityError(blocked)
		case currentDefinition != nil && (result.AppliedAt == nil || result.UpdatePending):
			current.Definition = *currentDefinition
			result.Form = &current
			if result.UpdatePending {
				result.Values = compatibleAnswers(savedDefinition, current.Definition, result.Values)
			}
		case savedDefinition != nil:
			saved.Definition = *savedDefinition
			result.Form = &saved
		case result.AppliedAt == nil:
			err = pgx.ErrNoRows
		}
	}
	respond(w, http.StatusOK, result, err)
}

func compatibleAnswers(saved *forms.Definition, current forms.Definition, answers map[string]json.RawMessage) map[string]json.RawMessage {
	if saved == nil {
		return nil
	}
	fields := make(map[string]forms.Field, len(saved.Fields))
	for _, field := range saved.Fields {
		fields[field.ID] = field
	}
	values := make(map[string]json.RawMessage)
	for _, field := range current.Fields {
		if value, ok := answers[field.ID]; ok && reflect.DeepEqual(fields[field.ID], field) {
			values[field.ID] = value
		}
	}
	return values
}

var errResumeUnavailable = errors.New("choose an available resume version or submit without one")

type applicationInput struct {
	ResumeID *int64                     `json:"resumeId,omitempty"`
	FormID   int64                      `json:"formId"`
	Version  int                        `json:"version"`
	Values   map[string]json.RawMessage `json:"values"`
	Update   bool                       `json:"update,omitempty"`
}

func (input applicationInput) matches(formID *int64, version *int) bool {
	return formID != nil && input.FormID == *formID && input.Version == *version && input.Values != nil
}

func (input applicationInput) checkAnswers(ctx context.Context, tx pgx.Tx) (map[string]json.RawMessage, error) {
	form, err := readApplicationForm(ctx, tx, input.FormID, input.Version)
	if err != nil {
		return nil, err
	}
	return forms.CheckAnswers(form.Definition, input.Values)
}

func (h handler) apply(w http.ResponseWriter, r *http.Request) {
	id, ok := readPositive(w, r.PathValue("id"), "job ID")
	if !ok {
		return
	}
	var input applicationInput
	if r.ContentLength != 0 && !readInputWithLimit(w, r, &input, 3<<20) {
		return
	}
	ctx := r.Context()
	session, _ := middlewares.Session(ctx)
	var result applicationReceipt
	err := pgx.BeginFunc(ctx, h.db, func(tx pgx.Tx) error {
		if input.Update {
			if input.ResumeID != nil {
				return errResumeUnavailable
			}
			return updateApplication(ctx, tx, session.Id, id, input, &result)
		}
		var blocked string
		var accepts bool
		var receivedAt time.Time
		var formID *int64
		var formVersion *int
		var appliedAt *time.Time
		err := tx.QueryRow(ctx, "SELECT "+eligibilitySQL+", "+acceptsApplicationsSQL+", statement_timestamp(), j.application_form_id, j.application_form_version, "+
			"a.applied_at, COALESCE(a.form_self_reported, false)"+deliveredJobs+
			" AND d.job_id=$2 AND j.employer_url='' FOR SHARE OF j FOR KEY SHARE OF d", session.Id, id).
			Scan(&blocked, &accepts, &receivedAt, &formID, &formVersion, &appliedAt, &result.FormSelfReported)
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
		if blocked != "" {
			return eligibilityError(blocked)
		}
		var answers any
		if formID != nil {
			if !input.matches(formID, formVersion) {
				return errApplicationFormChanged
			}
			answers, err = input.checkAnswers(ctx, tx)
			if err != nil {
				return err
			}
		} else if input.FormID != 0 || input.Version != 0 || input.Values != nil {
			return errApplicationFormChanged
		}

		if input.ResumeID != nil {
			var resumeID int64
			err := tx.QueryRow(ctx, "SELECT id FROM resume_versions WHERE id=$1 AND user_id=$2 AND removed_at IS NULL FOR SHARE", *input.ResumeID, session.Id).Scan(&resumeID)
			if errors.Is(err, pgx.ErrNoRows) {
				return errResumeUnavailable
			}
			if err != nil {
				return err
			}
		}
		err = tx.QueryRow(ctx, `
			INSERT INTO job_applications (user_id, job_id, applied_at, form_id, form_version, answers, resume_id) VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (user_id, job_id) DO NOTHING RETURNING applied_at, form_self_reported
		`, session.Id, id, receivedAt, formID, formVersion, answers, input.ResumeID).Scan(&result.AppliedAt, &result.FormSelfReported)
		if errors.Is(err, pgx.ErrNoRows) {
			// A separate statement also sees a concurrent insert that just won the conflict.
			return tx.QueryRow(ctx, `SELECT applied_at, form_self_reported FROM job_applications WHERE user_id=$1 AND job_id=$2`,
				session.Id, id).Scan(&result.AppliedAt, &result.FormSelfReported)
		}
		return err
	})
	respond(w, http.StatusOK, result, err)
}

func updateApplication(ctx context.Context, tx pgx.Tx, userID int, jobID int64, input applicationInput, receipt *applicationReceipt) error {
	// Hold the job's attachment and serialize updates to this delivery. A fresh
	// statement then sees any earlier submit and rechecks access and the deadline.
	var id int64
	err := tx.QueryRow(ctx, "SELECT d.job_id"+deliveredJobs+
		" AND d.job_id=$2 AND j.post_kind='job' FOR SHARE OF j FOR NO KEY UPDATE OF d", userID, jobID).Scan(&id)
	if err != nil {
		return err
	}
	var blocked string
	var accepts, pending, savedCurrent bool
	var formID *int64
	var version *int
	err = tx.QueryRow(ctx, "SELECT "+eligibilitySQL+", "+acceptsApplicationsSQL+", "+applicationUpdatePendingSQL+`,
		(a.form_id,a.form_version) IS NOT DISTINCT FROM (j.application_form_id,j.application_form_version),
		j.application_form_id, j.application_form_version, a.applied_at, a.form_self_reported`+
		deliveredJoins+applicationFormJoins+deliveredScope+" AND d.job_id=$2 AND a.id IS NOT NULL", userID, jobID).
		Scan(&blocked, &accepts, &pending, &savedCurrent, &formID, &version, &receipt.AppliedAt, &receipt.FormSelfReported)
	if err != nil {
		return err
	}
	if !accepts {
		return errApplicationsClosed
	}
	if !input.matches(formID, version) {
		return errApplicationFormChanged
	}
	if savedCurrent {
		return nil
	}
	if !pending {
		return errNoApplicationUpdate
	}
	if blocked != "" {
		return eligibilityError(blocked)
	}
	answers, err := input.checkAnswers(ctx, tx)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE job_applications SET form_id=$3, form_version=$4, answers=$5
		WHERE user_id=$1 AND job_id=$2`, userID, jobID, input.FormID, input.Version, answers)
	return err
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
	HasResume        bool      `json:"hasResume,omitempty"`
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
		SELECT a.id, a.user_id, u.firstname, u.lastname, u.email, a.applied_at, a.form_self_reported, a.answers IS NOT NULL, a.resume_id IS NOT NULL
		FROM job_applications a JOIN workspace_users u ON u.id=a.user_id
		WHERE a.job_id=$1 AND ($2::bigint=0 OR a.id<$2)
		  AND ($4='' OR strpos(lower(u.firstname || ' ' || u.lastname), lower($4))>0
		      OR strpos(lower(u.email), lower($4))>0)
		ORDER BY a.id DESC LIMIT $3
	`, id, cursor, pageSize+1, strings.TrimSpace(r.URL.Query().Get("q")))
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
	var result struct {
		applicationView
		FirstName string `json:"firstName"`
		LastName  string `json:"lastName"`
		Email     string `json:"email"`
	}
	var form forms.PublishedForm
	err := h.db.QueryRow(r.Context(), `
		SELECT a.applied_at, a.answers, v.form_id, v.version, v.definition,
		    u.firstname, u.lastname, u.email, j.title, j.company
		FROM job_applications a
		JOIN workspace_users u ON u.id=a.user_id
		JOIN job_opportunities j ON j.id=a.job_id
		JOIN form_versions v ON v.form_id=a.form_id AND v.version=a.form_version
		WHERE a.job_id=$1 AND a.id=$2 AND `+publishedOpportunitySQL, jobID, applicantID).
		Scan(&result.AppliedAt, &result.Values, &form.ID, &form.Version, &form.Definition,
			&result.FirstName, &result.LastName, &result.Email, &result.JobTitle, &result.Company)
	result.Form = &form
	respond(w, http.StatusOK, result, err)
}

func (h handler) applicantResume(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	job, ok := readPositive(w, r.PathValue("id"), "job ID")
	if !ok {
		return
	}
	applicant, ok := readPositive(w, r.PathValue("applicantId"), "applicant ID")
	if !ok {
		return
	}
	var file resumes.File
	err := h.db.QueryRow(r.Context(), `
		SELECT v.name, v.kind, v.content
		FROM job_applications a
		JOIN job_opportunities j ON a.job_id=j.id
		JOIN resume_versions v ON v.id=a.resume_id AND v.user_id=a.user_id
		WHERE a.job_id=$1 AND a.id=$2 AND `+publishedOpportunitySQL, job, applicant).Scan(&file.Name, &file.Kind, &file.Content)
	respond(w, http.StatusOK, file, err)
}
