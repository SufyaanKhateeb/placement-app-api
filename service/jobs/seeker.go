package jobs

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/SufyaanKhateeb/college-placement-app-api/middlewares"
	"github.com/SufyaanKhateeb/college-placement-app-api/utils"
	"github.com/jackc/pgx/v5"
)

const seekerPath = "/api/v1/seeker"
const personalizationEnabled = "COALESCE((SELECT personalized FROM seeker_recommendation_preferences WHERE user_id=$1),false)"

func (h handler) registerSeekerRoutes(mux *http.ServeMux, user func(http.HandlerFunc) http.Handler) {
	private := func(next http.HandlerFunc) http.Handler {
		return user(func(w http.ResponseWriter, r *http.Request) {
			setPublicJobHeaders(w)
			w.Header().Set("Cache-Control", "private, no-store")
			next(w, r)
		})
	}
	mux.Handle("GET "+seekerPath+"/jobs", private(h.seekerJobs))
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		mux.Handle(method+" "+seekerPath+"/saved/{id}", private(h.write(h.seekerSaved)))
		mux.Handle(method+" "+seekerPath+"/following/{id}", private(h.write(h.seekerFollowing)))
	}
	mux.Handle("PUT "+seekerPath+"/preferences", private(h.write(h.seekerPreferences)))
	mux.Handle("POST "+seekerPath+"/jobs/{slug}/resume-comparison", private(h.write(h.seekerCompare)))
}

type seekerJob struct {
	publicJob
	Saved     bool `json:"saved"`
	Following bool `json:"following"`
}

type seekerFeed struct {
	page[seekerJob]
	Personalized bool `json:"personalized"`
}

func (h handler) seekerJobs(w http.ResponseWriter, r *http.Request) {
	before, ok := readCursor(w, r)
	if !ok {
		return
	}
	params := r.URL.Query()
	q := strings.ToLower(strings.TrimSpace(params.Get("q")))
	location := strings.ToLower(strings.TrimSpace(params.Get("location")))
	filter := params.Get("filter")
	switch filter {
	case "", "saved", "following", "recommended":
	default:
		utils.WriteJsonError(w, http.StatusBadRequest, errors.New("unknown seeker feed filter"))
		return
	}
	if utf8.RuneCountInString(q) > 160 || utf8.RuneCountInString(location) > 160 || strings.ContainsRune(q, 0) || strings.ContainsRune(location, 0) {
		utils.WriteJsonError(w, http.StatusBadRequest, errors.New("enter a shorter search or location"))
		return
	}
	session, _ := middlewares.Session(r.Context())
	ctx := r.Context()
	var result seekerFeed
	if err := h.db.QueryRow(ctx, "SELECT "+personalizationEnabled, session.Id).Scan(&result.Personalized); err != nil {
		respond(w, 0, nil, err)
		return
	}
	rows, err := h.db.Query(ctx, "SELECT "+publicJobColumns+`, s.public_job_id IS NOT NULL, f.employer_id IS NOT NULL`+publicJobSource+`
		LEFT JOIN seeker_saved_jobs s ON s.user_id=$1 AND s.public_job_id=p.id
		LEFT JOIN seeker_followed_employers f ON f.user_id=$1 AND f.employer_id=g.employer_id
		WHERE `+publicJobOpen+`
		  AND ($2::bigint=0 OR p.id<$2)
		  AND ($3='' OR strpos(lower(concat_ws(' ',p.title,p.company_name,p.description)), $3)>0)
		  AND ($4='' OR strpos(lower(p.location), $4)>0)
		  AND ($5<>'saved' OR s.public_job_id IS NOT NULL)
		  AND ($5<>'following' OR f.employer_id IS NOT NULL)
		  AND ($5<>'recommended' OR (`+personalizationEnabled+` AND f.employer_id IS NOT NULL))
		ORDER BY p.id DESC LIMIT $6`, session.Id, before, q, location, filter, pageSize+1)
	if err == nil {
		result.Items, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (seekerJob, error) {
			var job seekerJob
			err := row.Scan(&job.ID, &job.Slug, &job.EmployerID, &job.CompanyName, &job.Title, &job.Description,
				&job.Requirements, &job.Location, &job.ClosesAt, &job.ApplicationAccess, &job.Saved, &job.Following)
			return job, err
		})
		if len(result.Items) > pageSize {
			result.Items = result.Items[:pageSize]
			result.NextBefore = result.Items[pageSize-1].ID
		}
	}
	respond(w, http.StatusOK, result, err)
}

