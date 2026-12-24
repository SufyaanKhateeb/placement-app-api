package notifications

import (
	"errors"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/workspace"
	"net/http"
	"strconv"
	"time"

	"github.com/SufyaanKhateeb/college-placement-app-api/middlewares"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/access"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/forms"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/jobs"
	"github.com/SufyaanKhateeb/college-placement-app-api/types"
	"github.com/SufyaanKhateeb/college-placement-app-api/utils"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const path = "/api/v1/notifications"
const pageSize = 30

type inbox struct {
	db     workspace.Database
	origin string
}

type notification struct {
	ID         int64      `json:"id"`
	Kind       string     `json:"kind"`
	OccurredAt time.Time  `json:"occurredAt"`
	ReadAt     *time.Time `json:"readAt"`
	Title      string     `json:"title"`
	Href       string     `json:"href"`
}

func RegisterRoutes(mux *http.ServeMux, db *pgxpool.Pool, auth types.AuthService, origin string) {
	h := inbox{db: workspace.Pool(db), origin: origin}
	session := middlewares.Authenticate(auth, (access.Store{DB: workspace.Pool(db)}).Resolve, "")
	mux.Handle("GET "+path, session(h.list))
	mux.Handle("GET "+path+"/unread", session(h.unread))
	mux.Handle("PATCH "+path+"/{id}/read", session(h.markRead))
}

const visible = `
	WITH recipient_notifications AS (
		SELECT * FROM notifications WHERE recipient_type=$1 AND recipient_id=$2
	), visible AS (` + jobs.InboxJobsSQL + ` UNION ALL ` + forms.InboxFormsSQL + `)
`

func viewer(r *http.Request) []any {
	ctx := r.Context()
	session, _ := middlewares.Session(ctx)
	return []any{
		session.Type, session.Id, middlewares.HasPermission(ctx, access.BrowseRestricted),
		session.IsAdmin(), middlewares.HasPermission(ctx, access.BrowseForms) && middlewares.HasPermission(ctx, access.OwnSubmissions),
		middlewares.HasPermission(ctx, access.ReviewSubmissions),
	}
}

func (h inbox) list(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var before int64
	if raw := r.URL.Query().Get("before"); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value <= 0 {
			utils.WriteJsonError(w, http.StatusBadRequest, errors.New("invalid notification cursor"))
			return
		}
		before = value
	}
	rows, err := h.db.Query(r.Context(), visible+`
		SELECT id, kind, occurred_at, read_at, title, href FROM visible
		WHERE $7::bigint=0 OR (occurred_at, id) < (
			SELECT occurred_at, id FROM recipient_notifications WHERE id=$7
		)
		ORDER BY occurred_at DESC, id DESC LIMIT $8
	`, append(viewer(r), before, pageSize+1)...)
	if err != nil {
		writeFailure(w)
		return
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[notification])
	if err != nil {
		writeFailure(w)
		return
	}
	result := struct {
		Items      []notification `json:"items"`
		NextBefore int64          `json:"nextBefore,omitempty"`
	}{Items: items}
	if len(items) > pageSize {
		result.Items = items[:pageSize]
		result.NextBefore = items[pageSize-1].ID
	}
	utils.WriteJson(w, http.StatusOK, result)
}

func (h inbox) unread(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var count int64
	err := h.db.QueryRow(r.Context(), visible+"SELECT count(*) FROM visible WHERE read_at IS NULL", viewer(r)...).Scan(&count)
	if err != nil {
		writeFailure(w)
		return
	}
	utils.WriteJson(w, http.StatusOK, map[string]int64{"count": count})
}

func (h inbox) markRead(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if origin := r.Header.Get("Origin"); origin != "" && origin != h.origin {
		utils.WriteJsonError(w, http.StatusForbidden, errors.New("untrusted request origin"))
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		utils.WriteJsonError(w, http.StatusBadRequest, errors.New("invalid notification ID"))
		return
	}
	result, err := h.db.Exec(r.Context(), visible+`
		UPDATE notifications SET read_at=COALESCE(read_at, statement_timestamp())
		WHERE id=(SELECT id FROM visible WHERE id=$7)
	`, append(viewer(r), id)...)
	if err != nil {
		writeFailure(w)
		return
	}
	if result.RowsAffected() == 0 {
		utils.WriteJsonError(w, http.StatusNotFound, errors.New("notification not found"))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writeFailure(w http.ResponseWriter) {
	utils.WriteJsonError(w, http.StatusInternalServerError, errors.New("could not load or update notifications"))
}
