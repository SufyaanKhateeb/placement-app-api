package jobs

import (
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SufyaanKhateeb/college-placement-app-api/middlewares"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/access"
	"github.com/SufyaanKhateeb/college-placement-app-api/utils"
	"github.com/jackc/pgx/v5"
)

func canModerate(r *http.Request) bool {
	viewer, _ := middlewares.Session(r.Context())
	return viewer.IsAdmin() && middlewares.HasPermission(r.Context(), access.ModerateFeed)
}

type engagement struct {
	Helpful   int      `json:"helpful"`
	Celebrate int      `json:"celebrate"`
	Mine      []string `json:"mine"`
	Replies   int      `json:"replies"`
	Question  string   `json:"question,omitempty"`
	Yes       int      `json:"yes"`
	No        int      `json:"no"`
	Vote      *bool    `json:"vote,omitempty"`
	Reports   []string `json:"reports,omitempty"`
}

func engagementSQL(moderator bool) string {
	reports := "NULL"
	if moderator {
		reports = `(SELECT array_agg(DISTINCT reason) FROM feed_reports WHERE job_id=j.id AND target=0 AND resolved_at IS NULL)`
	}
	return `(SELECT jsonb_build_object(
        'helpful',count(*) FILTER(WHERE action='helpful'),
        'celebrate',count(*) FILTER(WHERE action='celebrate'),
        'mine',COALESCE(array_agg(action) FILTER(WHERE account_id=$1 AND account_type=$2),'{}'),
        'yes',count(*) FILTER(WHERE action='vote' AND choice),
        'no',count(*) FILTER(WHERE action='vote' AND NOT choice),
        'question',j.poll_question,
        'vote',bool_or(choice) FILTER(WHERE account_id=$1 AND account_type=$2 AND action='vote'),
        'reports',` + reports + `,
        'replies',(SELECT count(*) FROM feed_replies fr WHERE fr.job_id=j.id AND fr.removed_at IS NULL))
        FROM feed_actions fa WHERE fa.job_id=j.id)`
}

type reply struct {
	ID      int64     `json:"id"`
	Body    string    `json:"body"`
	At      time.Time `json:"at"`
	Staff   bool      `json:"staff"`
	Mine    bool      `json:"mine"`
	Quote   string    `json:"quote,omitempty"`
	Mention bool      `json:"mention,omitempty"`
	Reports []string  `json:"reports,omitempty"`
}

func (h handler) replies(w http.ResponseWriter, r *http.Request) {
	id, ok := readPositive(w, r.PathValue("id"), "post ID")
	if !ok {
		return
	}
	before, ok := readCursor(w, r)
	if !ok {
		return
	}
	viewer, _ := middlewares.Session(r.Context())
	reports := "NULL::text[]"
	if canModerate(r) {
		reports = `(SELECT array_agg(DISTINCT reason) FROM feed_reports WHERE job_id=fr.job_id AND target=fr.id AND resolved_at IS NULL)`
	}
	rows, err := h.db.Query(r.Context(), `WITH visible AS (SELECT j.id`+feedScope(viewer.IsAdmin())+` AND j.id=$3)
        SELECT fr.id,fr.body,fr.occurred_at,fr.staff,fr.account_id=$1 AND fr.account_type=$2,
            CASE WHEN NOT fr.mention THEN COALESCE(left(parent.body,160),'') ELSE '' END,
            fr.mention AND parent.id IS NOT NULL,`+reports+`
        FROM visible v JOIN feed_replies fr ON fr.job_id=v.id AND fr.removed_at IS NULL
        LEFT JOIN feed_replies parent ON parent.id=fr.parent_id AND parent.job_id=fr.job_id AND parent.removed_at IS NULL
        WHERE ($4::bigint=0 OR fr.id<$4)
        ORDER BY fr.id DESC LIMIT $5`, viewer.Id, viewer.Type, id, before, pageSize+1)
	var result page[reply]
	if err == nil {
		result.Items, err = pgx.CollectRows(rows, pgx.RowToStructByPos[reply])
		if len(result.Items) > pageSize {
			result.Items = result.Items[:pageSize]
			result.NextBefore = result.Items[pageSize-1].ID
		}
	}
	respond(w, 200, result, err)
}

type discussionInput struct {
	Action  string `json:"action"`
	Target  int64  `json:"target"`
	Text    string `json:"text"`
	Choice  *bool  `json:"choice"`
	Mention bool   `json:"mention"`
}

var errDiscussion = errors.New("check the action and selected reply")