func (h handler) seekerSaved(w http.ResponseWriter, r *http.Request) {
	h.changeSeekerMark(w, r, "seeker_saved_jobs", "public_job_id", "p.id")
}

func (h handler) seekerFollowing(w http.ResponseWriter, r *http.Request) {
	h.changeSeekerMark(w, r, "seeker_followed_employers", "employer_id", "g.employer_id")
}

func (h handler) changeSeekerMark(w http.ResponseWriter, r *http.Request, table, column, publicColumn string) {
	id, ok := readPositive(w, r.PathValue("id"), "listing or employer ID")
	if !ok {
		return
	}
	session, _ := middlewares.Session(r.Context())
	query := "DELETE FROM " + table + " WHERE user_id=$1 AND " + column + "=$2"
	if r.Method == http.MethodPut {
		query = "INSERT INTO " + table + " (user_id," + column + ") SELECT $1::integer,$2::bigint WHERE EXISTS (SELECT 1" +
			publicJobSource + "WHERE " + publicColumn + "=$2 AND " + publicJobOpen + ") ON CONFLICT DO NOTHING"
	}
	if _, err := h.db.Exec(r.Context(), query, session.Id, id); err != nil {
		respond(w, 0, nil, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handler) seekerPreferences(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Personalized *bool `json:"personalized"`
	}
	if !readInputWithLimit(w, r, &input, 1024) {
		return
	}
	if input.Personalized == nil {
		utils.WriteJsonError(w, http.StatusBadRequest, errors.New("choose whether to enable personalized recommendations"))
		return
	}
	session, _ := middlewares.Session(r.Context())
	_, err := h.db.Exec(r.Context(), `INSERT INTO seeker_recommendation_preferences (user_id,personalized)
		VALUES ($1,$2) ON CONFLICT (user_id) DO UPDATE SET personalized=EXCLUDED.personalized`, session.Id, *input.Personalized)
	if err != nil {
		respond(w, 0, nil, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type resumeComparison struct {
	Requirement string `json:"requirement"`
	Quote       string `json:"quote,omitempty"`
}

// Report literal phrases and their exact source lines. A mention is not a qualification.
func compareResume(requirements, text string) []resumeComparison {
	result := make([]resumeComparison, 0)
	sourceLines := strings.Split(text, "\n")
	for _, line := range strings.Split(requirements, "\n") {
		phrase := strings.TrimSpace(line)
		for _, bullet := range []string{"- ", "* ", "• "} {
			if trimmed, ok := strings.CutPrefix(phrase, bullet); ok {
				phrase = strings.TrimSpace(trimmed)
				break
			}
		}
		if phrase == "" {
			continue
		}
		evidence := resumeComparison{Requirement: phrase}
		pattern := regexp.MustCompile(`(?i)(^|[^\pL\pN])` + regexp.QuoteMeta(phrase) + `($|[^\pL\pN])`)
		for _, candidate := range sourceLines {
			// Keep citation output bounded and include only exact, complete source lines.
			if utf8.RuneCountInString(candidate) <= 400 && pattern.MatchString(candidate) {
				evidence.Quote = strings.TrimSuffix(candidate, "\r")
				break
			}
		}
		result = append(result, evidence)
		if len(result) == 50 {
			break
		}
	}
	return result
}

func (h handler) seekerCompare(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if !publicJobSlug.MatchString(slug) {
		respond(w, 0, nil, pgx.ErrNoRows)
		return
	}
	var input struct {
		ResumeID int64 `json:"resumeId"`
	}
	if !readInputWithLimit(w, r, &input, 1024) {
		return
	}
	session, _ := middlewares.Session(r.Context())
	var requirements, kind string
	var content []byte
	err := h.db.QueryRow(r.Context(), "SELECT p.requirements,v.kind,v.content"+publicJobSource+`
		JOIN resume_versions v ON v.id=$2 AND v.user_id=$3 AND v.removed_at IS NULL
		WHERE p.slug=$1 AND `+publicJobOpen, slug, input.ResumeID, session.Id).Scan(&requirements, &kind, &content)
	if err != nil {
		respond(w, 0, nil, err)
		return
	}
	if kind != "text" {
		utils.WriteJsonError(w, http.StatusUnprocessableEntity, errors.New("choose a TXT or Markdown version for this comparison"))
		return
	}
	respond(w, http.StatusOK, compareResume(requirements, string(content)), nil)
}
