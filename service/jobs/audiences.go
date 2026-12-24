package jobs

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/SufyaanKhateeb/college-placement-app-api/middlewares"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/access"
	"github.com/SufyaanKhateeb/college-placement-app-api/utils"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type savedAudience struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Rule rule   `json:"rule"`
}

func savedRules(ctx context.Context, db queryer, ids []int64) ([]savedAudience, error) {
	sql := "SELECT id,name,rule FROM saved_audiences"
	var args []any
	if ids != nil {
		sql += " WHERE id=ANY($1::bigint[])"
		args = append(args, ids)
	}
	rows, err := db.Query(ctx, sql+" ORDER BY id", args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[savedAudience])
}

func (h handler) audiences(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	f, err := fields(r.Context(), h.db)
	if err != nil {
		respond(w, 200, nil, err)
		return
	}
	saved, err := savedRules(r.Context(), h.db, nil)
	respond(w, 200, map[string]any{"fields": f, "saved": saved}, err)
}

func (h handler) saveAudience(w http.ResponseWriter, r *http.Request) {
	var a savedAudience
	if !readInput(w, r, &a) {
		return
	}
	a.Name = strings.TrimSpace(a.Name)
	if a.ID < 0 || a.Name == "" || utf8.RuneCountInString(a.Name) > 100 || strings.ContainsRune(a.Name, 0) {
		utils.WriteJsonError(w, 400, errors.New("enter an audience name of 1 to 100 characters"))
		return
	}
	ctx := r.Context()
	actor, _ := middlewares.Session(ctx)
	err := h.access.ChangeWithPermission(ctx, actor, access.PublishJobs, func(tx pgx.Tx) error {
		f, err := fields(ctx, tx)
		if err != nil {
			return err
		}
		p := predicate{fields: f}
		if _, err = p.compile(a.Rule, 0); err != nil {
			return err
		}
		action := "audience.created"
		if a.ID == 0 {
			err = tx.QueryRow(ctx, "INSERT INTO saved_audiences(name,rule) VALUES ($1,$2) RETURNING id", a.Name, a.Rule).Scan(&a.ID)
		} else {
			action = "audience.updated"
			err = tx.QueryRow(ctx, "UPDATE saved_audiences SET name=$2,rule=$3 WHERE id=$1 RETURNING id", a.ID, a.Name, a.Rule).Scan(&a.ID)
		}
		if err != nil {
			return err
		}
		return access.Audit(ctx, tx, actor, action, a)
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		utils.WriteJsonError(w, 409, errors.New("this audience name is already in use"))
		return
	}
	respond(w, 200, a, err)
}

const academicJoin = " LEFT JOIN synced_student_records s ON s.user_id=u.id "

func (h handler) matches(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Rule *rule `json:"rule"`
		Page int   `json:"page"`
	}
	if !readInput(w, r, &input) {
		return
	}
	if input.Page < 0 || input.Page > 100000000 {
		respond(w, 400, nil, errInvalidAudience)
		return
	}
	ctx := r.Context()
	p := predicate{}
	condition := "TRUE"
	if input.Rule != nil {
		f, err := fields(ctx, h.db)
		if err != nil {
			respond(w, 200, nil, err)
			return
		}
		p.fields = f
		condition, err = p.compile(*input.Rule, 0)
		if err != nil {
			respond(w, 400, nil, err)
			return
		}
	}
	var result struct {
		Total int              `json:"total"`
		Users []map[string]any `json:"users"`
	}
	err := h.db.QueryRow(ctx, `
		WITH matches AS (
		    SELECT DISTINCT u.id, u.firstname, u.lastname, u.email, `+placementVerifiedSQL+` AS verified
		    FROM workspace_users u`+academicJoin+`WHERE `+condition+`
		)
		SELECT count(*), COALESCE((SELECT jsonb_agg(page) FROM (
		    SELECT * FROM matches ORDER BY id LIMIT 25 OFFSET `+p.bind(input.Page*25)+`
		) page), '[]') FROM matches`, p.args...).Scan(&result.Total, &result.Users)
	w.Header().Set("Cache-Control", "no-store")
	respond(w, 200, result, err)
}

// Match a complete rule against one source at a time, then union users across sources and roles.
func (a audience) recipients(ctx context.Context, db queryer, extra ...any) (string, []any, []savedAudience, error) {
	args := append([]any{a.VerifiedUsers, a.RoleIDs}, extra...)
	if len(a.SavedIDs) == 0 {
		return recipientIDsSQL, args, []savedAudience{}, nil
	}
	saved, err := savedRules(ctx, db, a.SavedIDs)
	if err != nil {
		return "", nil, nil, err
	}
	if len(saved) != len(a.SavedIDs) {
		return "", nil, nil, errInvalidAudience
	}
	f, err := fields(ctx, db)
	if err != nil {
		return "", nil, nil, err
	}
	p := predicate{fields: f, args: args}
	var parts []string
	for _, s := range saved {
		p.nodes = 0
		part, err := p.compile(s.Rule, 0)
		if err != nil {
			return "", nil, nil, err
		}
		parts = append(parts, part)
	}
	sql := recipientIDsSQL + " UNION SELECT u.id FROM workspace_users u" + academicJoin + "WHERE " + placementVerifiedSQL + " AND (" + strings.Join(parts, " OR ") + ")"
	return sql, p.args, saved, nil
}
