package jobs

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/SufyaanKhateeb/college-placement-app-api/middlewares"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/access"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/forms"
	"github.com/SufyaanKhateeb/college-placement-app-api/utils"
	"github.com/jackc/pgx/v5"
)

type applicationDetails struct {
	EmployerURL             string `json:"employerUrl,omitempty"`
	ApplicationInstructions string `json:"applicationInstructions"`
	ApplicationFormID       int64  `json:"applicationFormId,omitempty"`
	ApplicationFormVersion  int    `json:"applicationFormVersion,omitempty"`
}

var errApplicationDetailsChanged = errors.New("application details changed. Reload the job before editing again")
var errInvalidApplicationForm = errors.New("select a published job application form")

func (d *applicationDetails) normalize() error {
	d.EmployerURL = strings.TrimSpace(d.EmployerURL)
	if d.EmployerURL != "" {
		u, err := url.Parse(d.EmployerURL)
		if err != nil || u.Hostname() == "" || u.User != nil || !strings.HasPrefix(d.EmployerURL, "https://") || len(d.EmployerURL) > 2048 || d.ApplicationFormID != 0 {
			return errors.New("use an HTTPS employer link without a placement form")
		}
	}
	d.ApplicationInstructions = strings.TrimSpace(d.ApplicationInstructions)
	if utf8.RuneCountInString(d.ApplicationInstructions) > 5000 || strings.ContainsRune(d.ApplicationInstructions, 0) {
		return errors.New("application notes exceed their character limit or contain an invalid character")
	}
	if d.ApplicationFormID < 0 || d.ApplicationFormVersion < 0 || d.ApplicationFormVersion > math.MaxInt32 ||
		(d.ApplicationFormID == 0) != (d.ApplicationFormVersion == 0) {
		return errInvalidApplicationForm
	}
	return nil
}

func (d applicationDetails) validateForm(ctx context.Context, tx pgx.Tx) error {
	if d.ApplicationFormID == 0 {
		return nil
	}
	_, err := readApplicationForm(ctx, tx, d.ApplicationFormID, d.ApplicationFormVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return errInvalidApplicationForm
	}
	return err
}

func (h handler) updateApplicationDetails(w http.ResponseWriter, r *http.Request) {
	id, ok := readPositive(w, r.PathValue("id"), "job ID")
	if !ok {
		return
	}
	var input struct {
		Revision int `json:"revision"`
		applicationDetails
	}
	if !readInput(w, r, &input) || !validRevision(w, input.Revision) {
		return
	}
	if err := input.applicationDetails.normalize(); err != nil {
		utils.WriteJsonError(w, http.StatusBadRequest, err)
		return
	}
	ctx := r.Context()
	session, _ := middlewares.Session(ctx)
	var result adminOpportunity
	err := h.access.ChangeWithPermission(ctx, session, access.PublishJobs, func(tx pgx.Tx) error {
		current, err := lockOpportunity(ctx, tx, id)
		if err != nil {
			return err
		}
		if current.PublishedAt == nil || current.Kind != "job" {
			return pgx.ErrNoRows
		}
		if current.EmployerURL != input.EmployerURL {
			return errApplicationDetailsChanged
		}
		if current.applicationDetails == input.applicationDetails {
			result = current
			return nil
		}
		if current.ApplicationRevision != input.Revision {
			return errApplicationDetailsChanged
		}
		if err := input.validateForm(ctx, tx); err != nil {
			return err
		}
		result, err = scanAdmin(tx.QueryRow(ctx, `
			UPDATE job_opportunities AS j
			SET application_instructions=$2, application_form_id=NULLIF($3::bigint,0),
			    application_form_version=NULLIF($4::integer,0), application_revision=application_revision+1
			WHERE id=$1 RETURNING `+adminColumns, id, input.ApplicationInstructions, input.ApplicationFormID, input.ApplicationFormVersion))
		if err != nil {
			return err
		}
		if current.ApplicationFormID != result.ApplicationFormID || current.ApplicationFormVersion != result.ApplicationFormVersion {
			if err := notifyApplicationUpdates(ctx, tx, current, result); err != nil {
				return err
			}
		}
		return access.Audit(ctx, tx, session, "job.application_details.updated", map[string]any{"jobId": id})
	})
	respond(w, http.StatusOK, result, err)
}

type formChoice struct {
	ID      int64  `json:"id"`
	Version int    `json:"version"`
	Title   string `json:"title"`
}

const applicationFormsSQL = ` FROM forms f JOIN form_versions v ON v.form_id=f.id WHERE f.job_application`

func (h handler) applicationForms(w http.ResponseWriter, r *http.Request) {
	rows, err := h.db.Query(r.Context(), "SELECT f.id, v.version, v.definition->>'title'"+applicationFormsSQL+
		" AND v.version=f.published_version ORDER BY v.definition->>'title', f.id")
	if err != nil {
		respond(w, http.StatusOK, nil, err)
		return
	}
	result, err := pgx.CollectRows(rows, pgx.RowToStructByPos[formChoice])
	respond(w, http.StatusOK, result, err)
}

type formReader interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func readApplicationForm(ctx context.Context, db formReader, id int64, version int) (forms.PublishedForm, error) {
	var form forms.PublishedForm
	err := db.QueryRow(ctx, "SELECT f.id, v.version, v.definition"+applicationFormsSQL+
		" AND f.id=$1 AND v.version=$2", id, version).Scan(&form.ID, &form.Version, &form.Definition)
	return form, err
}

func (h handler) previewApplicationForm(w http.ResponseWriter, r *http.Request) {
	id, ok := readPositive(w, r.PathValue("formId"), "form ID")
	if !ok {
		return
	}
	version, ok := readPositive(w, r.PathValue("version"), "form version")
	if !ok {
		return
	}
	if version > math.MaxInt32 {
		respond(w, http.StatusOK, nil, errInvalidApplicationForm)
		return
	}
	form, err := readApplicationForm(r.Context(), h.db, id, int(version))
	respond(w, http.StatusOK, form, err)
}
