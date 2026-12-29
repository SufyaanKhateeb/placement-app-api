package organizations

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/mail"
	"os"
	"strconv"
	"strings"

	"github.com/SufyaanKhateeb/college-placement-app-api/middlewares"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/access"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/studentsync"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/workspace"
	"github.com/SufyaanKhateeb/college-placement-app-api/types"
	"github.com/SufyaanKhateeb/college-placement-app-api/utils"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const path = "/api/v1/organizations"

type handler struct {
	directory *pgxpool.Pool
	store     access.Store
	origin    string
	enabled   bool
}

func RegisterRoutes(mux *http.ServeMux, db *pgxpool.Pool, auth types.AuthService, origin string) {
	h := handler{db, access.Store{DB: workspace.Pool(db)}, origin, os.Getenv("PLACEMENT_ORGANIZATION_ONBOARDING") == "enabled"}
	identity := middlewares.Authenticate(auth, h.identity, "")
	manage := middlewares.Authenticate(auth, h.store.Resolve, types.RoleAdmin, access.ManageRoles)
	mux.Handle("GET "+path, identity(h.list))
	mux.Handle("POST "+path+"/{id}/accept", identity(h.write(h.accept)))
	mux.Handle("POST "+path+"/invitations", manage(h.write(h.invite)))
	mux.Handle("DELETE "+path+"/members/{id}", manage(h.write(h.remove)))
}

// The selected workspace may have just been revoked. Only directory operations
// run with identity alone. All management uses active workspace permissions.
func (h handler) identity(ctx context.Context, actor types.TokenInput) ([]string, error) {
	var id int
	err := h.directory.QueryRow(ctx, "SELECT account_id FROM access_accounts WHERE account_type=$1 AND account_id=$2", actor.Type, actor.Id).Scan(&id)
	return nil, err
}

type organization struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

const verifiedEmail = `SELECT v.email FROM verified_user_emails v JOIN app_user u ON u.id=v.user_id
 WHERE v.user_id=$2 AND v.email=lower(u.email) AND $1::text='user'`

func (h handler) list(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	actor, _ := middlewares.Session(r.Context())
	rows, err := h.directory.Query(r.Context(), `
 WITH mine AS (
 SELECT organization_id FROM organization_memberships WHERE account_type=$1 AND account_id=$2 AND revoked_at IS NULL
 ), offers AS (
 SELECT i.organization_id FROM organization_invitations i
 JOIN organization_memberships m ON m.organization_id=i.organization_id AND m.account_type=i.inviter_type
 AND m.account_id=i.inviter_id AND m.revoked_at IS NULL
 WHERE i.email=(`+verifiedEmail+`) AND i.expires_at>now()
 )
 SELECT id,name,id IN (SELECT organization_id FROM mine) FROM organizations
 WHERE id IN (SELECT organization_id FROM mine UNION SELECT organization_id FROM offers)
 ORDER BY lower(name),id`, actor.Type, actor.Id)
	if err != nil {
		failure(w, err)
		return
	}
	defer rows.Close()
	memberships, invitations := []organization{}, []organization{}
	for rows.Next() {
		var item organization
		var member bool
		if err := rows.Scan(&item.ID, &item.Name, &member); err != nil {
			failure(w, err)
			return
		}
		if member {
			memberships = append(memberships, item)
		} else {
			invitations = append(invitations, item)
		}
	}
	if err := rows.Err(); err != nil {
		failure(w, err)
		return
	}
	utils.WriteJson(w, 200, map[string]any{"memberships": memberships, "invitations": invitations, "onboarding": h.enabled})
}

func (h handler) write(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); origin != "" && origin != h.origin {
			utils.WriteJsonError(w, 403, errors.New("untrusted request origin"))
			return
		}
		if !h.enabled {
			utils.WriteJsonError(w, 403, errors.New("workspace changes are paused"))
			return
		}
		next(w, r)
	}
}

func normalizeEmail(raw string) string {
	email := strings.ToLower(strings.TrimSpace(raw))
	parsed, err := mail.ParseAddress(email)
	if err != nil || parsed.Address != email || len(email) > 320 {
		return ""
	}
	return email
}

func (h handler) invite(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Email    string `json:"email"`
		Withdraw bool   `json:"withdraw"`
	}
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if media != "application/json" || decoder.Decode(&input) != nil || decoder.Decode(&struct{}{}) != io.EOF || normalizeEmail(input.Email) == "" {
		utils.WriteJsonError(w, 400, errors.New("enter a valid email address"))
		return
	}
	email := normalizeEmail(input.Email)
	ctx := r.Context()
	actor, _ := middlewares.Session(ctx)
	err := h.store.ChangeWithPermission(ctx, actor, access.ManageRoles, func(tx pgx.Tx) error {
		org := workspace.ID(ctx)
		_, err := tx.Exec(ctx, "DELETE FROM organization_invitations WHERE organization_id=$1 AND (expires_at<=now() OR email=$2)", org, email)
		if err != nil {
			return err
		}
		action := "organization.invitation.withdrawn"
		if !input.Withdraw {
			result, err := tx.Exec(ctx, `INSERT INTO organization_invitations(organization_id,email,inviter_type,inviter_id,expires_at)
 SELECT $1,$2,$3,$4,now()+interval '7 days'
 WHERE (SELECT count(*) FROM organization_invitations WHERE organization_id=$1)<1000`, org, email, actor.Type, actor.Id)
			if err != nil {
				return err
			}
			if result.RowsAffected() == 0 {
				return errQuota
			}
			action = "organization.invitation.created"
		}
		return access.Audit(ctx, tx, actor, action, map[string]string{"email": email})
	})
	if err != nil {
		failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

var errQuota = errors.New("withdraw a pending invitation before adding another")
var errManager = errors.New("transfer role management and remove the role before ending membership")

func failure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		utils.WriteJsonError(w, 404, errors.New("membership or invitation no longer available"))
	case errors.Is(err, access.ErrDenied):
		utils.WriteJsonError(w, 403, errors.New("workspace access denied"))
	case errors.Is(err, errQuota), errors.Is(err, errManager):
		utils.WriteJsonError(w, 409, err)
	default:
		slog.Error("workspace operation failed", "error", err)
		utils.WriteJsonError(w, 500, errors.New("could not update workspaces"))
	}
}

