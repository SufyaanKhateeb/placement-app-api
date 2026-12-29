package studentsync

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Claim links an active member after verification of their college email.
// The caller holds the email lock and scopes the transaction to org.
func Claim(ctx context.Context, tx pgx.Tx, id int, email string, org int64) error {
	_, err := tx.Exec(ctx, claimSQL, id, email, org)
	return err
}

const claimSQL = `
WITH matches AS MATERIALIZED (
 SELECT id,user_id FROM workspace_students
 WHERE organization_id=$3 AND college_email=$2 ORDER BY id FOR UPDATE
), disputed AS (
 INSERT INTO held_student_claims(organization_id,user_id)
 SELECT $3,$1 WHERE EXISTS (SELECT FROM matches)
 AND ((SELECT count(*) FROM matches)>1
   OR EXISTS (SELECT FROM matches WHERE user_id<>$1)
   OR EXISTS (SELECT FROM workspace_students WHERE organization_id=$3 AND user_id=$1 AND college_email IS DISTINCT FROM $2)
   OR EXISTS (SELECT FROM app_user WHERE lower(email)=$2 AND id<>$1)
   OR EXISTS (SELECT FROM admin_user WHERE lower(email)=$2))
 ON CONFLICT DO NOTHING RETURNING user_id
), linked AS (
 UPDATE workspace_students w SET user_id=$1 FROM matches m
 WHERE w.organization_id=$3 AND w.id=m.id AND w.user_id IS NULL
 AND NOT EXISTS (SELECT FROM disputed)
 AND NOT EXISTS (SELECT FROM held_student_claims WHERE organization_id=$3 AND user_id=$1)
 RETURNING w.id
)
INSERT INTO access_audit(organization_id,actor_type,actor_id,action,detail)
 SELECT $3,'user',$1,'student.claimed',jsonb_build_object('studentId',id) FROM linked
 UNION ALL SELECT $3,'user',$1,'student.claim_held','{}'::jsonb FROM disputed`
