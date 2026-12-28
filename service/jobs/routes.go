package jobs

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/workspace"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/SufyaanKhateeb/college-placement-app-api/middlewares"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/access"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/forms"
	"github.com/SufyaanKhateeb/college-placement-app-api/types"
	"github.com/SufyaanKhateeb/college-placement-app-api/utils"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const adminPath = "/api/v1/admin/jobs"

type handler struct {
	db      workspace.Database
	access  access.Store
	origin  string
	sources []string
}

func (h handler) availableSources(r *http.Request) []string {
	if workspace.ID(r.Context()) != workspace.Legacy {
		return []string{}
	}
	return h.sources
}
func RegisterRoutes(mux *http.ServeMux, db *pgxpool.Pool, auth types.AuthService, origin string, sources []string) {
	h := handler{db: workspace.Pool(db), access: access.Store{DB: workspace.Pool(db)}, origin: origin, sources: sources}
	h.registerFollowUp(mux, auth)
	h.registerDashboards(mux, auth)
	admin := middlewares.Authenticate(auth, h.access.Resolve, types.RoleAdmin, access.PublishJobs)
	adminSession := middlewares.Authenticate(auth, h.access.Resolve, types.RoleAdmin)
	applicantViewer := middlewares.Authenticate(auth, h.access.Resolve, types.RoleAdmin, access.ViewApplicants)
	user := middlewares.Authenticate(auth, h.access.Resolve, types.RoleUser)
	reporter := middlewares.Authenticate(auth, h.access.Resolve, types.RoleAdmin, "reports.read")
	exporter := middlewares.Authenticate(auth, h.access.Resolve, types.RoleAdmin, "reports.read", "reports.export")
	mux.Handle("POST /api/v1/admin/reports/{kind}/{id}/exports", exporter(h.write(h.exportReport)))
	mux.Handle("GET /api/v1/admin/report-exports/{id}", exporter(h.downloadReport))
	mux.Handle("GET /api/v1/admin/reports", reporter(h.reportOptions))
	mux.Handle("GET /api/v1/admin/reports/{kind}/{id}", reporter(h.dashboard))
	mux.Handle("POST /api/v1/jobs/{id}/referral", user(h.write(h.referral)))
	mux.Handle("GET /api/v1/jobs/{id}/claim", user(h.claim))
	mux.Handle("PUT /api/v1/jobs/{id}/claim", user(h.write(h.claim)))
	mux.Handle("PUT /api/v1/admin/jobs/{id}/evidence", middlewares.Authenticate(auth, h.access.Resolve, types.RoleAdmin, "applications.verify")(h.write(h.claim)))
	mux.Handle("GET /api/v1/admin/jobs/{id}/evidence", middlewares.Authenticate(auth, h.access.Resolve, types.RoleAdmin, "applications.verify")(h.externalReview))
	mux.Handle("POST /api/v1/activity", user(h.write(h.observe)))
	mux.Handle("GET /api/v1/activity/preferences", user(h.privacy))
	mux.Handle("PUT /api/v1/activity/preferences", user(h.write(h.privacy)))

	if PublicJobsLaunchApproved {
		registerPublicJobRoutes(mux, db)
		h.registerSeekerRoutes(mux, user)
		mux.Handle("GET "+adminPublicVisibilityPath, admin(h.getPublicVisibility))
		mux.Handle("PUT "+adminPublicVisibilityPath, admin(h.write(h.writePublicVisibility)))
		mux.Handle("DELETE "+adminPublicVisibilityPath, admin(h.write(h.writePublicVisibility)))
	}

	mux.Handle("GET "+adminPath+"/academic-sources", admin(func(w http.ResponseWriter, r *http.Request) {
		utils.WriteJson(w, http.StatusOK, h.availableSources(r))
	}))
	mux.Handle("GET "+adminPath, adminSession(h.adminList))
	mux.Handle("GET "+adminPath+"/{id}", admin(h.adminGet))
	mux.Handle("POST "+adminPath+"/{id}/applicants/{applicantId}/resume", applicantViewer(h.write(h.applicantResume)))
	mux.Handle("GET "+adminPath+"/{id}/applicants", applicantViewer(h.applicants))
	mux.Handle("GET "+adminPath+"/{id}/applicants/{applicantId}/answers", applicantViewer(h.applicantAnswers))
	mux.Handle("GET "+adminPath+"/application-forms", admin(h.applicationForms))
	mux.Handle("GET "+adminPath+"/application-forms/{formId}/{version}", admin(h.previewApplicationForm))
	mux.Handle("GET "+adminPath+"/audiences", admin(h.audiences))
	mux.Handle("POST "+adminPath+"/audiences", admin(h.write(h.saveAudience)))
	mux.Handle("POST "+adminPath+"/audiences/preview", admin(h.write(h.matches)))
	mux.Handle("GET "+adminPath+"/audience-roles", admin(h.audienceRoles))
	mux.Handle("GET "+adminPath+"/company-icon", admin(h.previewCompanyIcon))
	mux.Handle("POST "+adminPath+"/audience-preview", admin(h.write(h.audiencePreview)))
	mux.Handle("POST "+adminPath, admin(h.write(h.create)))
	mux.Handle("DELETE "+adminPath+"/{id}", admin(h.write(h.deletePost(true))))
	mux.Handle("GET /api/v1/my-posts", user(h.myPosts))
	mux.Handle("DELETE /api/v1/my-posts/{id}", user(h.write(h.deletePost(false))))
	mux.Handle("PUT "+adminPath+"/{id}/draft", admin(h.write(h.update)))
	mux.Handle("PUT "+adminPath+"/{id}/publication", admin(h.write(h.publish)))
	mux.Handle("PUT "+adminPath+"/{id}/application-details", admin(h.write(h.updateApplicationDetails)))
	h.registerFeed(mux, auth)
	mux.Handle("GET /api/v1/post-media/{id}", middlewares.Authenticate(auth, h.access.Resolve, "")(h.serveMedia))
	mux.Handle("GET /api/v1/jobs", user(h.feed))
	mux.Handle("GET /api/v1/jobs/application-updates", user(h.pendingApplicationUpdates))
	mux.Handle("GET /api/v1/jobs/{id}", user(h.delivered))
	mux.Handle("GET /api/v1/jobs/{id}/company-icon", user(h.deliveredCompanyIcon))
	mux.Handle("GET /api/v1/jobs/{id}/application", user(h.getApplication))
	mux.Handle("PUT /api/v1/jobs/{id}/application", user(h.write(h.apply)))
	mux.Handle("GET /api/v1/my-applications", user(h.myApplications))
	mux.Handle("GET /api/v1/my-applications/{id}", user(h.myApplicationHistory))
	mux.Handle("POST /api/v1/my-applications/{id}/resume", user(h.write(h.myApplicationResume)))
}

