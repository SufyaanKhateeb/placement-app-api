package studentsync

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/SufyaanKhateeb/college-placement-app-api/middlewares"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/access"
	"github.com/SufyaanKhateeb/college-placement-app-api/types"
	"github.com/SufyaanKhateeb/college-placement-app-api/utils"
	"github.com/jackc/pgx/v5/pgxpool"
)

const path = "/api/v1/admin/student-sync"
const schedulePath = "/api/v1/internal/student-sync"

type handler struct {
	db       *pgxpool.Pool
	origin   string
	settings Settings
}

func (settings Settings) RegisterRoutes(mux *http.ServeMux, db *pgxpool.Pool, auth types.AuthService, origin string) {
	h := handler{db: db, origin: origin, settings: settings}
	admin := middlewares.Authenticate(auth, (access.Store{DB: db}).Resolve, types.RoleAdmin, access.SyncStudents)
	mux.Handle("GET "+path, admin(h.list))
	mux.Handle("POST "+path+"/{source}", admin(h.manual))
	mux.HandleFunc("POST "+schedulePath+"/{source}", h.scheduled)
}

type sourceStatus struct {
	ID              string     `json:"id"`
	IntervalMinutes int        `json:"intervalMinutes"`
	Running         bool       `json:"running"`
	Latest          *runResult `json:"latest"`
}

func (h handler) list(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	items := make([]sourceStatus, len(h.settings.sources))
	if len(items) == 0 {
		utils.WriteJson(w, http.StatusOK, items)
		return
	}
	sourceIDs := make([]string, len(items))
	for i, source := range h.settings.sources {
		sourceIDs[i] = source.ID
	}
	rows, err := h.db.Query(r.Context(), `
		SELECT s.id, EXISTS (
		    SELECT 1 FROM pg_locks
		    WHERE locktype = 'advisory' AND granted AND objsubid = 2
		        AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
		        AND classid = $2::integer::oid AND objid = hashtext(s.id)::oid
		), r.trigger, r.started_at, r.finished_at, r.updated, r.unchanged, r.rejected, r.failure, r.issues
		FROM unnest($1::text[]) WITH ORDINALITY s(id, ordinal)
		LEFT JOIN LATERAL (
		    SELECT * FROM student_sync_runs WHERE source = s.id ORDER BY id DESC LIMIT 1
		) r ON true
		ORDER BY s.ordinal
	`, sourceIDs, lockNamespace)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load student sync status")
		return
	}
	defer rows.Close()
	for i := 0; rows.Next(); i++ {
		var trigger *string
		var startedAt, finishedAt *time.Time
		var updated, unchanged, rejected *int
		var result runResult
		item := &items[i]
		if err := rows.Scan(&item.ID, &item.Running, &trigger, &startedAt, &finishedAt,
			&updated, &unchanged, &rejected, &result.Failure, &result.Issues); err != nil {
			writeError(w, http.StatusInternalServerError, "could not load student sync status")
			return
		}
		item.IntervalMinutes = int(h.settings.sources[i].Interval.Minutes())
		if trigger != nil {
			result.Trigger, result.StartedAt, result.FinishedAt = *trigger, *startedAt, *finishedAt
			result.Updated, result.Unchanged, result.Rejected = *updated, *unchanged, *rejected
			result.Status = status(result)
			item.Latest = &result
		}
	}
	if rows.Err() != nil {
		writeError(w, http.StatusInternalServerError, "could not load student sync status")
		return
	}
	utils.WriteJson(w, http.StatusOK, items)
}

func (h handler) manual(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if origin := r.Header.Get("Origin"); origin != "" && origin != h.origin {
		writeError(w, http.StatusForbidden, "untrusted request origin")
		return
	}
	session, _ := middlewares.Session(r.Context())
	if session.Type != types.RoleAdmin {
		writeError(w, http.StatusForbidden, "insufficient permissions")
		return
	}
	h.run(w, r, &session.Id)
}

func (h handler) scheduled(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	provided, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	expectedHash := sha256.Sum256([]byte(h.settings.schedulerToken))
	providedHash := sha256.Sum256([]byte(provided))
	if len(h.settings.schedulerToken) < 32 || !ok || subtle.ConstantTimeCompare(expectedHash[:], providedHash[:]) != 1 {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	h.run(w, r, nil)
}

func (h handler) run(w http.ResponseWriter, r *http.Request, actor *int) {
	id := r.PathValue("source")
	index := slices.IndexFunc(h.settings.sources, func(s source) bool { return s.ID == id })
	if index < 0 {
		writeError(w, http.StatusNotFound, "student sync source not found")
		return
	}
	result, err := run(r.Context(), h.db, h.settings.sources[index], actor)
	switch {
	case errors.Is(err, errBusy) && actor != nil:
		writeError(w, http.StatusConflict, errBusy.Error())
	case errors.Is(err, errBusy), errors.Is(err, errNotDue):
		w.WriteHeader(http.StatusNoContent)
	case err != nil:
		slog.Error("Could not complete student sync", "source", id)
		writeError(w, http.StatusInternalServerError, "could not complete student sync")
	default:
		code := http.StatusOK
		if actor == nil && result.Status == "failed" {
			code = http.StatusBadGateway
			if result.Failure != nil && *result.Failure == "storage_failure" {
				code = http.StatusInternalServerError
			}
		}
		utils.WriteJson(w, code, result)
	}
}

func writeError(w http.ResponseWriter, code int, message string) {
	utils.WriteJsonError(w, code, errors.New(message))
}
