package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SufyaanKhateeb/college-placement-app-api/middlewares"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/access"
	"github.com/SufyaanKhateeb/college-placement-app-api/types"
	"github.com/SufyaanKhateeb/college-placement-app-api/utils"
	"github.com/jackc/pgx/v5"
)

const dashboardPath = "/api/v1/admin/dashboards"
const authorGrant = "reports.query"

func (h handler) registerDashboards(mux *http.ServeMux, auth types.AuthService) {
	read := middlewares.Authenticate(auth, h.access.Resolve, types.RoleAdmin, "reports.read")
	author := middlewares.Authenticate(auth, h.access.Resolve, types.RoleAdmin, "reports.read", authorGrant)
	mux.Handle("GET "+dashboardPath, read(h.dashboardDirectory))
	mux.Handle("GET "+dashboardPath+"/{id}", read(h.dashboardDetail))
	mux.Handle("GET "+dashboardPath+"/{id}/history", author(h.dashboardHistory))
	mux.Handle("POST "+dashboardPath+"/{id}/panels/{panel}", read(h.write(h.panelData)))
	mux.Handle("POST "+dashboardPath+"/preview", author(h.write(h.previewQuery)))
	mux.Handle("POST "+dashboardPath, author(h.write(h.saveDashboard)))
	mux.Handle("PUT "+dashboardPath+"/{id}", author(h.write(h.saveDashboard)))
	mux.Handle("DELETE "+dashboardPath+"/{id}", author(h.write(h.removeDashboard)))
}

type dashboardPanel struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	SQL    string `json:"sql"`
	Type   string `json:"type"`
	X      string `json:"x"`
	Y      string `json:"y"`
	Unit   string `json:"unit"`
	Layout struct {
		X int `json:"x"`
		Y int `json:"y"`
		W int `json:"w"`
		H int `json:"h"`
	} `json:"layout"`
}
type dashboardInfo struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Shared   bool      `json:"shared"`
	Mine     bool      `json:"mine"`
	Revision int       `json:"revision"`
	Updated  time.Time `json:"updated"`
}
type dashboardDocument struct {
	dashboardInfo
	Panels []dashboardPanel `json:"panels"`
}

const dashboardFields = `id::text,title,shared,(owner_type=$1 AND owner_id=$2),revision,updated_at`
const dashboardAccess = `(owner_type=$1 AND owner_id=$2 OR shared AND EXISTS (
 SELECT FROM organization_memberships m WHERE m.organization_id=report_dashboards.organization_id
 AND m.account_type=owner_type AND m.account_id=owner_id AND m.revoked_at IS NULL))`