func (h handler) accept(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	actor, _ := middlewares.Session(r.Context())
	if err != nil || id < 1 || actor.Type != types.RoleUser {
		failure(w, pgx.ErrNoRows)
		return
	}
	ctx := workspace.Scope(r.Context(), id)
	tx, err := h.store.DB.Begin(ctx)
	if err != nil {
		failure(w, err)
		return
	}
	defer tx.Rollback(ctx)
	if err := join(ctx, tx, actor, id); err != nil {
		failure(w, err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Serialize with role changes and withdrawal. Never inherit an inviter's grants.
func join(ctx context.Context, tx pgx.Tx, actor types.TokenInput, id int64) error {
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(21, 1)"); err != nil {
		return err
	}
	var email string
	err := tx.QueryRow(ctx, `DELETE FROM organization_invitations i USING workspace_accounts a
 WHERE i.organization_id=$3 AND i.email=(`+verifiedEmail+`) AND i.expires_at>clock_timestamp()
 AND a.account_type=i.inviter_type AND a.account_id=i.inviter_id
 AND 'roles.manage' IN (`+access.AccountPermissionsSQL("EXISTS (SELECT 1 FROM admin_memberships WHERE user_id=a.user_id)")+`)
 RETURNING i.email`, actor.Type, actor.Id, id).Scan(&email)
	if err != nil {
		return err
	}
	result, err := tx.Exec(ctx, `INSERT INTO organization_memberships(organization_id,account_type,account_id)
 VALUES($1,'user',$2) ON CONFLICT(organization_id,account_type,account_id)
 DO UPDATE SET revoked_at=NULL,joined_at=now() WHERE organization_memberships.revoked_at IS NOT NULL`, id, actor.Id)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	result, err = tx.Exec(ctx, `INSERT INTO access_assignments(account_type,account_id,role_id)
 SELECT 'user',$1,id FROM access_roles WHERE key='member' AND builtin`, actor.Id)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return errors.New("missing workspace member role")
	}
	// In multi-workspace installations verification can precede membership.
	if _, err := access.LockAccountEmail(ctx, tx, email); err != nil {
		return err
	}
	if err := studentsync.Claim(ctx, tx, actor.Id, email, id); err != nil {
		return err
	}
	return access.Audit(ctx, tx, actor, "organization.joined", map[string]any{"organizationId": id})
}

// Remove the workspace relationship only. Historical applications and global
// credentials remain. A later invitation must start with a clean grant set.
func (h handler) remove(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 32)
	if err != nil || id < 1 {
		failure(w, pgx.ErrNoRows)
		return
	}
	ctx := r.Context()
	actor, _ := middlewares.Session(ctx)
	if actor.Type == types.RoleUser && int64(actor.Id) == id {
		failure(w, errManager)
		return
	}
	err = h.store.ChangeWithPermission(ctx, actor, access.ManageRoles, func(tx pgx.Tx) error {
		var manager bool
		err := tx.QueryRow(ctx, `SELECT EXISTS(
 SELECT 1 FROM access_roles WHERE key='role-manager' AND id IN (
 SELECT role_id FROM access_assignments WHERE account_type='user' AND account_id=$1
 UNION ALL SELECT role_id FROM admin_membership_roles WHERE user_id=$1))`, id).Scan(&manager)
		if err != nil {
			return err
		}
		if manager {
			return errManager
		}
		org := workspace.ID(ctx)
		result, err := tx.Exec(ctx, `UPDATE organization_memberships SET revoked_at=clock_timestamp()
 WHERE organization_id=$1 AND account_type='user' AND account_id=$2 AND revoked_at IS NULL`, org, id)
		if err != nil {
			return err
		}
		if result.RowsAffected() == 0 {
			return pgx.ErrNoRows
		}
		for _, q := range []string{
			`DELETE FROM organization_invitations WHERE organization_id=active_organization_id()
 AND ((inviter_type='user' AND inviter_id=$1) OR email=(SELECT lower(email) FROM app_user WHERE id=$1))`,
			`DELETE FROM admin_invitations WHERE user_id=$1 OR (inviter_type='user' AND inviter_id=$1)
 OR email=(SELECT lower(email) FROM app_user WHERE id=$1)`,
			`DELETE FROM access_assignments WHERE account_type='user' AND account_id=$1`,
			`DELETE FROM admin_memberships WHERE user_id=$1`,
			`UPDATE form_verifications v SET access_role_revoked_at=clock_timestamp()
 FROM form_submissions s WHERE s.id=v.submission_id AND s.user_id=$1 AND v.access_role_revoked_at IS NULL`,
		} {
			if _, err := tx.Exec(ctx, q, id); err != nil {
				return err
			}
		}
		return access.Audit(ctx, tx, actor, "organization.removed", map[string]any{"accountType": "user", "accountId": id})
	})
	if err != nil {
		failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
