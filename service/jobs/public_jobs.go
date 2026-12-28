package jobs

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SufyaanKhateeb/college-placement-app-api/middlewares"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/access"
	"github.com/SufyaanKhateeb/college-placement-app-api/utils"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const publicJobsPath = "/api/v1/public/jobs"
const adminPublicVisibilityPath = adminPath + "/{id}/public-visibility"

var publicJobSlug = regexp.MustCompile("^[a-f0-9]{32}$")

type publicJob struct {
	ID                int64      `json:"id"`
	Slug              string     `json:"slug"`
	EmployerID        int64      `json:"employerId"`
	CompanyName       string     `json:"companyName"`
	Title             string     `json:"title"`
	Description       string     `json:"description"`
	Requirements      string     `json:"requirements"`
	Location          string     `json:"location"`
	ClosesAt          *time.Time `json:"closesAt,omitempty"`
	ApplicationAccess string     `json:"applicationAccess"`
}

const publicJobColumns = "p.id,p.slug,g.employer_id,p.company_name,p.title,p.description,p.requirements,p.location,p.closes_at,p.application_access"
const publicJobOpen = "p.withdrawn_at IS NULL AND g.revoked_at IS NULL AND (p.closes_at IS NULL OR p.closes_at > statement_timestamp())"
const publicJobSource = " FROM public_jobs p JOIN public_job_publisher_grants g ON g.id=p.grant_id "
const readPublicJobs = "SELECT " + publicJobColumns + publicJobSource + "WHERE " + publicJobOpen

func registerPublicJobRoutes(mux *http.ServeMux, db *pgxpool.Pool) {
	browse := publicJobBrowse{db: db}
	mux.HandleFunc("GET "+publicJobsPath, browse.list)
	mux.HandleFunc("GET "+publicJobsPath+"/{slug}", browse.detail)
}

type publicJobBrowse struct {
	db *pgxpool.Pool
}

func setPublicJobHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex, noarchive")
}

func (h publicJobBrowse) list(w http.ResponseWriter, r *http.Request) {
	setPublicJobHeaders(w)
	before, ok := readCursor(w, r)
	if !ok {
		return
	}
	query := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	if utf8.RuneCountInString(query) > 160 || strings.ContainsRune(query, 0) {
		utils.WriteJsonError(w, http.StatusBadRequest, errors.New("invalid job search"))
		return
	}
	rows, err := h.db.Query(r.Context(), readPublicJobs+`
		AND ($1::bigint=0 OR p.id<$1)
		AND ($2='' OR strpos(lower(concat_ws(' ',p.title,p.company_name,p.location)), $2)>0)
		ORDER BY p.id DESC LIMIT $3`, before, query, pageSize+1)
	var result page[publicJob]
	if err == nil {
		result.Items, err = pgx.CollectRows(rows, pgx.RowToStructByPos[publicJob])
		if len(result.Items) > pageSize {
			result.Items = result.Items[:pageSize]
			result.NextBefore = result.Items[pageSize-1].ID
		}
	}
	respond(w, http.StatusOK, result, err)
}

func (h publicJobBrowse) detail(w http.ResponseWriter, r *http.Request) {
	setPublicJobHeaders(w)
	slug := r.PathValue("slug")
	if !publicJobSlug.MatchString(slug) {
		respond(w, 0, nil, pgx.ErrNoRows)
		return
	}
	rows, err := h.db.Query(r.Context(), readPublicJobs+" AND p.slug=$1", slug)
	if err != nil {
		respond(w, 0, nil, err)
		return
	}
	job, err := pgx.CollectOneRow(rows, pgx.RowToStructByPos[publicJob])
	respond(w, http.StatusOK, job, err)
}

type visibilityInput struct {
	Confirmed         bool   `json:"confirmed"`
	ApplicationAccess string `json:"applicationAccess"`
	Description       string `json:"description"`
	Requirements      string `json:"requirements"`
}

type publicVisibility struct {
	Slug              string `json:"slug"`
	Visible           bool   `json:"visible"`
	ApplicationAccess string `json:"applicationAccess"`
	Description       string `json:"description"`
	Requirements      string `json:"requirements"`
}

