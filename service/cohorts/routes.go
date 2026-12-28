package cohorts

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SufyaanKhateeb/college-placement-app-api/middlewares"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/access"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/workspace"
	"github.com/SufyaanKhateeb/college-placement-app-api/types"
	"github.com/SufyaanKhateeb/college-placement-app-api/utils"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const path = "/api/v1/admin/cohorts"
const permission = "placements.manage"

type handler struct {
	store  access.Store
	origin string
}

func RegisterRoutes(mux *http.ServeMux, db *pgxpool.Pool, auth types.AuthService, origin string) {
	h := handler{access.Store{DB: workspace.Pool(db)}, origin}
	guard := middlewares.Authenticate(auth, h.store.Resolve, types.RoleAdmin, permission)
	mux.Handle("GET "+path, guard(h.list))
	mux.Handle("POST "+path, guard(h.freeze))
	mux.Handle("GET "+path+"/{id}", guard(h.roster))
	mux.Handle("GET "+path+"/{id}/students/{user}", guard(h.history))
	mux.Handle("POST "+path+"/{id}/students/{user}", guard(h.record))
}

func (h handler) read(w http.ResponseWriter, r *http.Request, q string, args ...any) {
	w.Header().Set("Cache-Control", "private, no-store")
	var value json.RawMessage
	if err := h.store.DB.QueryRow(r.Context(), q, args...).Scan(&value); err != nil {
		failure(w, err)
		return
	}
	utils.WriteJson(w, 200, value)
}

func (h handler) list(w http.ResponseWriter, r *http.Request) {
	h.read(w, r, `SELECT jsonb_build_object(
 'sources',array(SELECT DISTINCT source FROM synced_student_records ORDER BY source),
 'cohorts',array(SELECT jsonb_build_object('id',id,'name',name,'year',graduation_year,'source',source,'frozenAt',frozen_at)
 FROM cohorts ORDER BY id DESC))`)
}

func param(r *http.Request, name string) int64 {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id < 1 {
		return 0
	}
	return id
}

func (h handler) roster(w http.ResponseWriter, r *http.Request) {
	params := r.URL.Query()
	after, _ := strconv.ParseInt(params.Get("after"), 10, 32)
	h.read(w, r, `SELECT jsonb_build_object('students',array(
 SELECT jsonb_build_object('id',s.user_id,'name',coalesce(nullif(concat_ws(' ',u.firstname,u.lastname),''),'Former member'),
 'email',u.email,'department',s.department,'year',s.graduation_year,'exclusion',s.exclusion,
 'status',s.status,'offers',s.offers,'acceptances',s.acceptances)
 FROM placement_students s LEFT JOIN workspace_users u ON u.id=s.user_id
 WHERE cohort_id=$1 AND s.user_id>$2 AND ($3='' OR status=$3)
 AND ($4='' OR strpos(lower(concat_ws(' ',u.firstname,u.lastname,u.email,s.department)),lower($4))>0)
 ORDER BY s.user_id LIMIT 51),
 'summary',(SELECT jsonb_build_object('placed',sum(placed),'unplaced',sum(unplaced),'unknown',sum(unknown),
 'excluded',sum(excluded),'offers',sum(offers),'acceptances',sum(acceptances),'offeredStudents',sum(offered_students))
 FROM placement_summary WHERE cohort_id=$1)) FROM cohorts WHERE id=$1`,
		param(r, "id"), after, params.Get("status"), strings.TrimSpace(params.Get("q")))
}

func (h handler) history(w http.ResponseWriter, r *http.Request) {
	h.read(w, r, `SELECT array_to_json(array(
 SELECT jsonb_build_object('id',id,'reference',reference,'state',state,'source',source,'evidence',evidence,
 'effectiveOn',effective_on,'verifiedAt',verified_at,'verifier',concat(verifier_type,' #',verifier_id),
 'previousId',previous_id,'reason',reason)
 FROM placement_outcomes WHERE cohort_id=$1 AND user_id=$2 ORDER BY id DESC))
 FROM cohort_members WHERE cohort_id=$1 AND user_id=$2`, param(r, "id"), param(r, "user"))
}

