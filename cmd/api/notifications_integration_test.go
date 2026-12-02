package api

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SufyaanKhateeb/college-placement-app-api/config"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/auth"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/forms"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/studentsync"
	"github.com/SufyaanKhateeb/college-placement-app-api/types"
)

type inboxItem struct {
	ID         int64
	Kind       string
	OccurredAt time.Time
	ReadAt     *time.Time
	Title      string
	Href       string
}

func TestNotificationInboxPostgres(t *testing.T) {
	ctx, pool, migration := isolatedTestDatabase(t)
	if err := migration.Up(); err != nil {
		t.Fatal(err)
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	previous := config.Env
	t.Cleanup(func() { config.Env = previous })
	config.Env.PrivateKey, config.Env.PublicKey = key, &key.PublicKey

	stamp := fmt.Sprintf("inbox-%d", time.Now().UnixNano())
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	cookies := make(map[string]string)
	addSession := func(name string, id int, adminMode bool) {
		t.Helper()
		token, err := (&auth.AuthService{}).SignJwt(time.Minute, types.CustomClaims{Id: id, Type: types.RoleUser, AdminMode: adminMode})
		if err != nil {
			t.Fatal(err)
		}
		cookies[name] = token
	}
	account := func(name string, adminMode bool) int {
		t.Helper()
		var id int
		if err := pool.QueryRow(ctx, `INSERT INTO app_user (firstname, lastname, email, password, verified)
			VALUES ('Inbox','Fixture',$1,'unused',true) RETURNING id`, stamp+"-"+name+"@example.invalid").Scan(&id); err != nil {
			t.Fatal(err)
		}
		addSession(name, id, adminMode)
		return id
	}
	owner := account("owner", false)
	delivered := account("non-applicant", false)
	account("outsider", false)
	reviewer := account("reviewer", true)
	addSession("reviewer-user-mode", reviewer, false)
	exec("INSERT INTO admin_memberships (user_id) VALUES ($1)", reviewer)
	var audienceRole int64
	if err := pool.QueryRow(ctx, "INSERT INTO access_roles (key,name) VALUES ($1,$1) RETURNING id", stamp).Scan(&audienceRole); err != nil {
		t.Fatal(err)
	}
	exec("INSERT INTO access_role_permissions VALUES ($1,'jobs.publish')", audienceRole)
	exec(`INSERT INTO admin_membership_roles SELECT $1::integer,id FROM access_roles WHERE key IN ('reviewer','form-manager')
		UNION ALL SELECT $1,$2`, reviewer, audienceRole)
	exec("INSERT INTO access_assignments VALUES ('user',$1,$3), ('user',$2,$3)", owner, delivered, audienceRole)

	const origin = "http://localhost:3000"
	handler := newHandler(pool, origin, studentsync.Settings{}, nil, nil, nil)
	request := func(session, method, route string, body any, want int) []byte {
		t.Helper()
		var payload []byte
		if body != nil {
			payload, _ = json.Marshal(body)
		}
		req := httptest.NewRequest(method, "/api/v1"+route, strings.NewReader(string(payload))).WithContext(ctx)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", origin)
		if session != "" {
			req.AddCookie(&http.Cookie{Name: "ACCESS_TOKEN", Value: cookies[session]})
		}
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, req)
		if resp.Code != want {
			t.Fatalf("%s %s %s: want %d, got %d %s", session, method, route, want, resp.Code, resp.Body)
		}
		return resp.Body.Bytes()
	}
	decode := func(data []byte, result any) {
		t.Helper()
		if err := json.Unmarshal(data, result); err != nil {
			t.Fatalf("decode %s: %v", data, err)
		}
	}
	list := func(session, query string) []inboxItem {
		t.Helper()
		var page struct{ Items []inboxItem }
		decode(request(session, "GET", "/notifications"+query, nil, 200), &page)
		return page.Items
	}
	assertUnread := func(session string, want int) {
		t.Helper()
		var result struct{ Count int }
		decode(request(session, "GET", "/notifications/unread", nil, 200), &result)
		if result.Count != want {
			t.Fatalf("%s unread: want %d, got %d", session, want, result.Count)
		}
	}
	assertKinds := func(session string, want ...string) []inboxItem {
		t.Helper()
		matches := list(session, "")
		kinds := make([]string, len(matches))
		for i, item := range matches {
			kinds[i] = item.Kind
		}
		if !slices.Equal(kinds, want) {
			t.Fatalf("%s inbox: want %v, got %v", session, want, kinds)
		}
		return matches
	}
	createForm := func(isJob bool, title string) int64 {
		t.Helper()
		var form forms.Form
		decode(request("reviewer", "POST", "/admin/forms", map[string]bool{"jobApplication": isJob}, 201), &form)
		formPath := fmt.Sprintf("/admin/forms/%d", form.ID)
		draft := forms.Definition{Title: title, Fields: []forms.Field{{ID: "answer", Label: "Answer", Type: "text", Required: true}}}
		request("reviewer", "PUT", formPath+"/draft", map[string]any{"revision": form.Revision, "draft": draft}, 200)
		request("reviewer", "POST", formPath+"/versions", map[string]int64{"revision": form.Revision + 1}, 201)
		return form.ID
	}

	request("", "GET", "/notifications", nil, 401)
	var job struct{ ID, Revision int64 }
	decode(request("reviewer", "POST", "/admin/jobs", map[string]string{
		"kind": "job", "title": stamp + " job", "company": "Fixture company", "description": "Fixture description",
	}, 201), &job)
	jobID := job.ID
	jobURL := fmt.Sprintf("/jobs/%d", jobID)
	publication := map[string]any{"revision": job.Revision, "audience": map[string]any{"roleIds": []int64{audienceRole}}}
	request("reviewer", "PUT", "/admin"+jobURL+"/publication", publication, 200)
	request("reviewer", "PUT", "/admin"+jobURL+"/publication", publication, 200)
	delivery := assertKinds("owner", "job_delivered")[0]
	assertKinds("non-applicant", "job_delivered")
	assertKinds("outsider")
	assertUnread("owner", 1)
	if delivery.Href != jobURL || delivery.ReadAt != nil {
		t.Fatalf("invalid job notification: %+v", delivery)
	}
	markURL := fmt.Sprintf("/notifications/%d/read", delivery.ID)
	request("non-applicant", "PATCH", markURL, nil, 404)
	request("owner", "PATCH", markURL, nil, 204)
	readAt := assertKinds("owner", "job_delivered")[0].ReadAt
	request("owner", "PATCH", markURL, nil, 204)
	if secondRead := assertKinds("owner", "job_delivered")[0].ReadAt; readAt == nil || secondRead == nil || !readAt.Equal(*secondRead) {
		t.Fatal("marking read twice should preserve the first read timestamp")
	}
	assertUnread("owner", 0)
	request("owner", "GET", jobURL, nil, 200)
	request("outsider", "GET", jobURL, nil, 404)

	request("owner", "PUT", jobURL+"/application", nil, 200)
	jobFormID := createForm(true, stamp+" questions")
	change := map[string]any{"revision": 1, "applicationFormId": jobFormID, "applicationFormVersion": 1}
	editURL := "/admin" + jobURL + "/application-details"
	request("reviewer", "PUT", editURL, change, 200)
	request("reviewer", "PUT", editURL, change, 200)
	questionUpdate := assertKinds("owner", "application_questions_changed", "job_delivered")[0]
	assertKinds("non-applicant", "job_delivered")
	if questionUpdate.Href != jobURL+"/application" || questionUpdate.OccurredAt.Before(delivery.OccurredAt) {
		t.Fatalf("invalid application follow-up: %+v", questionUpdate)
	}
	change["revision"], change["applicationInstructions"] = 2, "Notes only"
	request("reviewer", "PUT", editURL, change, 200)
	if again := assertKinds("owner", "application_questions_changed", "job_delivered")[0]; again.ID != questionUpdate.ID {
		t.Fatal("notes edit replaced the question notification")
	}
	// A new form version with the same questions should keep the existing alert.
	exec(`INSERT INTO form_versions (form_id,version,definition)
		SELECT form_id,2,jsonb_set(definition,'{title}','"Renamed questions"') FROM form_versions WHERE form_id=$1 AND version=1`, jobFormID)
	exec("UPDATE forms SET published_version=2 WHERE id=$1", jobFormID)
	change["revision"], change["applicationFormVersion"] = 3, 2
	request("reviewer", "PUT", editURL, change, 200)
	if renamed := assertKinds("owner", "application_questions_changed", "job_delivered")[0]; renamed.ID != questionUpdate.ID {
		t.Fatal("form title edit replaced the question notification")
	}
	exec(`INSERT INTO form_versions (form_id,version,definition)
		SELECT form_id,3,jsonb_set(definition,'{fields,0,label}','"Changed question"') FROM form_versions WHERE form_id=$1 AND version=2`, jobFormID)
	exec("UPDATE forms SET published_version=3 WHERE id=$1", jobFormID)
	change["revision"], change["applicationFormVersion"] = 4, 3
	request("reviewer", "PUT", editURL, change, 200)
	if changed := assertKinds("owner", "application_questions_changed", "job_delivered")[0]; changed.ID == questionUpdate.ID {
		t.Fatal("changed questions did not replace the pending notification")
	}
	exec("UPDATE app_user SET verified=false WHERE id=$1", owner)
	assertKinds("owner")
	assertUnread("owner", 0)
	request("owner", "PATCH", markURL, nil, 404)
	request("owner", "GET", jobURL, nil, 404)
	request("owner", "GET", questionUpdate.Href, nil, 404)
	exec("UPDATE app_user SET verified=true WHERE id=$1", owner)
	request("owner", "PUT", questionUpdate.Href, map[string]any{
		"update": true, "formId": jobFormID, "version": 3, "values": map[string]string{"answer": "Updated"},
	}, 200)
	assertKinds("owner", "job_delivered")
	assertUnread("owner", 0)
	request("owner", "GET", "/my-applications", nil, 200)

	formID := createForm(false, stamp+" enrolment")
	formURL := fmt.Sprintf("/forms/%d", formID)
	submit := map[string]any{"version": 1, "values": map[string]string{"answer": "Original"}}
	var submission struct{ ID int64 }
	decode(request("owner", "POST", formURL+"/submissions", submit, 201), &submission)
	submissionID := submission.ID
	request("owner", "POST", formURL+"/submissions", submit, 409)
	review := assertKinds("reviewer", "form_submitted")[0]
	assertKinds("reviewer-user-mode")
	assertKinds("outsider")
	if review.Href != fmt.Sprintf("/admin/submissions/%d", submissionID) {
		t.Fatalf("wrong reviewer destination: %+v", review)
	}
	request("reviewer", "GET", review.Href, nil, 200)
	request("outsider", "GET", review.Href, nil, 403)
	decision := map[string]any{"revision": 1, "decision": "changes_requested", "changes": map[string]string{"answer": "Please revise"}}
	request("reviewer", "PATCH", review.Href, decision, 200)
	request("reviewer", "PATCH", review.Href, decision, 409)
	feedback := assertKinds("owner", "form_changes_requested", "job_delivered")[0]
	if feedback.Href != formURL {
		t.Fatalf("wrong student feedback destination: %+v", feedback)
	}
	request("owner", "GET", feedback.Href, nil, 200)
	submit["revision"] = 2
	request("owner", "PUT", formURL+"/submissions/mine", submit, 200)
	request("owner", "PUT", formURL+"/submissions/mine", submit, 409)
	assertKinds("reviewer", "form_resubmitted", "form_submitted")
	approval := map[string]any{"revision": 3, "decision": "approved"}
	request("reviewer", "PATCH", review.Href, approval, 200)
	request("reviewer", "PATCH", review.Href, approval, 409)
	approved := assertKinds("owner", "form_approved", "form_changes_requested", "job_delivered")[0]
	if older := list("owner", fmt.Sprintf("?before=%d", approved.ID)); len(older) != 2 || older[0].ID != feedback.ID || older[1].ID != delivery.ID {
		t.Fatalf("unexpected older notifications: %v", older)
	}
	assertUnread("owner", 2)
	assertKinds("outsider")

	exec(`DELETE FROM admin_membership_roles WHERE user_id=$1 AND role_id=(SELECT id FROM access_roles WHERE key='reviewer')`, reviewer)
	assertKinds("reviewer")
	request("reviewer", "PATCH", fmt.Sprintf("/notifications/%d/read", review.ID), nil, 404)
	request("reviewer", "GET", review.Href, nil, 403)
	exec(`DELETE FROM access_assignments WHERE account_type='user' AND account_id=$1
		AND role_id=(SELECT id FROM access_roles WHERE key='member')`, owner)
	assertKinds("owner", "job_delivered")
	assertUnread("owner", 0)
	request("owner", "PATCH", fmt.Sprintf("/notifications/%d/read", feedback.ID), nil, 404)
	request("owner", "GET", feedback.Href, nil, 403)
	request("owner", "GET", feedback.Href+"/submissions/mine", nil, 403)

	if items := list("owner", fmt.Sprintf("?before=%d", delivery.ID)); len(items) != 0 {
		t.Fatalf("cursor returned older results: %v", items)
	}
}
