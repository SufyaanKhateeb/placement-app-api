package jobs

import (
	"errors"
	"net/http"
	"regexp"
	"time"

	"github.com/SufyaanKhateeb/college-placement-app-api/middlewares"
	"github.com/SufyaanKhateeb/college-placement-app-api/utils"
)

var eventID = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$")

type observation struct {
	Version  int       `json:"version"`
	ID       string    `json:"id"`
	Job      int64     `json:"job"`
	Event    string    `json:"event"`
	At       time.Time `json:"at"`
	Duration int       `json:"duration"`
}

func (e observation) valid(now time.Time) bool {
	if e.Version != 1 || !eventID.MatchString(e.ID) || e.Job < 1 || e.At.After(now.Add(time.Second)) || e.At.Before(now.Add(-24*time.Hour)) {
		return false
	}
	switch e.Event {
	case "post_impression", "post_opened", "application_started", "apply_clicked":
		return e.Duration == 0
	case "active_view":
		return e.Duration > 0 && e.Duration <= 15000
	}
	return false
}
func (h handler) observe(w http.ResponseWriter, r *http.Request) {
	var e observation
	if !readInputWithLimit(w, r, &e, 512) {
		return
	}
	session, _ := middlewares.Session(r.Context())
	if session.IsAdmin() || !e.valid(time.Now()) {
		utils.WriteJsonError(w, 400, errors.New("invalid observation"))
		return
	}
	surface := "detail"
	if e.Event == "post_impression" {
		surface = "feed"
	}
	_, err := h.db.Exec(r.Context(), "SELECT record_activity($1,$2,$3,$4,$5::text::uuid,$6,$7)", session.Id, e.Job, e.Event, surface, e.ID, e.At, e.Duration)
	if err != nil {
		utils.WriteJsonError(w, 503, errors.New("activity unavailable"))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (h handler) attachmentOpened(r *http.Request, jobID int64) {
	s, ok := middlewares.Session(r.Context())
	if !ok || s.IsAdmin() {
		return
	}
	_, _ = h.db.Exec(r.Context(), "SELECT record_activity($1,$2,'attachment_opened','server')", s.Id, jobID)
}