func (h handler) write(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); origin != "" && origin != h.origin {
			utils.WriteJsonError(w, http.StatusForbidden, errors.New("untrusted request origin"))
			return
		}
		next(w, r)
	}
}

func readInput(w http.ResponseWriter, r *http.Request, input any) bool {
	return readInputWithLimit(w, r, input, 128<<10)
}

func readInputWithLimit(w http.ResponseWriter, r *http.Request, input any, limit int64) bool {
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType != "application/json" {
		utils.WriteJsonError(w, http.StatusUnsupportedMediaType, errors.New("send a JSON request"))
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	decoder.DisallowUnknownFields()
	if decoder.Decode(input) != nil || decoder.Decode(new(any)) != io.EOF {
		utils.WriteJsonError(w, http.StatusBadRequest, errors.New("invalid JSON request"))
		return false
	}
	return true
}

func readPositive(w http.ResponseWriter, value string, field string) (int64, bool) {
	number, err := strconv.ParseInt(value, 10, 64)
	if err != nil || number <= 0 {
		utils.WriteJsonError(w, http.StatusBadRequest, fmt.Errorf("invalid %s", field))
		return 0, false
	}
	return number, true
}

func readCursor(w http.ResponseWriter, r *http.Request) (int64, bool) {
	cursor := r.URL.Query().Get("before")
	if cursor == "" {
		return 0, true
	}
	return readPositive(w, cursor, "page cursor")
}

func respond(w http.ResponseWriter, status int, value any, err error) {
	var invalid forms.AnswerErrors
	var blocked eligibilityError
	switch {
	case err == nil:
		utils.WriteJson(w, status, value)
	case errors.Is(err, pgx.ErrNoRows):
		utils.WriteJsonError(w, http.StatusNotFound, errors.New("job opportunity not found"))
	case errors.Is(err, access.ErrDenied):
		utils.WriteJsonError(w, http.StatusForbidden, err)
	case errors.Is(err, errConflict), errors.Is(err, errApplicationDetailsChanged):
		utils.WriteAPIError(w, http.StatusConflict, "job_changed", err, nil)
	case errors.As(err, &blocked):
		utils.WriteAPIError(w, http.StatusForbidden, "ineligible", blocked, nil)
	case errors.Is(err, errApplicationsClosed):
		utils.WriteAPIError(w, http.StatusConflict, "applications_closed", err, nil)
	case errors.Is(err, errResumeUnavailable):
		utils.WriteAPIError(w, http.StatusConflict, "resume_unavailable", err, nil)
	case errors.Is(err, errApplicationFormChanged):
		utils.WriteAPIError(w, http.StatusConflict, "version_changed", err, nil)
	case errors.Is(err, errNoApplicationUpdate):
		utils.WriteAPIError(w, http.StatusConflict, "no_application_update", err, nil)
	case errors.As(err, &invalid):
		utils.WriteAPIError(w, http.StatusUnprocessableEntity, "invalid_answers", invalid, invalid)
	case errors.Is(err, errInvalidMedia), errors.Is(err, errInvalidAudience), errors.Is(err, errIncompleteDraft), errors.Is(err, errInvalidApplicationForm):
		utils.WriteJsonError(w, http.StatusBadRequest, err)
	default:
		var databaseError interface{ SQLState() string }
		if errors.As(err, &databaseError) {
			slog.Error("Job operation failed", "sqlstate", databaseError.SQLState())
		}
		utils.WriteJsonError(w, http.StatusInternalServerError, errors.New("could not complete the job operation"))
	}
}

func (h handler) create(w http.ResponseWriter, r *http.Request) {
	var input struct {
		draft
		Audience *audience `json:"audience"`
	}
	if !readInputWithLimit(w, r, &input, 12<<20) {
		return
	}
	if err := validateAttachments(input.Attachments); err != nil {
		respond(w, 0, nil, err)
		return
	}
	if err := input.normalize(h.availableSources(r)); err != nil {
		utils.WriteJsonError(w, http.StatusBadRequest, err)
		return
	}
	if input.Audience != nil {
		if err := input.Audience.normalize(); err != nil {
			utils.WriteJsonError(w, http.StatusBadRequest, err)
			return
		}
	}
	var result adminOpportunity
	session, _ := middlewares.Session(r.Context())
	err := h.access.ChangeWithPermission(r.Context(), session, access.PublishJobs, func(tx pgx.Tx) error {
		var err error
		result, err = createDraft(r.Context(), tx, input.draft, session)
		if err == nil {
			err = storeAttachments(r.Context(), tx, &result, input.Attachments)
		}
		if err == nil && input.Audience != nil {
			result, err = publish(r.Context(), tx, result.ID, result.Revision, *input.Audience, session)
		}
		return err
	})
	if err == nil {
		w.Header().Set("Location", fmt.Sprintf("%s/%d", adminPath, result.ID))
	}
	respond(w, http.StatusCreated, result, err)
}

func (h handler) update(w http.ResponseWriter, r *http.Request) {
	id, ok := readPositive(w, r.PathValue("id"), "job ID")
	if !ok {
		return
	}
	var input struct {
		Revision int `json:"revision"`
		draft
	}
	if !readInputWithLimit(w, r, &input, 12<<20) || !validRevision(w, input.Revision) {
		return
	}
	if err := validateAttachments(input.Attachments); err != nil {
		respond(w, 0, nil, err)
		return
	}
	if err := input.draft.normalize(h.availableSources(r)); err != nil {
		utils.WriteJsonError(w, http.StatusBadRequest, err)
		return
	}
	var result adminOpportunity
	session, _ := middlewares.Session(r.Context())
	err := h.access.ChangeWithPermission(r.Context(), session, access.PublishJobs, func(tx pgx.Tx) error {
		var err error
		result, err = updateDraft(r.Context(), tx, id, input.Revision, input.draft)
		if err == nil {
			err = storeAttachments(r.Context(), tx, &result, input.Attachments)
		}
		return err
	})
	respond(w, http.StatusOK, result, err)
}

func (h handler) publish(w http.ResponseWriter, r *http.Request) {
	id, ok := readPositive(w, r.PathValue("id"), "job ID")
	if !ok {
		return
	}
	var input struct {
		Revision int      `json:"revision"`
		Audience audience `json:"audience"`
	}
	if !readInput(w, r, &input) || !validRevision(w, input.Revision) {
		return
	}
	if err := input.Audience.normalize(); err != nil {
		utils.WriteJsonError(w, http.StatusBadRequest, err)
		return
	}
	var result adminOpportunity
	session, _ := middlewares.Session(r.Context())
	err := h.access.ChangeWithPermission(r.Context(), session, access.PublishJobs, func(tx pgx.Tx) error {
		var err error
		result, err = publish(r.Context(), tx, id, input.Revision, input.Audience, session)
		return err
	})
	respond(w, http.StatusOK, result, err)
}

func validRevision(w http.ResponseWriter, revision int) bool {
	if revision > 0 {
		return true
	}
	utils.WriteJsonError(w, http.StatusBadRequest, errors.New("a job revision is required"))
	return false
}

func (h handler) adminGet(w http.ResponseWriter, r *http.Request) {
	id, ok := readPositive(w, r.PathValue("id"), "job ID")
	if !ok {
		return
	}
	item, err := scanAdmin(h.db.QueryRow(r.Context(), "SELECT "+adminColumns+" FROM job_opportunities j WHERE j.id=$1 AND j.deleted_at IS NULL", id))
	respond(w, http.StatusOK, item, err)
}

func (h handler) adminList(w http.ResponseWriter, r *http.Request) {
	canPublish := middlewares.HasPermission(r.Context(), access.PublishJobs)
	if !canPublish && !middlewares.HasPermission(r.Context(), access.ViewApplicants) {
		respond(w, http.StatusForbidden, nil, access.ErrDenied)
		return
	}
	cursor, ok := readCursor(w, r)
	if !ok {
		return
	}
	rows, err := h.db.Query(r.Context(), "SELECT "+adminColumns+` FROM job_opportunities j
		WHERE j.deleted_at IS NULL AND ($1::bigint=0 OR j.id<$1) AND ($3 OR (`+publishedOpportunitySQL+`))
		ORDER BY j.id DESC LIMIT $2`, cursor, pageSize+1, canPublish)
	var result page[adminOpportunity]
	if err == nil {
		result.Items, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (adminOpportunity, error) { return scanAdmin(row) })
		if !canPublish {
			for i := range result.Items {
				result.Items[i].Snapshot = nil
			}
		}
		if len(result.Items) > pageSize {
			result.Items = result.Items[:pageSize]
			result.NextBefore = result.Items[pageSize-1].ID
		}
	}
	respond(w, http.StatusOK, result, err)
}

