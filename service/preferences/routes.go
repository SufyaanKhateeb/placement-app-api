package preferences

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/SufyaanKhateeb/college-placement-app-api/middlewares"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/access"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/workspace"
	"github.com/SufyaanKhateeb/college-placement-app-api/types"
	"github.com/SufyaanKhateeb/college-placement-app-api/utils"
	"github.com/jackc/pgx/v5/pgxpool"
)

type preferences struct {
	OrganizationID int64  `json:"organizationId"`
	Alerts         bool   `json:"alerts"`
	ReducedMotion  bool   `json:"reducedMotion"`
	Roles          string `json:"roles"`
	Locations      string `json:"locations"`
	Remote         bool   `json:"remote"`
}
type settings struct {
	preferences
	Organization string `json:"organization"`
}

func valid(value string) bool {
	return utf8.RuneCountInString(value) <= 200 && strings.IndexFunc(value, unicode.IsControl) == -1
}

func RegisterRoutes(mux *http.ServeMux, pool *pgxpool.Pool, auth types.AuthService, origin string) {
	db := workspace.Pool(pool)
	user := middlewares.Authenticate(auth, access.Store{DB: db}.Resolve, types.RoleUser)
	failed := func(w http.ResponseWriter) { utils.WriteJsonError(w, 500, errors.New("could not access preferences")) }
	mux.Handle("GET /api/v1/preferences", user(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		session, _ := middlewares.Session(ctx)
		var out settings
		err := db.QueryRow(ctx, `
   SELECT m.organization_id,o.name,m.opportunity_alerts,coalesce(p.reduced_motion,false),
          coalesce(p.roles,''),coalesce(p.locations,''),coalesce(p.remote_ok,false)
     FROM organization_memberships m JOIN organizations o ON m.organization_id=o.id
     LEFT JOIN career_preferences p ON p.user_id=m.account_id
    WHERE m.account_type='user' AND m.account_id=$1 AND m.organization_id=$2 AND m.revoked_at IS NULL`,
			session.Id, workspace.ID(ctx)).Scan(&out.OrganizationID, &out.Organization, &out.Alerts, &out.ReducedMotion, &out.Roles, &out.Locations, &out.Remote)
		if err != nil {
			failed(w)
			return
		}
		utils.WriteJson(w, 200, out)
	}))
	mux.Handle("PUT /api/v1/preferences", user(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		session, _ := middlewares.Session(ctx)
		if from := r.Header.Get("Origin"); from != "" && from != origin {
			utils.WriteJsonError(w, 403, errors.New("untrusted request origin"))
			return
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
		decoder.DisallowUnknownFields()
		var in preferences
		if media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); media != "application/json" || decoder.Decode(&in) != nil || decoder.Decode(new(any)) != io.EOF || !valid(in.Roles) || !valid(in.Locations) || in.OrganizationID != workspace.ID(ctx) {
			utils.WriteJsonError(w, 400, errors.New("check your workspace and enter up to 200 characters per field"))
			return
		}
		in.Roles = strings.TrimSpace(in.Roles)
		in.Locations = strings.TrimSpace(in.Locations)
		tag, err := db.Exec(ctx, `
   WITH active AS (
    UPDATE organization_memberships SET opportunity_alerts=$3
     WHERE account_type='user' AND account_id=$1 AND organization_id=$2 AND revoked_at IS NULL
     RETURNING account_id
   )
   INSERT INTO career_preferences(user_id,reduced_motion,roles,locations,remote_ok)
   SELECT account_id,$4,$5,$6,$7 FROM active
   ON CONFLICT(user_id) DO UPDATE SET reduced_motion=excluded.reduced_motion,
      roles=excluded.roles,locations=excluded.locations,remote_ok=excluded.remote_ok`,
			session.Id, in.OrganizationID, in.Alerts, in.ReducedMotion, in.Roles, in.Locations, in.Remote)
		if err != nil || tag.RowsAffected() != 1 {
			failed(w)
			return
		}
		utils.WriteJson(w, 200, in)
	}))
}
