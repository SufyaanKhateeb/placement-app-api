package jobs

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/SufyaanKhateeb/college-placement-app-api/middlewares"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/access"
	"github.com/SufyaanKhateeb/college-placement-app-api/utils"
	"github.com/jackc/pgx/v5"
)

type applicationDetails struct {
	ApplicationInstructions string `json:"applicationInstructions"`
	ApplicationFormURL      string `json:"applicationFormUrl,omitempty"`
}

var googleFormsResponderURL = regexp.MustCompile(`^https://(forms\.gle/[A-Za-z0-9_-]+|docs\.google\.com/forms/(u/[0-9]+/)?d/(e/)?[A-Za-z0-9_-]+/viewform)/?(\?[A-Za-z0-9._~!$&'()*+,;=:@/?%+-]*)?$`)

var errApplicationDetailsChanged = errors.New("application details changed. Reload the job before editing again")

func (d *applicationDetails) normalize() error {
	d.ApplicationInstructions = strings.TrimSpace(d.ApplicationInstructions)
	if utf8.RuneCountInString(d.ApplicationInstructions) > 5000 || strings.ContainsRune(d.ApplicationInstructions, 0) {
		return errors.New("application notes exceed their character limit or contain an invalid character")
	}
	d.ApplicationFormURL = strings.TrimSpace(d.ApplicationFormURL)
	if d.ApplicationFormURL == "" {
		return nil
	}
	_, err := url.QueryUnescape(d.ApplicationFormURL)
	if err != nil || len(d.ApplicationFormURL) > 2048 || !googleFormsResponderURL.MatchString(d.ApplicationFormURL) {
		return errors.New("paste a Google Forms responder link from forms.gle or docs.google.com/forms ending in /viewform")
	}
	return nil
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
		if current.applicationDetails == input.applicationDetails {
			result = current
			return nil
		}
		if current.ApplicationRevision != input.Revision {
			return errApplicationDetailsChanged
		}
		result, err = scanAdmin(tx.QueryRow(ctx, `
			UPDATE job_opportunities AS j
			SET application_instructions=$2, application_form_url=$3, application_revision=application_revision+1
			WHERE id=$1 RETURNING `+adminColumns, id, input.ApplicationInstructions, input.ApplicationFormURL))
		if err != nil {
			return err
		}
		return access.Audit(ctx, tx, session, "job.application_details.updated", map[string]any{"jobId": id})
	})
	respond(w, http.StatusOK, result, err)
}
