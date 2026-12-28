package jobs

import (
	"errors"
	"github.com/SufyaanKhateeb/college-placement-app-api/middlewares"
	"github.com/SufyaanKhateeb/college-placement-app-api/utils"
	"github.com/jackc/pgx/v5"
	"net/http"
)

func (h handler) exportReport(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Format string `json:"format"`
	}
	if !readInputWithLimit(w, r, &input, 128) {
		return
	}
	if input.Format != "csv" && input.Format != "xlsx" {
		utils.WriteJsonError(w, 400, errors.New("choose CSV or XLSX"))
		return
	}
	ctx := r.Context()
	snapshot, err := h.snapshot(ctx, r.PathValue("kind"), r.PathValue("id"))
	if err != nil {
		respond(w, 200, nil, err)
		return
	}
	payload, err := encodeReport(snapshot, input.Format)
	if err != nil {
		respond(w, 200, nil, err)
		return
	}
	session, _ := middlewares.Session(ctx)
	var id string
	err = h.access.ChangeWithPermission(ctx, session, "reports.export", func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM report_exports WHERE expires_at<=now()`); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO report_exports(account_type,account_id,kind,report_id,format,payload)
 VALUES($1,$2,$3,$4,$5,$6) RETURNING id::text`, session.Type, session.Id, snapshot.Kind, snapshot.ID, input.Format, payload).Scan(&id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO access_audit(actor_type,actor_id,action,detail)
 VALUES($1,$2,'report.exported',jsonb_build_object('id',$3::text,'report',$4::text,'format',$5::text))`, session.Type, session.Id, id, snapshot.Name, input.Format)
		return err
	})
	respond(w, 201, map[string]string{"id": id}, err)
}

func (h handler) downloadReport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	if !eventID.MatchString(id) {
		respond(w, 200, nil, pgx.ErrNoRows)
		return
	}
	session, _ := middlewares.Session(ctx)
	var format string
	var payload []byte
	err := h.access.ChangeWithPermission(ctx, session, "reports.export", func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT format,payload FROM report_exports
 WHERE id=$1::uuid AND account_type=$2 AND account_id=$3 AND expires_at>now()`, id, session.Type, session.Id).Scan(&format, &payload); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO access_audit(actor_type,actor_id,action,detail)
 VALUES($1,$2,'report.downloaded',jsonb_build_object('id',$3::text))`, session.Type, session.Id, id)
		return err
	})
	if err != nil {
		respond(w, 200, nil, err)
		return
	}
	mediaType := "text/csv; charset=utf-8"
	if format == "xlsx" {
		mediaType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	}
	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("Content-Disposition", `attachment; filename="placement-report.`+format+`"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(payload)
}