func (h handler) audienceRoles(w http.ResponseWriter, r *http.Request) {
	rows, err := h.db.Query(r.Context(), "SELECT id, key, name FROM access_roles ORDER BY name, id")
	var roles []access.RoleChoice
	if err == nil {
		roles, err = pgx.CollectRows(rows, pgx.RowToStructByPos[access.RoleChoice])
	}
	respond(w, http.StatusOK, roles, err)
}

func (h handler) audiencePreview(w http.ResponseWriter, r *http.Request) {
	var target audience
	if !readInput(w, r, &target) {
		return
	}
	if err := target.normalize(); err != nil {
		respond(w, http.StatusOK, nil, err)
		return
	}
	var result struct {
		RecipientCount int64 `json:"recipientCount"`
	}
	sql, args, _, err := target.recipients(r.Context(), h.db)
	if err != nil {
		respond(w, 200, nil, err)
		return
	}
	var roleCount int
	err = h.db.QueryRow(r.Context(), `
		SELECT (SELECT count(*) FROM access_roles WHERE id=ANY($2::bigint[])),
		       (SELECT count(*) FROM (`+sql+`) recipients)
	`, args...).Scan(&roleCount, &result.RecipientCount)
	if err == nil && roleCount != len(target.RoleIDs) {
		err = errInvalidAudience
	}
	respond(w, http.StatusOK, result, err)
}