func (h handler) getPublicVisibility(w http.ResponseWriter, r *http.Request) {
	setPublicJobHeaders(w)
	id, ok := readPositive(w, r.PathValue("id"), "post ID")
	if !ok {
		return
	}
	var result publicVisibility
	err := h.db.QueryRow(r.Context(), `SELECT COALESCE(p.slug,''), COALESCE(`+publicJobOpen+`,false) AND p.id IS NOT NULL,
        COALESCE(p.application_access,''), COALESCE(p.description,''), COALESCE(p.requirements,'')
        FROM job_opportunities j LEFT JOIN public_jobs p ON p.job_id=j.id
        LEFT JOIN public_job_publisher_grants g ON g.id=p.grant_id
        WHERE j.id=$1 AND j.deleted_at IS NULL AND j.published_at IS NOT NULL AND j.post_kind='job'`, id).
		Scan(&result.Slug, &result.Visible, &result.ApplicationAccess, &result.Description, &result.Requirements)
	respond(w, http.StatusOK, result, err)
}

func (h handler) writePublicVisibility(w http.ResponseWriter, r *http.Request) {
	setPublicJobHeaders(w)
	id, ok := readPositive(w, r.PathValue("id"), "post ID")
	if !ok {
		return
	}
	visible := r.Method == http.MethodPut
	var input visibilityInput
	if visible {
		if !readInputWithLimit(w, r, &input, 80<<10) {
			return
		}
		input.Description = strings.TrimSpace(input.Description)
		input.Requirements = strings.TrimSpace(input.Requirements)
		if !input.Confirmed || (input.ApplicationAccess != "college_only" && input.ApplicationAccess != "independent_allowed") ||
			input.Description == "" || utf8.RuneCountInString(input.Description) > 10000 || strings.ContainsRune(input.Description, 0) ||
			utf8.RuneCountInString(input.Requirements) > 5000 || strings.ContainsRune(input.Requirements, 0) {
			utils.WriteJsonError(w, http.StatusBadRequest, errors.New("confirm public visibility, add a public description, and select application access"))
			return
		}
	}
	ctx := r.Context()
	viewer, _ := middlewares.Session(ctx)
	var slug string
	err := h.access.ChangeWithPermission(ctx, viewer, access.PublishJobs, func(tx pgx.Tx) error {
		var locked int64
		if err := tx.QueryRow(ctx, `SELECT id FROM job_opportunities WHERE id=$1 AND deleted_at IS NULL
            AND published_at IS NOT NULL AND post_kind='job' FOR UPDATE`, id).Scan(&locked); err != nil {
			return err
		}
		if visible {
			// Match a verified grant for this specific account and source job.
			// An independent listing must have no private academic requirements.
			err := tx.QueryRow(ctx, `INSERT INTO public_jobs AS p (job_id,grant_id,company_name,title,location,closes_at,application_access,description,requirements)
                SELECT j.id,g.id,e.name,j.title,j.location,j.deadline,$4,$5,$6
                FROM job_opportunities j JOIN public_job_publisher_grants g ON g.job_id=j.id
                JOIN public_employers e ON e.id=g.employer_id
                WHERE j.id=$1 AND g.account_type=$2 AND g.account_id=$3 AND g.revoked_at IS NULL
                  AND (j.deadline IS NULL OR j.deadline>statement_timestamp())
                  AND ($4='college_only' OR j.academic_source='')
                ON CONFLICT (job_id) DO UPDATE SET grant_id=EXCLUDED.grant_id, company_name=EXCLUDED.company_name,
                    title=EXCLUDED.title, location=EXCLUDED.location, closes_at=EXCLUDED.closes_at,
                    application_access=EXCLUDED.application_access, description=EXCLUDED.description, requirements=EXCLUDED.requirements, withdrawn_at=NULL
                RETURNING p.slug`, id, viewer.Type, viewer.Id, input.ApplicationAccess, input.Description, input.Requirements).Scan(&slug)
			if errors.Is(err, pgx.ErrNoRows) {
				return eligibilityError("Public publishing requires a verified publisher grant, an open job and compatible application rules.")
			}
			if err != nil {
				return err
			}
		} else if _, err := tx.Exec(ctx, "UPDATE public_jobs SET withdrawn_at=clock_timestamp() WHERE job_id=$1 AND withdrawn_at IS NULL", id); err != nil {
			return err
		}
		return access.Audit(ctx, tx, viewer, "job.public_visibility_changed", map[string]any{"jobId": id, "visible": visible, "applicationAccess": input.ApplicationAccess})
	})
	if err != nil {
		respond(w, 0, nil, err)
		return
	}
	if !visible {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	respond(w, http.StatusOK, publicVisibility{Slug: slug, Visible: true, ApplicationAccess: input.ApplicationAccess, Description: input.Description, Requirements: input.Requirements}, nil)
}
