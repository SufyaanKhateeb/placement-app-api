package jobs

import (
	"errors"
	"net/http"
	"time"

	"github.com/SufyaanKhateeb/college-placement-app-api/middlewares"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/access"
	"github.com/SufyaanKhateeb/college-placement-app-api/types"
	"github.com/SufyaanKhateeb/college-placement-app-api/utils"
	"github.com/jackc/pgx/v5"
)

const followUpPermission = "reports.followup"
const followUpPath = "/api/v1/admin/reports/opening/{id}/follow-up"
const followUpPageSize = 50

var errFollowUpUnavailable = errors.New("the opening or reminder preview is unavailable; create a new preview")

func (h handler) registerFollowUp(mux *http.ServeMux, auth types.AuthService) {
	guard := middlewares.Authenticate(auth, h.access.Resolve, types.RoleAdmin, followUpPermission)
	mux.Handle("POST "+followUpPath, guard(h.write(h.createFollowUp)))
	mux.Handle("GET "+followUpPath+"/{preview}", guard(h.followUpRecipients))
	mux.Handle("POST "+followUpPath+"/{preview}/send", guard(h.write(h.sendFollowUp)))
}

// Use committed application records and preference settings. An employer
// confirmation takes precedence over a student report, just as in external_claims.
const reminderEligibleSQL = acceptsApplicationsSQL + `
 AND a.id IS NULL
 AND (` + eligibilitySQL + `)=''
 AND NOT EXISTS (
    SELECT FROM activity_choices c WHERE c.organization_id=d.organization_id
    AND c.user_id=d.user_id AND NOT c.reminders
 )
 AND (j.employer_url='' OR NOT COALESCE((
    SELECT e.submitted FROM external_evidence e
    WHERE (e.organization_id,e.job_id,e.user_id)=(d.organization_id,j.id,d.user_id)
    ORDER BY (e.verifier_id IS NOT NULL) DESC,e.id DESC LIMIT 1
 ),false))`

const reminderCandidateSQL = deliveredJoins + `
 WHERE d.job_id=$1 AND ` + deliveredEligibilitySQL + ` AND ` + reminderEligibleSQL + `
 AND NOT EXISTS (
    SELECT FROM notifications n WHERE n.organization_id=d.organization_id AND n.recipient_type='user'
    AND n.recipient_id=d.user_id AND n.kind='application_reminder' AND n.target_id=j.id AND n.revision=1
 )`

type followUpPreview struct {
	ID        int64     `json:"id"`
	Count     int       `json:"count"`
	ExpiresAt time.Time `json:"expiresAt"`
}

func writeFollowUp(w http.ResponseWriter, value any, err error) {
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, errFollowUpUnavailable) {
		utils.WriteJsonError(w, http.StatusNotFound, errFollowUpUnavailable)
		return
	}
	respond(w, http.StatusOK, value, err)
}