func (h handler) feed(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	cursor, ok := readCursor(w, r)
	if !ok {
		return
	}
	session, _ := middlewares.Session(r.Context())
	search := strings.TrimSpace(r.URL.Query().Get("q"))
	rows, err := h.db.Query(r.Context(), selectDelivered+
		` AND ($2::bigint=0 OR d.job_id<$2)
		  AND ($4='' OR strpos(lower(j.title), lower($4))>0 OR strpos(lower(j.company), lower($4))>0)
		  ORDER BY d.job_id DESC LIMIT $3`, session.Id, cursor, pageSize+1, search)
	var result page[deliveredOpportunity]
	if err == nil {
		result.Items, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (deliveredOpportunity, error) { return scanDelivered(row) })
		if len(result.Items) > pageSize {
			result.Items = result.Items[:pageSize]
			result.NextBefore = result.Items[pageSize-1].ID
		}
	}
	respond(w, http.StatusOK, result, err)
}

func (h handler) delivered(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id, ok := readPositive(w, r.PathValue("id"), "job ID")
	if !ok {
		return
	}
	session, _ := middlewares.Session(r.Context())
	item, err := scanDelivered(h.db.QueryRow(r.Context(), selectDelivered+" AND d.job_id=$2", session.Id, id))
	respond(w, http.StatusOK, item, err)
}

