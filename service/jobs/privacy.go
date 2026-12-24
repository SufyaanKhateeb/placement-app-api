package jobs

import (
	"errors"
	"github.com/SufyaanKhateeb/college-placement-app-api/middlewares"
	"github.com/SufyaanKhateeb/college-placement-app-api/utils"
	"github.com/jackc/pgx/v5"
	"net/http"
)

type activityOptions struct {
	Enabled   bool `json:"enabled"`
	OptedOut  bool `json:"optedOut"`
	Reminders bool `json:"reminders"`
	Days      int  `json:"days"`
}

func (h handler) privacy(w http.ResponseWriter, r *http.Request) {
	session, _ := middlewares.Session(r.Context())
	ctx := r.Context()
	var options activityOptions
	err := pgx.BeginFunc(ctx, h.db, func(tx pgx.Tx) error {
		if r.Method == http.MethodPut {
			var input struct {
				OptedOut  *bool `json:"optedOut"`
				Reminders *bool `json:"reminders"`
			}
			if !readInputWithLimit(w, r, &input, 512) {
				return errHandled
			}
			if input.OptedOut == nil || input.Reminders == nil {
				utils.WriteJsonError(w, 400, errors.New("choose both preferences"))
				return errHandled
			}
			_, err := tx.Exec(ctx, `INSERT INTO activity_choices(user_id,opted_out,reminders) VALUES($1,$2,$3)
 ON CONFLICT(organization_id,user_id) DO UPDATE SET opted_out=excluded.opted_out,reminders=excluded.reminders`, session.Id, *input.OptedOut, *input.Reminders)
			if err != nil {
				return err
			}
			if *input.OptedOut {
				if _, err = tx.Exec(ctx, `DELETE FROM activity_events WHERE actor=(SELECT actor FROM activity_choices WHERE user_id=$1)`, session.Id); err != nil {
					return err
				}
			}
		}
		return tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM activity_policy WHERE disabled_at IS NULL AND approved_at<=now()),
 coalesce((SELECT opted_out FROM activity_choices WHERE user_id=$1),false),
 coalesce((SELECT reminders FROM activity_choices WHERE user_id=$1),true),
 coalesce((SELECT retention_days FROM activity_policy),30)`, session.Id).Scan(&options.Enabled, &options.OptedOut, &options.Reminders, &options.Days)
	})
	if err == errHandled {
		return
	}
	if err != nil {
		utils.WriteJsonError(w, 500, errors.New("could not load preferences"))
		return
	}
	utils.WriteJson(w, 200, options)
}

var errHandled = errors.New("response already written")