func (h handler) decode(w http.ResponseWriter, r *http.Request, out any) bool {
	if origin := r.Header.Get("Origin"); origin != "" && origin != h.origin {
		utils.WriteJsonError(w, 403, access.ErrDenied)
		return false
	}
	content, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20))
	d.DisallowUnknownFields()
	if content != "application/json" || d.Decode(out) != nil || d.Decode(&struct{}{}) != io.EOF {
		utils.WriteJsonError(w, 400, errors.New("invalid request or roster larger than 2 MB"))
		return false
	}
	return true
}

var errRoster = errors.New("use a non-empty source or unique workspace emails with valid roster details")
var errChange = errors.New("refresh the history before changing this outcome")
var errInvalid = errors.New("check the state, offer reference, date, evidence and reason")

func failure(w http.ResponseWriter, err error) {
	var pg *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		utils.WriteJsonError(w, 404, errors.New("student or cohort unavailable"))
	case errors.Is(err, errRoster), errors.Is(err, errInvalid):
		utils.WriteJsonError(w, 400, err)
	case errors.Is(err, errChange):
		utils.WriteJsonError(w, 409, err)
	case errors.Is(err, access.ErrDenied):
		utils.WriteJsonError(w, 403, err)
	case errors.As(err, &pg) && pg.Code == "23505":
		utils.WriteJsonError(w, 409, errors.New("duplicate cohort, student or revision"))
	default:
		slog.Error("placement operation failed", "error", err)
		utils.WriteJsonError(w, 500, errors.New("could not complete placement operation"))
	}
}

type rosterEntry struct {
	Email      string `json:"email"`
	Department string `json:"department"`
	Year       int    `json:"year"`
	Exclusion  string `json:"exclusion"`
}

func bounded(s string, max int) bool {
	return s != "" && utf8.RuneCountInString(s) <= max && !strings.ContainsRune(s, 0)
}

func (h handler) freeze(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name     string        `json:"name"`
		Year     int           `json:"year"`
		Source   string        `json:"source"`
		Students []rosterEntry `json:"students"`
	}
	if !h.decode(w, r, &input) {
		return
	}
	input.Name = strings.TrimSpace(input.Name)
	manual := input.Source == ""
	if !bounded(input.Name, 120) || input.Year < 1900 || input.Year > 2200 || manual != (len(input.Students) > 0) || len(input.Students) > 10000 {
		failure(w, errRoster)
		return
	}
	if manual {
		input.Source = "Manual roster"
		for i := range input.Students {
			e := &input.Students[i]
			e.Email = strings.ToLower(strings.TrimSpace(e.Email))
			e.Department = strings.TrimSpace(e.Department)
			e.Exclusion = strings.TrimSpace(e.Exclusion)
			if !bounded(e.Email, 320) || utf8.RuneCountInString(e.Department) > 200 || utf8.RuneCountInString(e.Exclusion) > 240 || (e.Year != 0 && (e.Year < 1900 || e.Year > 2200)) {
				failure(w, errRoster)
				return
			}
		}
	}
	ctx := r.Context()
	actor, _ := middlewares.Session(ctx)
	var id int64
	err := h.store.ChangeWithPermission(ctx, actor, permission, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `INSERT INTO cohorts(name,graduation_year,source,frozen_by_type,frozen_by_id)
 VALUES ($1,$2,$3,$4,$5) RETURNING id`, input.Name, input.Year, input.Source, actor.Type, actor.Id).Scan(&id)
		if err != nil {
			return err
		}
		var count int
		err = tx.QueryRow(ctx, `WITH entries AS (
 SELECT u.id AS user_id,x.department,nullif(x.year,0) AS year,x.exclusion
 FROM jsonb_to_recordset(coalesce(nullif($1::jsonb,'null'::jsonb),'[]'::jsonb)) x(email text,department text,year int,exclusion text)
 LEFT JOIN workspace_users u ON lower(u.email)=x.email WHERE $2
 UNION ALL
 SELECT u.id,s.attributes->>'department',
 CASE WHEN s.attributes->>'graduationYear' ~ '^[0-9]{4}$' THEN (s.attributes->>'graduationYear')::int END,''
 FROM synced_student_records s JOIN workspace_users u ON u.id=s.user_id WHERE NOT $2 AND s.source=$3
 ), frozen AS (
 INSERT INTO cohort_members(cohort_id,user_id,department,graduation_year,exclusion)
 SELECT $4,user_id,coalesce(nullif(trim(department),''),'Unknown'),year,
 CASE WHEN exclusion<>'' THEN exclusion WHEN year IS NULL THEN 'Missing graduation year'
 WHEN year<>$5 THEN 'Different graduation year' ELSE '' END FROM entries WHERE user_id IS NOT NULL
 RETURNING user_id)
 SELECT count(*) FROM frozen`, input.Students, manual, input.Source, id, input.Year).Scan(&count)
		if err != nil {
			return err
		}
		if count == 0 || (manual && count != len(input.Students)) {
			return errRoster
		}
		return access.Audit(ctx, tx, actor, "cohort.frozen", map[string]any{"cohortId": id, "count": count})
	})
	if err != nil {
		failure(w, err)
		return
	}
	utils.WriteJson(w, 201, map[string]int64{"id": id})
}