// Only return content, never audience configuration or applicant data.
func (h handler) myPosts(w http.ResponseWriter, r *http.Request) {
	cursor, ok := readCursor(w, r)
	if !ok {
		return
	}
	session, _ := middlewares.Session(r.Context())
	rows, err := h.db.Query(r.Context(), "SELECT "+visibleColumns+` FROM job_opportunities j
        WHERE j.deleted_at IS NULL AND j.creator_type=$1 AND j.creator_id=$2 AND ($3::bigint=0 OR j.id<$3)
        ORDER BY j.id DESC LIMIT $4`, session.Type, session.Id, cursor, pageSize+1)
	var result page[opportunity]
	if err == nil {
		result.Items, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (opportunity, error) {
			var post opportunity
			err := row.Scan(post.destinations()...)
			return post, err
		})
		if len(result.Items) > pageSize {
			result.Items = result.Items[:pageSize]
			result.NextBefore = result.Items[pageSize-1].ID
		}
	}
	respond(w, http.StatusOK, result, err)
}

func (h handler) deletePost(manageAll bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := readPositive(w, r.PathValue("id"), "post ID")
		if !ok {
			return
		}
		ctx := r.Context()
		session, _ := middlewares.Session(ctx)

		remove := func(tx pgx.Tx) error {
			tag, err := tx.Exec(ctx, `UPDATE job_opportunities SET deleted_at=clock_timestamp()
            WHERE id=$1 AND deleted_at IS NULL AND ($2 OR (creator_type=$3 AND creator_id=$4))`, id, manageAll, session.Type, session.Id)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return pgx.ErrNoRows
			}
			if _, err := tx.Exec(ctx, "DELETE FROM post_media WHERE job_id=$1", id); err != nil {
				return err
			}
			return access.Audit(ctx, tx, session, "job.deleted", map[string]any{"jobId": id})
		}
		var err error
		if manageAll {
			err = h.access.ChangeWithPermission(ctx, session, access.PublishJobs, remove)
		} else {
			err = pgx.BeginFunc(ctx, h.db, remove)
		}
		if err != nil {
			respond(w, 0, nil, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
