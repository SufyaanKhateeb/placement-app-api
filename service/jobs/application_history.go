package jobs

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/SufyaanKhateeb/college-placement-app-api/middlewares"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/forms"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/resumes"
	"github.com/jackc/pgx/v5"
)

const studentApplicationColumns = `a.id, j.id, j.title, j.company, a.applied_at, a.form_self_reported, (` +
	acceptsApplicationsSQL + `), ` + applicationUpdatePendingSQL

// Keep receipts available after deletion, with applications closed.
const studentApplicationScope = deliveredJoins + applicationFormJoins +
	` WHERE d.user_id=$1 AND j.published_at IS NOT NULL AND j.post_kind='job' AND ` + placementVerifiedSQL

type studentApplication struct {
	ID      int64  `json:"id"`
	JobID   int64  `json:"jobId"`
	Title   string `json:"title"`
	Company string `json:"company"`
	applicationReceipt
	AcceptsApplications bool `json:"acceptsApplications"`
	UpdatePending       bool `json:"updatePending"`
}

type applicationSubmission struct {
	ID          int64                      `json:"id"`
	Kind        string                     `json:"kind"`
	SubmittedAt *time.Time                 `json:"submittedAt,omitempty"`
	Definition  *forms.Definition          `json:"definition,omitempty"`
	Values      map[string]json.RawMessage `json:"values,omitempty"`
}

type studentApplicationHistory struct {
	studentApplication
	Submissions []applicationSubmission `json:"submissions"`
	HasResume   bool                    `json:"hasResume,omitempty"`
}

func scanStudentApplication(row pgx.CollectableRow) (studentApplication, error) {
	var result studentApplication
	err := row.Scan(&result.ID, &result.JobID, &result.Title, &result.Company, &result.AppliedAt,
		&result.FormSelfReported, &result.AcceptsApplications, &result.UpdatePending)
	return result, err
}

func (h handler) myApplications(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	cursor, ok := readCursor(w, r)
	if !ok {
		return
	}
	session, _ := middlewares.Session(r.Context())
	rows, err := h.db.Query(r.Context(), "SELECT "+studentApplicationColumns+studentApplicationScope+
		" AND a.id IS NOT NULL AND ($2::bigint=0 OR a.id<$2) ORDER BY a.id DESC LIMIT $3",
		session.Id, cursor, pageSize+1)
	var result page[studentApplication]
	if err == nil {
		result.Items, err = pgx.CollectRows(rows, scanStudentApplication)
		if len(result.Items) > pageSize {
			result.Items = result.Items[:pageSize]
			result.NextBefore = result.Items[pageSize-1].ID
		}
	}
	respond(w, http.StatusOK, result, err)
}

func (h handler) myApplicationHistory(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id, ok := readPositive(w, r.PathValue("id"), "application ID")
	if !ok {
		return
	}
	session, _ := middlewares.Session(r.Context())
	var result studentApplicationHistory
	// Read the receipt, current access and submissions from the same snapshot.
	err := h.db.QueryRow(r.Context(), "SELECT "+studentApplicationColumns+`, a.resume_id IS NOT NULL,
		(SELECT COALESCE(jsonb_agg(jsonb_build_object(
			'id', history.id, 'kind', history.kind, 'submittedAt', history.submitted_at,
			'definition', version.definition, 'values', history.answers
		) ORDER BY history.id DESC), '[]'::jsonb)
		FROM job_application_history history
		LEFT JOIN form_versions version ON (version.form_id,version.version)=(history.form_id,history.form_version)
		WHERE history.application_id=a.id)`+studentApplicationScope+" AND a.id=$2", session.Id, id).
		Scan(&result.ID, &result.JobID, &result.Title, &result.Company, &result.AppliedAt, &result.FormSelfReported,
			&result.AcceptsApplications, &result.UpdatePending, &result.HasResume, &result.Submissions)
	respond(w, http.StatusOK, result, err)
}

func (h handler) myApplicationResume(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	id, ok := readPositive(w, r.PathValue("id"), "application ID")
	if !ok {
		return
	}
	session, _ := middlewares.Session(r.Context())
	var file resumes.File
	err := h.db.QueryRow(r.Context(), `
		SELECT v.name, v.kind, v.content
		FROM job_applications a JOIN resume_versions v ON (v.user_id,v.id)=(a.user_id,a.resume_id)
		WHERE a.user_id=$1 AND a.id=$2
	`, session.Id, id).Scan(&file.Name, &file.Kind, &file.Content)
	respond(w, http.StatusOK, file, err)
}