func (h handler) createFollowUp(w http.ResponseWriter, r *http.Request) {
	id, ok := readPositive(w, r.PathValue("id"), "opening ID")
	if !ok {
		return
	}
	ctx := r.Context()
	actor, _ := middlewares.Session(ctx)
	var preview followUpPreview
	err := h.access.ChangeWithPermission(ctx, actor, followUpPermission, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM application_followup_previews WHERE expires_at <= clock_timestamp()"); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `WITH audience AS (
    SELECT ARRAY(SELECT d.user_id `+reminderCandidateSQL+` ORDER BY d.user_id) AS ids
 )
 INSERT INTO application_followup_previews(job_id,actor_type,actor_id,recipient_ids,preview_count)
 SELECT j.id,$2,$3,audience.ids,cardinality(audience.ids) FROM job_opportunities j CROSS JOIN audience
 WHERE j.id=$1 AND j.published_at IS NOT NULL AND `+acceptsApplicationsSQL+`
 ON CONFLICT (organization_id,job_id,actor_type,actor_id) DO UPDATE SET
 id=DEFAULT, recipient_ids=excluded.recipient_ids, preview_count=excluded.preview_count,
 expires_at=excluded.expires_at, sent_count=NULL
 RETURNING id,preview_count,expires_at`, id, actor.Type, actor.Id).Scan(&preview.ID, &preview.Count, &preview.ExpiresAt)
		if err != nil {
			return err
		}
		return access.Audit(ctx, tx, actor, "follow_up.previewed", map[string]any{"jobId": id, "previewId": preview.ID, "count": preview.Count})
	})
	writeFollowUp(w, preview, err)
}

type followUpRecipient struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

func (h handler) followUpRecipients(w http.ResponseWriter, r *http.Request) {
	id, ok := readPositive(w, r.PathValue("id"), "opening ID")
	if !ok {
		return
	}
	preview, ok := readPositive(w, r.PathValue("preview"), "preview ID")
	if !ok {
		return
	}
	var page int64 = 1
	if raw := r.URL.Query().Get("page"); raw != "" {
		page, ok = readPositive(w, raw, "page number")
		if !ok {
			return
		}
	}
	if page > (1<<31-1)/followUpPageSize {
		utils.WriteJsonError(w, http.StatusBadRequest, errors.New("page number out of range"))
		return
	}
	ctx := r.Context()
	actor, _ := middlewares.Session(ctx)
	first := (page-1)*followUpPageSize + 1
	var recipients []followUpRecipient
	err := h.db.QueryRow(ctx, `SELECT coalesce((
    SELECT jsonb_agg(jsonb_build_object('id',u.id,'name',concat_ws(' ',u.firstname,u.lastname)) ORDER BY u.id)
    FROM unnest(p.recipient_ids[$5:$6]) AS members(user_id)
    JOIN workspace_users u ON u.id=members.user_id
 ),'[]'::jsonb)
 FROM application_followup_previews p
 JOIN job_opportunities j ON j.id=p.job_id
 WHERE p.job_id=$1 AND p.id=$2 AND (p.actor_type,p.actor_id)=($3,$4)
 AND expires_at>clock_timestamp() AND sent_count IS NULL
 AND j.published_at IS NOT NULL AND `+acceptsApplicationsSQL, id, preview, actor.Type, actor.Id, first, first+followUpPageSize-1).Scan(&recipients)
	writeFollowUp(w, recipients, err)
}

func (h handler) sendFollowUp(w http.ResponseWriter, r *http.Request) {
	id, ok := readPositive(w, r.PathValue("id"), "opening ID")
	if !ok {
		return
	}
	preview, ok := readPositive(w, r.PathValue("preview"), "preview ID")
	if !ok {
		return
	}
	var input struct {
		Confirmed bool `json:"confirmed"`
	}
	if !readInputWithLimit(w, r, &input, 1024) {
		return
	}
	if !input.Confirmed {
		utils.WriteJsonError(w, http.StatusBadRequest, errors.New("confirm the previewed recipients before sending"))
		return
	}
	ctx := r.Context()
	actor, _ := middlewares.Session(ctx)
	var result struct {
		Sent    int `json:"sent"`
		Skipped int `json:"skipped"`
	}
	err := h.access.ChangeWithPermission(ctx, actor, followUpPermission, func(tx pgx.Tx) error {
		var count int
		var sent *int
		err := tx.QueryRow(ctx, `SELECT preview_count,sent_count FROM application_followup_previews
 WHERE job_id=$1 AND id=$2 AND (actor_type,actor_id)=($3,$4) AND expires_at>clock_timestamp()
 FOR UPDATE`, id, preview, actor.Type, actor.Id).Scan(&count, &sent)
		if err != nil {
			return err
		}
		if sent != nil {
			result.Sent, result.Skipped = *sent, count-*sent
			return nil
		}
		// Only intersect current eligibility with the saved preview. Never
		// add someone who became eligible after the coordinator opened it.
		tag, err := tx.Exec(ctx, `INSERT INTO notifications(recipient_type,recipient_id,kind,target_id,revision)
 SELECT 'user',d.user_id,'application_reminder',j.id,1 `+reminderCandidateSQL+`
 AND d.user_id IN (SELECT unnest(recipient_ids) FROM application_followup_previews WHERE id=$2)
 ON CONFLICT DO NOTHING`, id, preview)
		if err != nil {
			return err
		}
		result.Sent, result.Skipped = int(tag.RowsAffected()), count-int(tag.RowsAffected())
		if _, err := tx.Exec(ctx, "UPDATE application_followup_previews SET sent_count=$2,recipient_ids='{}' WHERE id=$1", preview, result.Sent); err != nil {
			return err
		}
		return access.Audit(ctx, tx, actor, "follow_up.sent", map[string]any{
			"jobId": id, "previewId": preview, "sent": result.Sent, "skipped": result.Skipped,
		})
	})
	writeFollowUp(w, result, err)
}
