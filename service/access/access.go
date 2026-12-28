package access

import (
	"context"

	"github.com/SufyaanKhateeb/college-placement-app-api/service/workspace"
	"github.com/SufyaanKhateeb/college-placement-app-api/types"
	"github.com/jackc/pgx/v5"
)

const (
	BrowseForms       = "forms.browse"
	BrowseRestricted  = "forms.browse_restricted"
	OwnSubmissions    = "submissions.own"
	ManageForms       = "forms.manage"
	ReviewSubmissions = "submissions.review"
	ManageRoles       = "roles.manage"
	InviteAdmins      = "admins.invite"
	PromoteAdmins     = "admins.promote"
	PublishJobs       = "jobs.publish"
	ViewApplicants    = "jobs.applicants.view"
	ViewStaffFeed     = "feed.staff.view"
	ModerateFeed      = "feed.moderate"
	SyncStudents      = "students.sync"
)

type Store struct {
	DB workspace.Database
}

// A cast to an approval role never bypasses the catalog's approval-safe policy.
const safeApprovalRole = `r.approval_eligible AND NOT r.builtin AND NOT EXISTS (
	SELECT 1 FROM access_role_permissions rp
	JOIN access_permissions p ON p.key = rp.permission_key
	WHERE rp.role_id = r.id AND (NOT p.approval_safe OR p.reserved)
)`

// UserApprovalRoleGrantsSQL selects current, safe user role grants from form approvals.
const UserApprovalRoleGrantsSQL = `
	SELECT sub.user_id, r.id AS role_id
	FROM form_submissions sub
	JOIN form_verifications v ON v.submission_id = sub.id
	LEFT JOIN access_legacy_approval_roles m ON m.legacy_key = v.role_key AND v.access_role_id IS NULL
	JOIN access_roles r ON r.id = COALESCE(v.access_role_id, m.role_id)
	WHERE v.access_role_revoked_at IS NULL AND ` + safeApprovalRole

func (s Store) Resolve(ctx context.Context, account types.TokenInput) ([]string, error) {
	return resolvePermissions(ctx, s.DB, account)
}

func resolvePermissions(ctx context.Context, db rowReader, account types.TokenInput) ([]string, error) {
	var permissions []string
	err := db.QueryRow(ctx, `
		SELECT ARRAY(`+AccountPermissionsSQL("$3")+` ORDER BY 1)
		FROM workspace_accounts a WHERE a.account_type = $1 AND a.account_id = $2
		  AND (NOT $3 OR EXISTS (SELECT 1 FROM admin_memberships WHERE user_id = a.user_id))
	`, account.Type, account.Id, account.Type == types.RoleUser && account.AdminMode).Scan(&permissions)
	return permissions, err
}

// AccountPermissionsSQL uses the outer access_accounts alias a.
func AccountPermissionsSQL(adminMode string) string {
	return `
			SELECT rp.permission_key
			FROM (
				SELECT role_id FROM access_assignments
				WHERE account_type = a.account_type AND account_id = a.account_id
				UNION ALL
				SELECT role_id FROM admin_membership_roles
				WHERE ` + adminMode + ` AND a.account_type = 'user' AND user_id = a.account_id
				UNION ALL
				SELECT role_id FROM (` + UserApprovalRoleGrantsSQL + `) approval
				WHERE a.account_type = 'user' AND approval.user_id = a.account_id
			) granted
			JOIN access_role_permissions rp ON rp.role_id = granted.role_id
			UNION
			SELECT p.key FROM access_permissions p
			WHERE a.account_type = 'admin'
			  AND EXISTS (SELECT 1 FROM access_bootstrap WHERE admin_id = a.account_id)
	`
}

// PermissionRecipientsSQL selects accounts that can exercise the requested permission
// in their regular session or, for members of the admin workspace, in admin mode.
func PermissionRecipientsSQL(permission string) string {
	return `
		SELECT a.account_type, a.account_id
		FROM workspace_accounts a
		LEFT JOIN admin_memberships membership ON membership.user_id = a.user_id
		WHERE ` + permission + ` IN (` + AccountPermissionsSQL("(membership.user_id IS NOT NULL)") + `)
	`
}

type rowReader interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func ApprovalRole(ctx context.Context, db rowReader, id int64, legacyKey string) (RoleChoice, error) {
	var role RoleChoice
	err := db.QueryRow(ctx, `
		SELECT r.id FROM access_roles r
		WHERE r.id = CASE WHEN $1::bigint > 0 THEN $1 ELSE (
			SELECT role_id FROM access_legacy_approval_roles WHERE legacy_key = $2
		) END
		FOR SHARE OF r
	`, id, legacyKey).Scan(&role.ID)
	if err != nil {
		return role, err
	}
	// With a transaction, read the policy after acquiring the same role lock used by editors.
	err = db.QueryRow(ctx, `SELECT r.key, r.name FROM access_roles r WHERE r.id = $1 AND `+safeApprovalRole, role.ID).Scan(&role.Key, &role.Name)
	return role, err
}

func (s Store) SubmissionRole(ctx context.Context, submissionID int64) (RoleChoice, error) {
	var role RoleChoice
	err := s.DB.QueryRow(ctx, `
		SELECT r.id, r.key, r.name
		FROM form_verifications v
		LEFT JOIN access_legacy_approval_roles m ON m.legacy_key = v.role_key AND v.access_role_id IS NULL
		JOIN access_roles r ON r.id = COALESCE(v.access_role_id, m.role_id)
		WHERE v.submission_id = $1 AND v.access_role_revoked_at IS NULL AND `+safeApprovalRole,
		submissionID).Scan(&role.ID, &role.Key, &role.Name)
	return role, err
}

type RoleChoice struct {
	ID   int64  `json:"id"`
	Key  string `json:"key"`
	Name string `json:"name"`
}

func (s Store) ApprovalRoles(ctx context.Context) ([]RoleChoice, error) {
	rows, err := s.DB.Query(ctx, `SELECT r.id, r.key, r.name FROM access_roles r WHERE `+safeApprovalRole+` ORDER BY lower(r.name), r.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[RoleChoice])
}
