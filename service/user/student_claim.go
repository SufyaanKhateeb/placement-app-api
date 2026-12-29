package user

import (
	"context"

	"github.com/SufyaanKhateeb/college-placement-app-api/service/studentsync"
	"github.com/jackc/pgx/v5"
)

// Called only after proving control of this exact email, with LockAccountEmail
// held. Verification grants no membership and never restores revoked access.
func claimStudents(ctx context.Context, tx pgx.Tx, id int, email string) error {
	rows, err := tx.Query(ctx, `SELECT m.organization_id FROM organization_memberships m
 JOIN app_user u ON m.account_id=u.id
 WHERE m.account_type='user' AND m.account_id=$1 AND m.revoked_at IS NULL
 AND lower(u.email)=$2 ORDER BY m.organization_id FOR SHARE OF m`, id, email)
	if err != nil {
		return err
	}
	orgs, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	for _, org := range orgs {
		if _, err := tx.Exec(ctx, "SELECT set_config('placement.organization_id',$1::bigint::text,true)", org); err != nil {
			return err
		}
		if err := studentsync.Claim(ctx, tx, id, email, org); err != nil {
			return err
		}
	}
	return nil
}
