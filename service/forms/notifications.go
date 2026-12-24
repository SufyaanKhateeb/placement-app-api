package forms

import (
	"context"

	"github.com/SufyaanKhateeb/college-placement-app-api/service/access"
	"github.com/jackc/pgx/v5"
)

func notifyReviewers(ctx context.Context, tx pgx.Tx, result submission, kind string) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO notifications (recipient_type, recipient_id, kind, target_id, revision)
		SELECT reviewers.account_type, reviewers.account_id, $1, $2, $3
		FROM (`+access.PermissionRecipientsSQL("$4")+`) reviewers
		ON CONFLICT DO NOTHING
	`, kind, result.ID, result.Revision, access.ReviewSubmissions)
	return err
}

func notifySubmitter(ctx context.Context, tx pgx.Tx, id int64, revision int, decision string) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO notifications (recipient_type, recipient_id, kind, target_id, revision)
		SELECT 'user', s.user_id, $4, s.id, $5
		FROM form_submissions s
		JOIN workspace_accounts a ON a.user_id=s.user_id
		JOIN forms f ON f.id=s.form_id AND NOT f.job_application AND f.published_version IS NOT NULL
		WHERE s.id=$1 AND ARRAY(`+access.AccountPermissionsSQL("FALSE")+`) @> ARRAY[$2::text,$3::text]
		ON CONFLICT DO NOTHING
	`, id, access.BrowseForms, access.OwnSubmissions, "form_"+decision, revision)
	return err
}

// InboxFormsSQL projects review links only for current reviewers, and student
// feedback only if the owner can open the published form and their submission.
const InboxFormsSQL = `
	SELECT n.id, n.kind, n.occurred_at, n.read_at, submitted.definition->>'title' AS title,
		CASE WHEN n.kind IN ('form_submitted','form_resubmitted') THEN '/admin/submissions/' || s.id
		     ELSE '/forms/' || s.form_id END AS href
	FROM recipient_notifications n
	JOIN form_submissions s ON s.id=n.target_id
	JOIN form_versions submitted ON submitted.form_id=s.form_id AND submitted.version=s.form_version
	JOIN forms f ON f.id=s.form_id
	LEFT JOIN form_versions v ON v.form_id=f.id AND v.version=f.published_version
	WHERE (n.kind IN ('form_submitted','form_resubmitted') AND $6)
	   OR (n.kind IN ('form_approved','form_changes_requested') AND n.recipient_type='user'
	       AND NOT $4 AND $5 AND s.user_id=n.recipient_id AND v.version IS NOT NULL AND ` + publishedFormAccess + `)
`
