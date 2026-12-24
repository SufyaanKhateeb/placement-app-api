package jobs

import (
	"context"

	"github.com/jackc/pgx/v5"
)

func notifyApplicationUpdates(ctx context.Context, tx pgx.Tx, previous, current adminOpportunity) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO notifications (recipient_type, recipient_id, kind, target_id, revision)
		SELECT 'user', d.user_id, 'application_questions_changed', j.id, $2
	`+deliveredJoins+applicationFormJoins+`
		WHERE d.job_id=$1 AND `+deliveredEligibilitySQL+` AND `+applicationUpdatePendingSQL+`
		  AND NOT EXISTS (
			SELECT 1 FROM form_versions saved_form
			WHERE saved_form.form_id=$3 AND saved_form.version=$4 AND `+applicationQuestionsMatchSQL+`
		  )
		ON CONFLICT DO NOTHING
	`, current.ID, current.ApplicationRevision, previous.ApplicationFormID, previous.ApplicationFormVersion)
	return err
}

// InboxJobsSQL projects the current title and destination using the Jobs access policy.
const InboxJobsSQL = `
	SELECT n.id, n.kind, n.occurred_at, n.read_at, j.title,
		'/jobs/' || j.id || CASE WHEN n.kind='application_questions_changed' THEN '/application' ELSE '' END AS href
	FROM recipient_notifications n
	JOIN job_deliveries d ON d.user_id=n.recipient_id AND d.job_id=n.target_id
	JOIN job_opportunities j ON j.id=d.job_id
	JOIN workspace_users u ON u.id=d.user_id
	LEFT JOIN job_applications a ON a.user_id=d.user_id AND a.job_id=d.job_id
	` + applicationFormJoins + `
	WHERE n.recipient_type='user' AND NOT $4 AND ` + deliveredEligibilitySQL + `
	  AND (n.kind='job_delivered' OR (
		n.kind='application_questions_changed' AND ` + applicationUpdatePendingSQL + `
		AND NOT EXISTS (
			SELECT 1 FROM recipient_notifications newer
			WHERE newer.kind=n.kind AND newer.target_id=n.target_id AND newer.revision>n.revision
		)
	  ))
`
