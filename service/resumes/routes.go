package resumes

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/SufyaanKhateeb/college-placement-app-api/middlewares"
	"github.com/SufyaanKhateeb/college-placement-app-api/types"
	"github.com/SufyaanKhateeb/college-placement-app-api/utils"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Version struct {
	ID      int64     `json:"id"`
	Name    string    `json:"name"`
	Kind    string    `json:"kind"`
	Created time.Time `json:"createdAt"`
	Default bool      `json:"isDefault"`
	Size    int       `json:"size"`
}
type File struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Content []byte `json:"content"`
}
type handler struct{ db *pgxpool.Pool }

func RegisterRoutes(mux *http.ServeMux, pool *pgxpool.Pool, auth types.AuthService, origin string, resolve middlewares.ResolvePermissions) {
	h := handler{pool}
	user := middlewares.Authenticate(auth, resolve, types.RoleUser)
	register := func(path string, next func(http.ResponseWriter, *http.Request, int, int64)) {
		mux.Handle(path, user(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "private, no-store")
			if from := r.Header.Get("Origin"); from != "" && from != origin {
				utils.WriteJsonError(w, http.StatusForbidden, errors.New("untrusted request origin"))
				return
			}
			session, _ := middlewares.Session(r.Context())
			var id int64
			if value := r.PathValue("id"); value != "" {
				n, err := strconv.ParseInt(value, 10, 64)
				if err != nil || n < 1 {
					send(w, nil, pgx.ErrNoRows)
					return
				}
				id = n
			}
			next(w, r, session.Id, id)
		}))
	}
	register("GET /api/v1/resumes", h.list)
	register("POST /api/v1/resumes", h.upload)
	register("POST /api/v1/resumes/{id}/preview", h.preview)
	register("PUT /api/v1/resumes/{id}/default", h.change)
	register("DELETE /api/v1/resumes/{id}", h.change)
}

var quota = errors.New("resume storage full. You can keep up to 10 active versions and save up to 100 versions in total")

func send(w http.ResponseWriter, v any, err error) {
	switch {
	case err == nil:
		utils.WriteJson(w, http.StatusOK, v)
	case errors.Is(err, pgx.ErrNoRows):
		utils.WriteJsonError(w, http.StatusNotFound, errors.New("resume unavailable"))
	case errors.Is(err, quota):
		utils.WriteJsonError(w, http.StatusConflict, err)
	default:
		utils.WriteJsonError(w, http.StatusInternalServerError, errors.New("could not access resume"))
	}
}
func (h handler) list(w http.ResponseWriter, r *http.Request, user int, _ int64) {
	rows, err := h.db.Query(r.Context(), `SELECT id,name,kind,created_at,is_default,octet_length(content)
  FROM resume_versions WHERE user_id=$1 AND removed_at IS NULL ORDER BY is_default DESC,id DESC`, user)
	if err != nil {
		send(w, nil, err)
		return
	}
	versions, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Version])
	send(w, versions, err)
}
func (h handler) preview(w http.ResponseWriter, r *http.Request, user int, id int64) {
	var f File
	err := h.db.QueryRow(r.Context(), `SELECT name,kind,content FROM resume_versions WHERE user_id=$1 AND id=$2 AND removed_at IS NULL`, user, id).Scan(&f.Name, &f.Kind, &f.Content)
	send(w, f, err)
}
func (h handler) upload(w http.ResponseWriter, r *http.Request, user int, _ int64) {
	ctx := r.Context()
	var in struct {
		Name    string
		Content []byte
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 3<<20))
	decoder.DisallowUnknownFields()
	if media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); media != "application/json" || decoder.Decode(&in) != nil || decoder.Decode(new(any)) != io.EOF {
		utils.WriteJsonError(w, http.StatusBadRequest, invalid)
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	kind, err := scan(ctx, in.Name, in.Content)
	if err != nil {
		if errors.Is(err, unavailable) {
			utils.WriteJsonError(w, http.StatusServiceUnavailable, err)
		} else {
			utils.WriteJsonError(w, http.StatusUnprocessableEntity, err)
		}
		return
	}
	var id int64
	err = pgx.BeginFunc(ctx, h.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT id FROM app_user WHERE id=$1 FOR NO KEY UPDATE", user); err != nil {
			return err
		}
		var full bool
		if err := tx.QueryRow(ctx, `SELECT count(*)>=100 OR count(*) FILTER(WHERE removed_at IS NULL)>=10 FROM resume_versions WHERE user_id=$1`, user).Scan(&full); err != nil {
			return err
		}
		if full {
			return quota
		}
		return tx.QueryRow(ctx, `INSERT INTO resume_versions(user_id,name,kind,content) VALUES ($1,$2,$3,$4) RETURNING id`, user, in.Name, kind, in.Content).Scan(&id)
	})
	send(w, map[string]int64{"id": id}, err)
}
func (h handler) change(w http.ResponseWriter, r *http.Request, user int, id int64) {
	ctx := r.Context()
	err := pgx.BeginFunc(ctx, h.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT id FROM app_user WHERE id=$1 FOR NO KEY UPDATE", user); err != nil {
			return err
		}
		set := "removed_at=now(),is_default=false"
		if r.Method == http.MethodPut {
			if _, err := tx.Exec(ctx, "UPDATE resume_versions SET is_default=false WHERE user_id=$1 AND is_default", user); err != nil {
				return err
			}
			set = "is_default=true"
		}
		tag, err := tx.Exec(ctx, "UPDATE resume_versions SET "+set+" WHERE user_id=$1 AND id=$2 AND removed_at IS NULL", user, id)
		if err == nil && tag.RowsAffected() != 1 {
			return pgx.ErrNoRows
		}
		return err
	})
	send(w, map[string]int64{"id": id}, err)
}