func (h handler) discussion(w http.ResponseWriter, r *http.Request) {
	id, ok := readPositive(w, r.PathValue("id"), "post ID")
	if !ok {
		return
	}
	var input discussionInput
	if !readInputWithLimit(w, r, &input, 8192) {
		return
	}
	input.Text = strings.TrimSpace(input.Text)
	ctx := r.Context()
	viewer, _ := middlewares.Session(ctx)
	err := pgx.BeginFunc(ctx, h.db, func(tx pgx.Tx) error {
		// Serialize replies and moderation with removal. No client-supplied
		// recipient, quoted text or audience is ever accepted.
		var hasPoll bool
		if err := tx.QueryRow(ctx, "SELECT j.poll_question IS NOT NULL"+feedScope(viewer.IsAdmin())+
			" AND j.id=$3 FOR UPDATE OF j", viewer.Id, viewer.Type, id).Scan(&hasPoll); err != nil {
			return err
		}
		if input.Target < 0 || strings.ContainsRune(input.Text, 0) {
			return errDiscussion
		}
		var mine bool
		if input.Target > 0 {
			err := tx.QueryRow(ctx, `SELECT account_id=$1 AND account_type=$2 FROM feed_replies
                WHERE job_id=$3 AND id=$4 AND removed_at IS NULL`, viewer.Id, viewer.Type, id, input.Target).Scan(&mine)
			if err != nil {
				return err
			}
		}
		switch input.Action {
		case "helpful", "celebrate", "vote":
			if input.Action == "vote" && !hasPoll {
				return errDiscussion
			}
			if input.Choice == nil {
				_, err := tx.Exec(ctx, `DELETE FROM feed_actions WHERE job_id=$1 AND account_id=$2 AND account_type=$3 AND action=$4`, id, viewer.Id, viewer.Type, input.Action)
				return err
			}
			_, err := tx.Exec(ctx, `INSERT INTO feed_actions(job_id,account_id,account_type,action,choice)
                VALUES ($1,$2,$3,$4,$5) ON CONFLICT(organization_id,job_id,account_type,account_id,action)
                DO UPDATE SET choice=EXCLUDED.choice`, id, viewer.Id, viewer.Type, input.Action, *input.Choice)
			return err
		case "poll":
			if !viewer.IsAdmin() || !middlewares.HasPermission(ctx, access.PublishJobs) {
				return access.ErrDenied
			}
			if hasPoll || input.Text == "" || utf8.RuneCountInString(input.Text) > 180 {
				return errDiscussion
			}
			_, err := tx.Exec(ctx, "UPDATE job_opportunities SET poll_question=$1 WHERE id=$2", input.Text, id)
			return err
		case "reply":
			if input.Text == "" || utf8.RuneCountInString(input.Text) > 1000 || (input.Mention && input.Target == 0) {
				return errDiscussion
			}
			var replyID int64
			err := tx.QueryRow(ctx, `INSERT INTO feed_replies(job_id,account_id,account_type,staff,body,parent_id,mention)
                VALUES ($1,$2,$3,$4,$5,NULLIF($6::bigint,0),$7) RETURNING id`, id, viewer.Id, viewer.Type, viewer.IsAdmin(), input.Text, input.Target, input.Mention).Scan(&replyID)
			if err != nil || input.Target == 0 || mine {
				return err
			}
			kind := "feed_reply"
			if input.Mention {
				kind = "feed_mention"
			}
			_, err = tx.Exec(ctx, `INSERT INTO notifications(recipient_type,recipient_id,kind,target_id,revision)
                SELECT parent.account_type,parent.account_id,$4,$1,1
                `+deliveredJoins+`
                JOIN feed_replies parent ON parent.job_id=j.id AND parent.account_id=d.user_id AND parent.account_type='user'
                JOIN organization_memberships m ON m.organization_id=j.organization_id
                    AND m.account_id=parent.account_id AND m.account_type=parent.account_type AND m.revoked_at IS NULL
                WHERE j.id=$2 AND parent.id=$3 AND NOT parent.staff AND `+deliveredEligibilitySQL, replyID, id, input.Target, kind)
			return err
		case "report":
			if input.Text != "spam" && input.Text != "abuse" && input.Text != "misleading" {
				return errDiscussion
			}
			_, err := tx.Exec(ctx, `INSERT INTO feed_reports(job_id,account_id,account_type,target,reason)
                VALUES ($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, id, viewer.Id, viewer.Type, input.Target, input.Text)
			return err
		case "remove", "resolve":
			if !canModerate(r) && !(mine && input.Action == "remove") {
				return access.ErrDenied
			}
			if input.Action == "remove" {
				if input.Target == 0 {
					return errDiscussion
				}
				if _, err := tx.Exec(ctx, `UPDATE feed_replies SET removed_at=statement_timestamp() WHERE job_id=$1 AND id=$2`, id, input.Target); err != nil {
					return err
				}
			}
			_, err := tx.Exec(ctx, `UPDATE feed_reports SET resolved_at=statement_timestamp() WHERE job_id=$1 AND target=$2 AND resolved_at IS NULL`, id, input.Target)
			return err
		default:
			return errDiscussion
		}
	})
	if errors.Is(err, errDiscussion) {
		utils.WriteJsonError(w, 400, err)
		return
	}
	if err != nil {
		respond(w, 0, nil, err)
		return
	}
	w.WriteHeader(204)
}