func (h handler) dashboardDirectory(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user, _ := middlewares.Session(ctx)
	rows, err := h.db.Query(ctx, "SELECT "+dashboardFields+" FROM report_dashboards WHERE "+dashboardAccess+" ORDER BY updated_at DESC,id", user.Type, user.Id)
	if err != nil {
		dashboardFailure(w, err)
		return
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[dashboardInfo])
	if err != nil {
		dashboardFailure(w, err)
		return
	}
	if items == nil {
		items = []dashboardInfo{}
	}
	var years []int
	err = h.db.QueryRow(ctx, "SELECT ARRAY(SELECT DISTINCT graduation_year FROM current_placement_groups WHERE graduation_year IS NOT NULL ORDER BY graduation_year DESC)").Scan(&years)
	if err != nil {
		dashboardFailure(w, err)
		return
	}
	response := map[string]any{"items": items, "years": years}
	if middlewares.HasPermission(ctx, authorGrant) {
		response["schema"] = dashboardSchema
	}
	utils.WriteJson(w, 200, response)
}
func (h handler) loadDashboard(ctx context.Context, id string) (dashboardDocument, error) {
	var d dashboardDocument
	if !eventID.MatchString(id) {
		return d, pgx.ErrNoRows
	}
	user, _ := middlewares.Session(ctx)
	err := h.db.QueryRow(ctx, "SELECT "+dashboardFields+",panels FROM report_dashboards WHERE "+dashboardAccess+" AND id=$3::text::uuid", user.Type, user.Id, id).Scan(&d.ID, &d.Title, &d.Shared, &d.Mine, &d.Revision, &d.Updated, &d.Panels)
	return d, err
}
func (h handler) dashboardDetail(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	d, err := h.loadDashboard(ctx, r.PathValue("id"))
	if err != nil {
		dashboardFailure(w, err)
		return
	}
	if !middlewares.HasPermission(ctx, authorGrant) {
		for i := range d.Panels {
			d.Panels[i].SQL = ""
		}
	}
	utils.WriteJson(w, 200, d)
}
func (h handler) panelData(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Batch    int `json:"batch"`
		Revision int `json:"revision"`
	}
	if !readInputWithLimit(w, r, &input, 256) {
		return
	}
	d, err := h.loadDashboard(r.Context(), r.PathValue("id"))
	if err != nil {
		dashboardFailure(w, err)
		return
	}
	if input.Revision != d.Revision {
		dashboardFailure(w, errConflict)
		return
	}
	for _, p := range d.Panels {
		if p.ID == r.PathValue("panel") {
			h.runPanel(w, r, p.SQL, input.Batch)
			return
		}
	}
	dashboardFailure(w, pgx.ErrNoRows)
}
func (h handler) previewQuery(w http.ResponseWriter, r *http.Request) {
	var input struct {
		SQL   string `json:"sql"`
		Batch int    `json:"batch"`
	}
	if !readInputWithLimit(w, r, &input, 16384) {
		return
	}
	h.runPanel(w, r, input.SQL, input.Batch)
}
func (h handler) runPanel(w http.ResponseWriter, r *http.Request, query string, batch int) {
	if len(query) > 8192 || batch != 0 && (batch < 1900 || batch > 2200) {
		utils.WriteJsonError(w, 400, errors.New("check the query length and graduation year"))
		return
	}
	if err := validateDashboardQuery(query); err != nil {
		utils.WriteJsonError(w, 400, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	result, err := runDashboardQuery(ctx, h.db, query, batch)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			utils.WriteJsonError(w, 408, errors.New("query timed out, narrow your selection"))
			return
		}
		dashboardFailure(w, err)
		return
	}
	utils.WriteJson(w, 200, result)
}

var panelID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