type outcome struct {
	Reference   string `json:"reference"`
	State       string `json:"state"`
	Source      string `json:"source"`
	Evidence    string `json:"evidence"`
	EffectiveOn string `json:"effectiveOn"`
	Reason      string `json:"reason"`
	PreviousID  int64  `json:"previousId"`
}

func (o *outcome) valid(now time.Time) bool {
	o.Reference = strings.TrimSpace(o.Reference)
	o.Source = strings.TrimSpace(o.Source)
	o.Evidence = strings.TrimSpace(o.Evidence)
	o.Reason = strings.TrimSpace(o.Reason)
	date, err := time.Parse(time.DateOnly, o.EffectiveOn)
	if err != nil || date.After(now) || date.Year() < 1900 || !bounded(o.Source, 160) || !bounded(o.Evidence, 500) || utf8.RuneCountInString(o.Reason) > 500 || o.PreviousID < 0 || (o.PreviousID > 0 && o.Reason == "") {
		return false
	}
	switch o.State {
	case "unplaced", "unknown":
		return o.Reference == ""
	case "withdrawn", "revoked":
		return o.PreviousID > 0 && bounded(o.Reference, 120)
	case "offered", "accepted":
		return bounded(o.Reference, 120)
	}
	return false
}

func (h handler) record(w http.ResponseWriter, r *http.Request) {
	var input outcome
	if !h.decode(w, r, &input) {
		return
	}
	if !input.valid(time.Now()) {
		failure(w, errInvalid)
		return
	}
	cohort, user := param(r, "id"), param(r, "user")
	ctx := r.Context()
	actor, _ := middlewares.Session(ctx)
	var id int64
	err := h.store.ChangeWithPermission(ctx, actor, permission, func(tx pgx.Tx) error {
		var previous int64
		err := tx.QueryRow(ctx, `SELECT coalesce((SELECT max(id) FROM placement_outcomes
 WHERE cohort_id=$1 AND user_id=$2 AND reference=$3),0)
 FROM cohort_members WHERE cohort_id=$1 AND user_id=$2 AND exclusion=''`, cohort, user, input.Reference).Scan(&previous)
		if err != nil {
			return err
		}
		if input.PreviousID != previous {
			return errChange
		}
		err = tx.QueryRow(ctx, `INSERT INTO placement_outcomes(cohort_id,user_id,reference,state,source,evidence,effective_on,verifier_type,verifier_id,previous_id,reason)
 VALUES($1,$2,$3,$4,$5,$6,$7::text::date,$8,$9,nullif($10::bigint,0),$11) RETURNING id`, cohort, user, input.Reference, input.State, input.Source, input.Evidence, input.EffectiveOn, actor.Type, actor.Id, previous, input.Reason).Scan(&id)
		if err != nil {
			return err
		}
		return access.Audit(ctx, tx, actor, "placement.recorded", map[string]any{"cohortId": cohort, "outcomeId": id, "previousId": previous})
	})
	if err != nil {
		failure(w, err)
		return
	}
	utils.WriteJson(w, 201, map[string]int64{"id": id})
}
