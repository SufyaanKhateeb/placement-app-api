package jobs

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/SufyaanKhateeb/college-placement-app-api/middlewares"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/access"
	"github.com/SufyaanKhateeb/college-placement-app-api/types"
	"github.com/SufyaanKhateeb/college-placement-app-api/utils"
	"github.com/jackc/pgx/v5"
)

// /jobs keeps its original numeric cursor for existing clients. Feed consumers
// follow publication order even when an older draft was published more recently.
const feedPath = "/api/v1/feed"

func (h handler) registerFeed(mux *http.ServeMux, auth types.AuthService) {
	session := middlewares.Authenticate(auth, h.access.Resolve, "")
	guard := func(next http.HandlerFunc) http.Handler {
		return session(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			viewer, _ := middlewares.Session(r.Context())
			if viewer.IsAdmin() && !middlewares.HasPermission(r.Context(), access.ViewStaffFeed) {
				respond(w, http.StatusForbidden, nil, access.ErrDenied)
				return
			}
			next(w, r)
		})
	}
	mux.Handle("GET "+feedPath+"/{id}/replies", guard(h.replies))
	mux.Handle("POST "+feedPath+"/{id}/discussion", guard(h.write(h.discussion)))
	mux.Handle("GET "+feedPath, guard(h.workspaceFeed))
	mux.Handle("GET "+feedPath+"/{id}", guard(h.feedPost))
	mux.Handle("PUT "+feedPath+"/{id}/bookmark", guard(h.write(h.bookmark)))
	mux.Handle("DELETE "+feedPath+"/{id}/bookmark", guard(h.write(h.bookmark)))
}

type feedItem struct {
	deliveredOpportunity
	Engagement     engagement `json:"engagement"`
	Saved          bool       `json:"saved"`
	RecipientCount *int       `json:"recipientCount,omitempty"`
}

type feedPage struct {
	Items      []feedItem `json:"items"`
	NextBefore string     `json:"nextBefore,omitempty"`
}

type publicationCursor struct {
	PublishedAt *time.Time
	ID          int64
}

func (c publicationCursor) String() string {
	return c.PublishedAt.UTC().Format(time.RFC3339Nano) + "," + strconv.FormatInt(c.ID, 10)
}

func parsePublicationCursor(raw string) (publicationCursor, error) {
	if raw == "" {
		return publicationCursor{}, nil
	}
	stamp, key, _ := strings.Cut(raw, ",")
	at, timeErr := time.Parse(time.RFC3339Nano, stamp)
	id, idErr := strconv.ParseInt(key, 10, 64)
	if timeErr != nil || idErr != nil || id <= 0 || at.Year() < 1 {
		return publicationCursor{}, errors.New("invalid feed cursor")
	}
	return publicationCursor{&at, id}, nil
}

// The same visibility rule protects the timeline, direct links and both
// bookmark writes. A bookmark cannot make a post visible by itself.
func feedScope(staff bool) string {
	const membership = `
        JOIN organization_memberships m ON m.organization_id=j.organization_id
          AND m.account_type=$2 AND m.account_id=$1 AND m.revoked_at IS NULL
        WHERE j.organization_id=active_organization_id() AND `
	if staff {
		return " FROM job_opportunities j" + membership + "j.published_at IS NOT NULL AND j.deleted_at IS NULL"
	}
	return deliveredJoins + membership + "d.user_id=$1 AND " + deliveredEligibilitySQL
}

const bookmarkedSQL = `EXISTS (
    SELECT 1 FROM feed_bookmarks b
    WHERE b.organization_id=j.organization_id AND b.job_id=j.id
      AND b.account_id=$1 AND b.account_type=$2 AND b.staff_mode=$3
)`

func feedSelect(r *http.Request, staff bool) string {
	personal := "a.applied_at, COALESCE(a.form_self_reported, false), " + eligibilitySQL
	count := "NULL::integer"
	if staff {
		// No applicant data, private eligibility decisions or recipient lists in staff mode.
		personal = "NULL::timestamptz, false, ''::text"
		if middlewares.HasPermission(r.Context(), access.PublishJobs) {
			count = "j.recipient_count"
		}
	}
	return "SELECT " + visibleColumns + ", (" + acceptsApplicationsSQL + "), " + personal +
		", " + bookmarkedSQL + ", " + count + ", " + engagementSQL(canModerate(r)) + feedScope(staff)
}