func validatePanels(panels []dashboardPanel) error {
	if panels == nil || len(panels) > 24 {
		return errors.New("a dashboard supports up to 24 panels")
	}
	seen := map[string]bool{}
	for _, p := range panels {
		if !panelID.MatchString(p.ID) || seen[p.ID] || strings.TrimSpace(p.Title) == "" || utf8.RuneCountInString(p.Title) > 100 || len(p.Unit) > 64 || len(p.SQL) > 8192 {
			return errors.New("check panel names, identifiers and query lengths")
		}
		seen[p.ID] = true
		switch p.Type {
		case "stat", "bar", "area", "line", "donut", "table":
		default:
			return errors.New("unsupported chart type")
		}
		l := p.Layout
		if l.X < 0 || l.X > 23 || l.Y < 0 || l.Y > 1000 || l.W < 4 || l.W > 24 || l.X+l.W > 24 || l.H < 3 || l.H > 20 {
			return errors.New("panel outside the dashboard grid")
		}
		if err := validateDashboardQuery(p.SQL); err != nil {
			return fmt.Errorf("%s: %w", p.Title, err)
		}
	}
	return nil
}
func (h handler) saveDashboard(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Title    string           `json:"title"`
		Shared   bool             `json:"shared"`
		Revision int              `json:"revision"`
		Panels   []dashboardPanel `json:"panels"`
	}
	if !readInputWithLimit(w, r, &input, 320<<10) {
		return
	}
	input.Title = strings.TrimSpace(input.Title)
	if input.Title == "" || utf8.RuneCountInString(input.Title) > 100 {
		utils.WriteJsonError(w, 400, errors.New("choose a dashboard name up to 100 characters"))
		return
	}
	if err := validatePanels(input.Panels); err != nil {
		utils.WriteJsonError(w, 400, err)
		return
	}
	ctx := r.Context()
	actor, _ := middlewares.Session(ctx)
	if input.Shared && !middlewares.HasPermission(ctx, "reports.share") {
		dashboardFailure(w, access.ErrDenied)
		return
	}
	id := r.PathValue("id")
	create := r.Method == http.MethodPost
	if !create && !eventID.MatchString(id) {
		dashboardFailure(w, pgx.ErrNoRows)
		return
	}
	panels, err := json.Marshal(input.Panels)
	if err != nil {
		dashboardFailure(w, err)
		return
	}
	var revision int
	err = h.access.ChangeWithPermission(ctx, actor, authorGrant, func(tx pgx.Tx) error {
		if create {
			err := tx.QueryRow(ctx, `INSERT INTO report_dashboards(owner_type,owner_id,title,shared,panels) VALUES($1,$2,$3,$4,$5) RETURNING id::text,revision`, actor.Type, actor.Id, input.Title, input.Shared, panels).Scan(&id, &revision)
			if err != nil {
				return err
			}
		} else {
			tag, err := tx.Exec(ctx, `INSERT INTO report_dashboard_history(dashboard_id,revision,title,panels,updated_at)
 SELECT id,revision,title,panels,updated_at FROM report_dashboards WHERE id=$1::text::uuid AND owner_type=$2 AND owner_id=$3 AND revision=$4 FOR UPDATE`, id, actor.Type, actor.Id, input.Revision)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return errConflict
			}
			err = tx.QueryRow(ctx, `UPDATE report_dashboards SET title=$2,shared=$3,panels=$4,revision=revision+1,updated_at=now()
 WHERE id=$1::text::uuid RETURNING revision`, id, input.Title, input.Shared, panels).Scan(&revision)
			if err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `DELETE FROM report_dashboard_history WHERE dashboard_id=$1::text::uuid AND revision<$2`, id, revision-20); err != nil {
				return err
			}
		}
		return access.Audit(ctx, tx, actor, "dashboard.saved", map[string]any{"id": id, "revision": revision, "shared": input.Shared})
	})
	if err != nil {
		dashboardFailure(w, err)
		return
	}
	utils.WriteJson(w, 200, map[string]any{"id": id, "revision": revision})
}
func (h handler) removeDashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	revision, ok := readPositive(w, r.URL.Query().Get("revision"), "revision")
	if !ok {
		return
	}
	if !eventID.MatchString(id) {
		dashboardFailure(w, pgx.ErrNoRows)
		return
	}
	actor, _ := middlewares.Session(ctx)
	err := h.access.ChangeWithPermission(ctx, actor, authorGrant, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM report_dashboards WHERE id=$1::text::uuid AND owner_type=$2 AND owner_id=$3 AND revision=$4`, id, actor.Type, actor.Id, revision)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errConflict
		}
		return access.Audit(ctx, tx, actor, "dashboard.deleted", map[string]any{"id": id})
	})
	if err != nil {
		dashboardFailure(w, err)
		return
	}
	w.WriteHeader(204)
}
func dashboardFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		utils.WriteJsonError(w, 404, errors.New("dashboard unavailable"))
	case errors.Is(err, errConflict):
		utils.WriteJsonError(w, 409, errors.New("dashboard changed, reload before saving"))
	case errors.Is(err, access.ErrDenied):
		utils.WriteJsonError(w, 403, errors.New("dashboard access required"))
	default:
		utils.WriteJsonError(w, 500, errors.New("dashboard request failed"))
	}
}

func (h handler) dashboardHistory(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	d, err := h.loadDashboard(ctx, r.PathValue("id"))
	if err != nil {
		dashboardFailure(w, err)
		return
	}
	if !d.Mine {
		dashboardFailure(w, access.ErrDenied)
		return
	}
	rows, err := h.db.Query(ctx, `SELECT title,revision,updated_at,panels FROM report_dashboard_history
 WHERE dashboard_id=$1::text::uuid ORDER BY revision DESC LIMIT 20`, d.ID)
	if err != nil {
		dashboardFailure(w, err)
		return
	}
	type version struct {
		Title    string           `json:"title"`
		Revision int              `json:"revision"`
		Updated  time.Time        `json:"updated"`
		Panels   []dashboardPanel `json:"panels"`
	}
	history, err := pgx.CollectRows(rows, pgx.RowToStructByPos[version])
	if err != nil {
		dashboardFailure(w, err)
		return
	}
	if history == nil {
		history = []version{}
	}
	utils.WriteJson(w, 200, history)
}
