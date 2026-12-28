package jobs

import (
	"errors"
	"github.com/SufyaanKhateeb/college-placement-app-api/middlewares"
	"github.com/SufyaanKhateeb/college-placement-app-api/utils"
	"github.com/jackc/pgx/v5"
	"net/http"
	"strings"
)

func (h handler) referral(w http.ResponseWriter, r *http.Request) {
	id, ok := readPositive(w, r.PathValue("id"), "job")
	if !ok {
		return
	}
	ctx := r.Context()
	s, _ := middlewares.Session(ctx)
	if s.IsAdmin() {
		utils.WriteJsonError(w, 403, errors.New("staff preview"))
		return
	}
	var destination string
	err := h.db.QueryRow(ctx, `SELECT j.employer_url`+deliveredJobs+` AND j.id=$2 AND j.employer_url<>'' AND `+acceptsApplicationsSQL+` AND (`+eligibilitySQL+`)=''`, s.Id, id).Scan(&destination)
	if err != nil {
		respond(w, 200, nil, err)
		return
	}
	// A referral authorizes navigation. It creates no application or verification.
	_, _ = h.db.Exec(ctx, "SELECT record_activity($1,$2,'external_redirect','server')", s.Id, id)
	utils.WriteJson(w, 200, map[string]string{"destination": destination})
}
func (h handler) claim(w http.ResponseWriter, r *http.Request) {
	id, ok := readPositive(w, r.PathValue("id"), "job")
	if !ok {
		return
	}
	ctx := r.Context()
	s, _ := middlewares.Session(ctx)
	staff := strings.HasPrefix(r.URL.Path, "/api/v1/admin/")
	uid := s.Id
	var in struct {
		User      int    `json:"userId"`
		Submitted *bool  `json:"submitted"`
		Reference string `json:"reference"`
	}
	var verifier, kind, ref any
	if r.Method == http.MethodPut {
		if !readInput(w, r, &in) {
			return
		}
		if in.Submitted == nil || (!staff && (in.User != 0 || in.Reference != "" || s.IsAdmin())) || staff && (in.User <= 0 || strings.TrimSpace(in.Reference) == "" || len(in.Reference) > 160) {
			utils.WriteJsonError(w, 400, errors.New("invalid application evidence"))
			return
		}
		if staff {
			uid = in.User
			verifier = s.Id
			kind = s.Type
			ref = in.Reference
		}
	}
	var status string
	change := func(action func(pgx.Tx) error) error {
		if staff {
			return h.access.ChangeWithPermission(ctx, s, "applications.verify", action)
		}
		return pgx.BeginFunc(ctx, h.db, action)
	}
	err := change(func(tx pgx.Tx) error {
		var eligible bool
		query := "SELECT (" + eligibilitySQL + ")=''" + deliveredJobs + " AND j.id=$2 AND j.employer_url<>'' FOR UPDATE OF d"
		if err := tx.QueryRow(ctx, query, uid, id).Scan(&eligible); err != nil {
			return err
		}
		if in.Submitted != nil {
			if !staff && *in.Submitted && !eligible {
				return pgx.ErrNoRows
			}
			_, err := tx.Exec(ctx, `INSERT INTO external_evidence(user_id,job_id,submitted,verifier_type,verifier_id,reference)
 SELECT $1,$2,$3,$4,$5,$6 WHERE NOT EXISTS(SELECT FROM external_claims WHERE user_id=$1 AND job_id=$2 AND (verified AND $5::integer IS NULL OR submitted=$3 AND verified=($5::integer IS NOT NULL) AND $5 IS NULL))`, uid, id, *in.Submitted, kind, verifier, ref)
			if err != nil {
				return err
			}
		}
		return tx.QueryRow(ctx, `SELECT coalesce((SELECT CASE WHEN verified AND submitted THEN 'verified' WHEN verified THEN 'declined' WHEN submitted THEN 'reported' ELSE 'withdrawn' END FROM external_claims WHERE user_id=$1 AND job_id=$2),'unknown')`, uid, id).Scan(&status)
	})
	respond(w, 200, map[string]string{"status": status}, err)
}

func (h handler) externalReview(w http.ResponseWriter, r *http.Request) {
	id, ok := readPositive(w, r.PathValue("id"), "job")
	if !ok {
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(query) < 2 || len(query) > 100 {
		utils.WriteJsonError(w, 400, errors.New("enter 2 to 100 characters to find a recipient"))
		return
	}
	rows, err := h.db.Query(r.Context(), `
 SELECT d.user_id,concat_ws(' ',u.firstname,u.lastname),
 CASE WHEN c.verified AND c.submitted THEN 'verified'
 WHEN c.verified THEN 'declined' WHEN c.submitted THEN 'reported'
 WHEN c.submitted IS FALSE THEN 'withdrawn' ELSE 'unknown' END
 `+deliveredJoins+`
 LEFT JOIN external_claims c ON c.job_id=d.job_id AND c.user_id=d.user_id
 WHERE j.id=$1 AND j.employer_url<>'' AND `+deliveredEligibilitySQL+`
 AND strpos(lower(concat_ws(' ',u.firstname,u.lastname)),lower($2))>0
 ORDER BY u.firstname,u.lastname,d.user_id LIMIT 30`, id, query)
	if err != nil {
		respond(w, 200, nil, err)
		return
	}
	type recipient struct {
		ID     int    `json:"id"`
		Name   string `json:"name"`
		Status string `json:"status"`
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[recipient])
	if items == nil {
		items = []recipient{}
	}
	respond(w, 200, items, err)
}
