package profiles

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"

	"github.com/SufyaanKhateeb/college-placement-app-api/middlewares"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/access"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/workspace"
	"github.com/SufyaanKhateeb/college-placement-app-api/types"
	"github.com/SufyaanKhateeb/college-placement-app-api/utils"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type handler struct {
	db     workspace.Database
	origin string
}

type edit struct {
	Revision             int      `json:"revision"`
	Document             document `json:"document"`
	SharedOrganizationID *int64   `json:"sharedOrganizationId"`
}
type editor struct {
	edit
	OrganizationID   *int64 `json:"organizationId"`
	OrganizationName string `json:"organizationName"`
}

func RegisterRoutes(mux *http.ServeMux, db *pgxpool.Pool, auth types.AuthService, origin string) {
	h := handler{workspace.Pool(db), origin}
	resolve := access.Store{DB: h.db}.Resolve
	owner := middlewares.Authenticate(auth, resolve, types.RoleUser)
	member := middlewares.Authenticate(auth, resolve, "")
	mux.Handle("GET /api/v1/profile", owner(h.mine))
	mux.Handle("PUT /api/v1/profile", owner(h.save))
	mux.Handle("POST /api/v1/profile/preview", owner(h.preview))
	mux.Handle("GET /api/v1/profiles/{userID}", member(h.shared))
}

func respond(w http.ResponseWriter, value any, err error) {
	switch {
	case err == nil:
		utils.WriteJson(w, http.StatusOK, value)
	case errors.Is(err, pgx.ErrNoRows):
		utils.WriteJsonError(w, http.StatusNotFound, errors.New("profile unavailable"))
	default:
		utils.WriteJsonError(w, http.StatusInternalServerError, errors.New("could not access profile"))
	}
}

func (h handler) mine(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	ctx := r.Context()
	session, _ := middlewares.Session(ctx)
	var out editor
	var name string
	var stored []byte
	err := h.db.QueryRow(ctx, `
        SELECT concat_ws(' ',u.firstname,u.lastname),coalesce(p.revision,0),p.document,
               p.shared_organization_id,o.id,coalesce(o.name,'')
          FROM app_user u
          LEFT JOIN user_profiles p ON p.user_id=u.id
          LEFT JOIN organization_memberships m ON m.account_type='user' AND m.account_id=u.id
               AND m.organization_id=$2 AND m.revoked_at IS NULL
          LEFT JOIN organizations o ON o.id=m.organization_id
         WHERE u.id=$1`, session.Id, workspace.ID(ctx)).Scan(&name, &out.Revision, &stored, &out.SharedOrganizationID, &out.OrganizationID, &out.OrganizationName)
	if err == nil && stored != nil {
		err = json.Unmarshal(stored, &out.Document)
	} else if err == nil {
		out.Document = document{showcase: showcase{DisplayName: name, Skills: []string{}, Projects: []project{}, Links: []link{}}}
	}
	respond(w, out, err)
}

func (h handler) shared(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	ctx := r.Context()
	session, _ := middlewares.Session(ctx)
	id, err := strconv.ParseInt(r.PathValue("userID"), 10, 32)
	if err != nil || id < 1 {
		respond(w, nil, pgx.ErrNoRows)
		return
	}
	// Require both active memberships even when the reader has admin rights.
	var doc document
	err = h.db.QueryRow(ctx, `
        SELECT p.document
        FROM user_profiles p
        JOIN organization_memberships author ON author.organization_id=p.shared_organization_id
            AND author.account_type='user' AND author.account_id=p.user_id AND author.revoked_at IS NULL
        JOIN organization_memberships reader ON reader.organization_id=p.shared_organization_id
            AND reader.account_type=$3 AND reader.account_id=$4 AND reader.revoked_at IS NULL
        WHERE p.user_id=$1 AND p.shared_organization_id=$2`, id, workspace.ID(ctx), session.Type, session.Id).Scan(&doc)
	if err != nil {
		respond(w, nil, err)
		return
	}
	shown, err := doc.prepare()
	respond(w, shown, err)
}

func (h handler) read(w http.ResponseWriter, r *http.Request, in *edit) (projection, bool) {
	w.Header().Set("Cache-Control", "private, no-store")
	if origin := r.Header.Get("Origin"); origin != "" && origin != h.origin {
		utils.WriteJsonError(w, http.StatusForbidden, errors.New("untrusted request origin"))
		return projection{}, false
	}
	if media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); media != "application/json" {
		utils.WriteJsonError(w, http.StatusUnsupportedMediaType, errors.New("send a JSON request"))
		return projection{}, false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
	decoder.DisallowUnknownFields()
	if decoder.Decode(in) != nil || decoder.Decode(new(any)) != io.EOF || in.Revision < 0 {
		utils.WriteJsonError(w, http.StatusBadRequest, errors.New("invalid profile request"))
		return projection{}, false
	}
	shown, err := in.Document.prepare()
	if err != nil {
		utils.WriteJsonError(w, http.StatusUnprocessableEntity, err)
		return projection{}, false
	}
	return shown, true
}

func (h handler) preview(w http.ResponseWriter, r *http.Request) {
	var in edit
	if shown, ok := h.read(w, r, &in); ok {
		respond(w, shown, nil)
	}
}

func (h handler) save(w http.ResponseWriter, r *http.Request) {
	var in edit
	if _, ok := h.read(w, r, &in); !ok {
		return
	}
	ctx := r.Context()
	session, _ := middlewares.Session(ctx)
	// The organization chosen in the editor must still match the active
	// workspace at write time. Saving privately never needs a membership.
	const target = `($3::bigint IS NULL OR EXISTS (
        SELECT 1 FROM organization_memberships
        WHERE account_type='user' AND account_id=$1 AND organization_id=$3
          AND organization_id=$4 AND revoked_at IS NULL
    ))`
	args := []any{session.Id, in.Document, in.SharedOrganizationID, workspace.ID(ctx)}
	query := `INSERT INTO user_profiles(user_id,document,shared_organization_id)
        SELECT $1,$2::jsonb,$3 WHERE ` + target + `
        ON CONFLICT DO NOTHING RETURNING revision`
	if in.Revision > 0 {
		query = `UPDATE user_profiles SET revision=revision+1,document=$2::jsonb,shared_organization_id=$3
            WHERE user_id=$1 AND revision=$5 AND ` + target + ` RETURNING revision`
		args = append(args, in.Revision)
	}
	err := h.db.QueryRow(ctx, query, args...).Scan(&in.Revision)
	if errors.Is(err, pgx.ErrNoRows) {
		utils.WriteJsonError(w, http.StatusConflict, errors.New("your profile or workspace has changed. Copy your edits and reload before saving"))
		return
	}
	respond(w, in, err)
}