func scanFeedItem(row pgx.Row) (feedItem, error) {
	var item feedItem
	err := row.Scan(append(item.destinations(), &item.AcceptsApplications, &item.AppliedAt,
		&item.FormSelfReported, &item.EligibilityReason, &item.Saved, &item.RecipientCount, &item.Engagement)...)
	return item, err
}

func (h handler) workspaceFeed(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	view := q.Get("view")
	if view != "" && view != "latest" && view != "saved" && view != "jobs" && !(view == "reported" && canModerate(r)) {
		utils.WriteJsonError(w, http.StatusBadRequest, errors.New("invalid feed view"))
		return
	}
	cursor, err := parsePublicationCursor(q.Get("before"))
	if err != nil {
		utils.WriteJsonError(w, http.StatusBadRequest, err)
		return
	}
	viewer, _ := middlewares.Session(r.Context())
	sql := feedSelect(r, viewer.IsAdmin())
	switch view {
	case "reported":
		sql += " AND EXISTS (SELECT 1 FROM feed_reports fr WHERE fr.job_id=j.id AND fr.resolved_at IS NULL)"
	case "jobs":
		sql += " AND j.post_kind='job'"
	case "saved":
		sql += " AND " + bookmarkedSQL
	}
	rows, err := h.db.Query(r.Context(), sql+`
        AND ($4::timestamptz IS NULL OR (j.published_at,j.id)<($4,$5::bigint))
        ORDER BY j.published_at DESC,j.id DESC LIMIT $6`,
		viewer.Id, viewer.Type, viewer.IsAdmin(), cursor.PublishedAt, cursor.ID, pageSize+1)
	var result feedPage
	if err == nil {
		result.Items, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (feedItem, error) { return scanFeedItem(row) })
		if len(result.Items) > pageSize {
			result.Items = result.Items[:pageSize]
			last := result.Items[pageSize-1]
			result.NextBefore = publicationCursor{last.PublishedAt, last.ID}.String()
		}
	}
	respond(w, http.StatusOK, result, err)
}

func (h handler) feedPost(w http.ResponseWriter, r *http.Request) {
	id, ok := readPositive(w, r.PathValue("id"), "post ID")
	if !ok {
		return
	}
	viewer, _ := middlewares.Session(r.Context())
	item, err := scanFeedItem(h.db.QueryRow(r.Context(), feedSelect(r, viewer.IsAdmin())+" AND j.id=$4",
		viewer.Id, viewer.Type, viewer.IsAdmin(), id))
	respond(w, http.StatusOK, item, err)
}

func (h handler) bookmark(w http.ResponseWriter, r *http.Request) {
	id, ok := readPositive(w, r.PathValue("id"), "post ID")
	if !ok {
		return
	}
	viewer, _ := middlewares.Session(r.Context())
	change := `INSERT INTO feed_bookmarks(organization_id,account_id,account_type,staff_mode,job_id)
        SELECT organization_id,$1,$2,$3,id FROM visible ON CONFLICT DO NOTHING`
	if r.Method == http.MethodDelete {
		change = `DELETE FROM feed_bookmarks b USING visible v
            WHERE b.organization_id=v.organization_id AND b.job_id=v.id
              AND b.account_id=$1 AND b.account_type=$2 AND b.staff_mode=$3`
	}
	// Return 204 for repeated writes, but never report success for an inaccessible post.
	var visible bool
	err := h.db.QueryRow(r.Context(),
		"WITH visible AS (SELECT j.organization_id,j.id"+feedScope(viewer.IsAdmin())+
			" AND j.id=$4), changed AS ("+change+") SELECT true FROM visible",
		viewer.Id, viewer.Type, viewer.IsAdmin(), id).Scan(&visible)
	if err != nil {
		respond(w, 0, nil, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
