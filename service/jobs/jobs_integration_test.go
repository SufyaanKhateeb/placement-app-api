package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/SufyaanKhateeb/college-placement-app-api/types"
	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type fixtureSessions struct {
	types.AuthService
	claims map[string]types.CustomClaims
}

func (s fixtureSessions) VerifyToken(cookie string) (*jwt.Token, error) {
	claims, ok := s.claims[cookie]
	return &jwt.Token{Valid: ok, Claims: &claims}, nil
}

func TestJobPublicationAndApplicationsPostgres(t *testing.T) {
	database := os.Getenv("PLACEMENT_TEST_DATABASE_URL")
	if database == "" {
		t.Skip("requires a migrated test database in PLACEMENT_TEST_DATABASE_URL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, database)
	if err != nil {
		t.Fatal("could not configure test database")
	}
	t.Cleanup(pool.Close)

	fixture := fmt.Sprintf("jobs-%d", time.Now().UnixNano())
	sessions := fixtureSessions{claims: make(map[string]types.CustomClaims)}
	var jobs, roles []int64
	var formID, submissionID int64
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		run := func(query string, args ...any) {
			if _, err := pool.Exec(cleanup, query, args...); err != nil {
				t.Errorf("clean job fixture: %v", err)
			}
		}
		run("DELETE FROM access_audit WHERE action IN ('job.published', 'job.application_details.updated') AND (detail->>'jobId')::bigint=ANY($1::bigint[])", jobs)
		run("DELETE FROM job_opportunities WHERE id=ANY($1::bigint[])", jobs)
		run("DELETE FROM form_verifications WHERE submission_id=$1", submissionID)
		run("DELETE FROM form_submissions WHERE id=$1", submissionID)
		run("DELETE FROM form_versions WHERE form_id=$1", formID)
		run("DELETE FROM forms WHERE id=$1", formID)
		run("DELETE FROM app_user WHERE email LIKE $1", fixture+"-%@example.invalid")
		run("DELETE FROM access_roles WHERE id=ANY($1::bigint[])", roles)
	})
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	account := func(name string, verified, admin bool) int {
		t.Helper()
		var id int
		err := pool.QueryRow(ctx, `INSERT INTO app_user (firstname, lastname, email, password, verified)
			VALUES ('Job', 'Fixture', $1, 'unused', $2) RETURNING id`,
			fixture+"-"+name+"@example.invalid", verified).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		if admin {
			exec("INSERT INTO admin_memberships (user_id) VALUES ($1)", id)
		}
		sessions.claims[name] = types.CustomClaims{Id: id, Type: types.RoleUser, AdminMode: admin}
		return id
	}
	role := func(name string, eligible bool, permission string) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, `INSERT INTO access_roles (key,name,approval_eligible)
			VALUES ($1,$2,$3) RETURNING id`, fixture+"-"+name, name, eligible).Scan(&id); err != nil {
			t.Fatal(err)
		}
		roles = append(roles, id)
		exec("INSERT INTO access_role_permissions VALUES ($1,$2)", id, permission)
		return id
	}
	publisher := account("publisher", false, true)
	viewer := account("applicant-viewer", false, true)
	account("denied-admin", false, true)
	verified := account("verified", true, false)
	roleOnly := account("role-only", true, false)
	unverifiedRole := account("unverified-role", false, false)
	overlap := account("overlap", true, false)
	approval := account("approval", false, false)
	outsider := account("outsider", false, false)
	publisherRole := role("publisher", false, "jobs.publish")
	viewerRole := role("applicant-viewer", false, "jobs.applicants.view")
	firstRole := role("audience-one", true, "forms.browse")
	secondRole := role("audience-two", true, "forms.browse")
	exec("INSERT INTO admin_membership_roles VALUES ($1,$2)", publisher, publisherRole)
	exec("INSERT INTO admin_membership_roles VALUES ($1,$2)", viewer, viewerRole)
	exec("INSERT INTO access_assignments VALUES ('user',$1,$2)", roleOnly, viewerRole)
	exec("INSERT INTO access_assignments VALUES ('user',$1,$2)", outsider, publisherRole)
	exec("INSERT INTO access_assignments VALUES ('user',$1,$3), ('user',$2,$3), ('user',$2,$4)",
		roleOnly, overlap, firstRole, secondRole)
	exec("INSERT INTO access_assignments VALUES ('user',$1,$2)", unverifiedRole, firstRole)
	const verificationForm = `{"title":"Job fixture verification","description":"","fields":[{"id":"note","label":"Note","type":"text","required":false}]}`
	if err := pool.QueryRow(ctx, "INSERT INTO forms (draft) VALUES ($1::jsonb) RETURNING id", verificationForm).Scan(&formID); err != nil {
		t.Fatal(err)
	}
	exec("INSERT INTO form_versions (form_id,version,definition) VALUES ($1,1,$2::jsonb)", formID, verificationForm)
	if err := pool.QueryRow(ctx, `INSERT INTO form_submissions (form_id,user_id,form_version,answers,status)
		VALUES ($1,$2,1,'{}','approved') RETURNING id`, formID, approval).Scan(&submissionID); err != nil {
		t.Fatal(err)
	}
	exec("INSERT INTO form_verifications (submission_id, access_role_id) VALUES ($1,$2)", submissionID, firstRole)

	mux := http.NewServeMux()
	RegisterRoutes(mux, pool, sessions, "https://example.invalid")
	request := func(method, path, who, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctx)
		r.Header.Set("Content-Type", "application/json")
		if who != "" {
			r.AddCookie(&http.Cookie{Name: "ACCESS_TOKEN", Value: who})
		}
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, r)
		return response
	}
	check := func(response *httptest.ResponseRecorder, status int) {
		t.Helper()
		if response.Code != status {
			t.Fatalf("got HTTP %d, want %d: %s", response.Code, status, response.Body)
		}
	}
	readJob := func(response *httptest.ResponseRecorder, status int) adminOpportunity {
		t.Helper()
		check(response, status)
		var job adminOpportunity
		if err := json.Unmarshal(response.Body.Bytes(), &job); err != nil {
			t.Fatal(err)
		}
		return job
	}
	newJob := func(body string) adminOpportunity {
		t.Helper()
		response := request(http.MethodPost, adminPath, "publisher", body)
		job := readJob(response, http.StatusCreated)
		jobs = append(jobs, job.ID)
		if response.Header().Get("Location") != fmt.Sprintf("%s/%d", adminPath, job.ID) {
			t.Fatal("unexpected job creation location")
		}
		return job
	}
	check(request(http.MethodPost, adminPath, "", "{}"), http.StatusUnauthorized)
	check(request(http.MethodPost, adminPath, "denied-admin", "{}"), http.StatusForbidden)
	check(request(http.MethodPost, adminPath, "outsider", "{}"), http.StatusForbidden)
	check(request(http.MethodGet, adminPath+"/audience-roles", "publisher", ""), http.StatusOK)

	previewPath := adminPath + "/audience-preview"
	roleTarget := fmt.Sprintf(`{"roleIds":[%d,%d,%d]}`, secondRole, firstRole, firstRole)
	verifiedTarget := `{"verifiedUsers":true}`
	combinedTarget := fmt.Sprintf(`{"verifiedUsers":true,"roleIds":[%d,%d]}`, firstRole, secondRole)
	check(request(http.MethodPost, previewPath, "denied-admin", roleTarget), http.StatusForbidden)
	check(request(http.MethodPost, previewPath, "outsider", roleTarget), http.StatusForbidden)
	check(request(http.MethodPost, previewPath, "publisher", "{}"), http.StatusBadRequest)
	check(request(http.MethodPost, previewPath, "publisher", `{"roleIds":[9223372036854775807]}`), http.StatusBadRequest)
	estimate := func(target string) int64 {
		t.Helper()
		response := request(http.MethodPost, previewPath, "publisher", target)
		check(response, http.StatusOK)
		var result struct {
			RecipientCount int64 `json:"recipientCount"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result.RecipientCount
	}
	if got := estimate(roleTarget); got != 3 {
		t.Fatalf("role preview counted %d recipients, want 3", got)
	}
	if got := estimate(verifiedTarget); got < 3 {
		t.Fatalf("verified preview counted %d recipients, want at least 3", got)
	}
	if got := estimate(combinedTarget); got < 4 {
		t.Fatalf("combined preview counted %d recipients, want at least 4", got)
	}

	const details = `{"company":"Example Company","title":"Summer internship","description":"Work with the team.","deadline":"2030-08-01T12:00:00Z","applicationInstructions":"Contact placement office"}`
	job := newJob("{}")
	adminDetail := fmt.Sprintf("%s/%d", adminPath, job.ID)
	userDetail := fmt.Sprintf("/api/v1/jobs/%d", job.ID)
	publication := adminDetail + "/publication"
	combined := fmt.Sprintf(`{"revision":2,"audience":{"verifiedUsers":true,"roleIds":[%d,%d,%d]}}`, secondRole, firstRole, firstRole)
	check(request(http.MethodPut, publication, "denied-admin", combined), http.StatusForbidden)
	check(request(http.MethodPut, publication, "publisher", `{"revision":1,"audience":{"verifiedUsers":true}}`), http.StatusBadRequest)
	check(request(http.MethodGet, userDetail, "verified", ""), http.StatusNotFound)
	check(request(http.MethodPut, userDetail+"/application", "verified", ""), http.StatusNotFound)
	updated := readJob(request(http.MethodPut, adminDetail+"/draft", "publisher", `{"revision":1,`+details[1:]), http.StatusOK)
	if updated.Revision != 2 || updated.Deadline == nil {
		t.Fatalf("updated draft missing fields: %+v", updated)
	}
	check(request(http.MethodPut, publication, "publisher", `{"revision":1,"audience":{"verifiedUsers":true}}`), http.StatusConflict)
	check(request(http.MethodPut, publication, "publisher", `{"revision":2,"audience":{"roleIds":[9223372036854775807]}}`), http.StatusBadRequest)

	results := make(chan *httptest.ResponseRecorder, 2)
	for i := 0; i < cap(results); i++ {
		go func() { results <- request(http.MethodPut, publication, "publisher", combined) }()
	}
	first := readJob(<-results, http.StatusOK)
	second := readJob(<-results, http.StatusOK)
	// Other integration packages can have verified fixtures in the same database.
	if first.PublishedAt == nil || second.PublishedAt == nil || !first.PublishedAt.Equal(*second.PublishedAt) ||
		first.PublishedBy == nil || first.PublishedBy.AccountID != publisher ||
		first.Audience == nil || len(first.Audience.RoleIDs) != 2 || first.RecipientCount < 4 ||
		first.RecipientCount != second.RecipientCount {
		t.Fatalf("unexpected publication receipt: %+v", first)
	}
	check(request(http.MethodPut, publication, "publisher", `{"revision":2,"audience":{"verifiedUsers":true}}`), http.StatusConflict)
	check(request(http.MethodPut, adminDetail+"/draft", "publisher", `{"revision":2}`), http.StatusConflict)
	for _, who := range []string{"verified", "role-only", "overlap", "approval"} {
		result := request(http.MethodGet, userDetail, who, "")
		check(result, http.StatusOK)
		if strings.Contains(result.Body.String(), "audience") || strings.Contains(result.Body.String(), "publishedBy") {
			t.Fatal("private publication fields leaked to recipient")
		}
		feed := request(http.MethodGet, "/api/v1/jobs", who, "")
		check(feed, http.StatusOK)
		if !strings.Contains(feed.Body.String(), "Summer internship") {
			t.Fatalf("feed did not include delivered job for %s", who)
		}
	}
	check(request(http.MethodGet, userDetail, "outsider", ""), http.StatusNotFound)
	outsideFeed := request(http.MethodGet, "/api/v1/jobs", "outsider", "")
	check(outsideFeed, http.StatusOK)
	if strings.TrimSpace(outsideFeed.Body.String()) != `{"items":[]}` {
		t.Fatalf("unexpected feed for an excluded account: %s", outsideFeed.Body)
	}
	check(request(http.MethodGet, userDetail, "unverified-role", ""), http.StatusNotFound)
	unverifiedFeed := request(http.MethodGet, "/api/v1/jobs", "unverified-role", "")
	check(unverifiedFeed, http.StatusOK)
	if strings.TrimSpace(unverifiedFeed.Body.String()) != `{"items":[]}` {
		t.Fatalf("unexpected feed for an unverified role member: %s", unverifiedFeed.Body)
	}
	var unverifiedDelivery bool
	if err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM job_deliveries WHERE job_id=$1 AND user_id=$2)",
		job.ID, unverifiedRole).Scan(&unverifiedDelivery); err != nil || unverifiedDelivery {
		t.Fatalf("unverified role member received a delivery: %t, %v", unverifiedDelivery, err)
	}

	// A delivered post is hidden if the recipient loses placement verification.
	exec("UPDATE app_user SET verified=false WHERE id=$1", roleOnly)
	check(request(http.MethodGet, userDetail, "role-only", ""), http.StatusNotFound)
	lostVerificationFeed := request(http.MethodGet, "/api/v1/jobs", "role-only", "")
	check(lostVerificationFeed, http.StatusOK)
	if strings.TrimSpace(lostVerificationFeed.Body.String()) != `{"items":[]}` {
		t.Fatalf("unexpected feed after loss of verification: %s", lostVerificationFeed.Body)
	}
	exec("UPDATE app_user SET verified=true WHERE id=$1", roleOnly)
	check(request(http.MethodGet, userDetail, "role-only", ""), http.StatusOK)

	// Later role grants and verification do not change the publication snapshot.
	exec("INSERT INTO access_assignments VALUES ('user',$1,$2)", outsider, firstRole)
	exec("UPDATE app_user SET verified=true WHERE id=$1", outsider)
	check(request(http.MethodGet, userDetail, "outsider", ""), http.StatusNotFound)
	var eventCount, matchingCount int
	if err := pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE detail->>'recipientCount'=$2)
		FROM access_audit WHERE action='job.published' AND detail->>'jobId'=$1`,
		fmt.Sprint(job.ID), fmt.Sprint(first.RecipientCount)).Scan(&eventCount, &matchingCount); err != nil || eventCount != 1 || matchingCount != 1 {
		t.Fatalf("expected one matching publication audit event, got %d of %d: %v", matchingCount, eventCount, err)
	}
	for _, tc := range []struct {
		audienceJSON      string
		allowed, excluded string
	}{
		{fmt.Sprintf(`{"roleIds":[%d]}`, firstRole), "role-only", "verified"},
		{`{"verifiedUsers":true}`, "verified", "unverified-role"},
	} {
		post := newJob(details)
		response := request(http.MethodPut, fmt.Sprintf("%s/%d/publication", adminPath, post.ID), "publisher",
			`{"revision":1,"audience":`+tc.audienceJSON+`}`)
		check(response, http.StatusOK)
		detail := fmt.Sprintf("/api/v1/jobs/%d", post.ID)
		check(request(http.MethodGet, detail, tc.allowed, ""), http.StatusOK)
		check(request(http.MethodGet, detail, tc.excluded, ""), http.StatusNotFound)
	}
	check(request(http.MethodPost, adminPath, "publisher", `{"kind":"invalid"}`), http.StatusBadRequest)
	plain := newJob(`{"kind":"post"}`)
	plainPath := fmt.Sprintf("%s/%d", adminPath, plain.ID)
	plainTarget := `{"audience":{"verifiedUsers":true},"revision":`
	check(request(http.MethodPut, plainPath+"/publication", "publisher", plainTarget+`1}`), http.StatusBadRequest)
	plain = readJob(request(http.MethodPut, plainPath+"/draft", "publisher",
		`{"revision":1,"kind":"post","description":"Campus briefing 🎓","location":"Room 104"}`), http.StatusOK)
	if plain.Kind != "post" || plain.Location != "Room 104" || plain.Company != "" || plain.Title != "" {
		t.Fatalf("unexpected plain draft: %+v", plain)
	}
	check(request(http.MethodPut, plainPath+"/publication", "publisher", plainTarget+`2}`), http.StatusOK)
	plainDetail := fmt.Sprintf("/api/v1/jobs/%d", plain.ID)
	deliveredPlain := request(http.MethodGet, plainDetail, "verified", "")
	check(deliveredPlain, http.StatusOK)
	var studentPost opportunity
	if err := json.Unmarshal(deliveredPlain.Body.Bytes(), &studentPost); err != nil ||
		studentPost.Kind != "post" || studentPost.Description != "Campus briefing 🎓" || studentPost.Location != "Room 104" {
		t.Fatalf("unexpected delivered plain post: %+v, %v", studentPost, err)
	}
	check(request(http.MethodGet, plainDetail, "unverified-role", ""), http.StatusNotFound)

	applicationPath := userDetail + "/application"
	applicantsPath := adminDetail + "/applicants"
	check(request(http.MethodPut, applicationPath, "", ""), http.StatusUnauthorized)
	check(request(http.MethodPut, applicationPath, "outsider", ""), http.StatusNotFound)
	check(request(http.MethodPut, plainDetail+"/application", "verified", ""), http.StatusConflict)
	check(request(http.MethodGet, applicantsPath, "publisher", ""), http.StatusForbidden)
	check(request(http.MethodGet, applicantsPath, "role-only", ""), http.StatusForbidden)
	check(request(http.MethodGet, adminDetail, "applicant-viewer", ""), http.StatusForbidden)
	check(request(http.MethodGet, adminPath, "denied-admin", ""), http.StatusForbidden)
	viewerJobs := request(http.MethodGet, adminPath, "applicant-viewer", "")
	check(viewerJobs, http.StatusOK)
	if !strings.Contains(viewerJobs.Body.String(), "Summer internship") || strings.Contains(viewerJobs.Body.String(), "Campus briefing") {
		t.Fatalf("applicant viewer should only see published opportunities: %s", viewerJobs.Body)
	}

	readApplications := func(before string) applicantPage {
		t.Helper()
		response := request(http.MethodGet, applicantsPath+before, "applicant-viewer", "")
		check(response, http.StatusOK)
		var result applicantPage
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	if empty := readApplications(""); empty.Items == nil || len(empty.Items) != 0 {
		t.Fatalf("expected an empty applicant list, got %+v", empty)
	}

	for i := 0; i < cap(results); i++ {
		go func() { results <- request(http.MethodPut, applicationPath, "approval", "") }()
	}
	var appliedAt time.Time
	for i := 0; i < cap(results); i++ {
		response := <-results
		check(response, http.StatusOK)
		var receipt applicationReceipt
		if err := json.Unmarshal(response.Body.Bytes(), &receipt); err != nil || receipt.AppliedAt.IsZero() {
			t.Fatalf("invalid application receipt: %+v, %v", receipt, err)
		}
		if i == 0 {
			appliedAt = receipt.AppliedAt
		} else if !appliedAt.Equal(receipt.AppliedAt) {
			t.Fatalf("duplicate request changed timestamp from %s to %s", appliedAt, receipt.AppliedAt)
		}
	}
	single := readApplications("")
	if single.Title != first.Title || len(single.Items) != 1 || single.Items[0].UserID != approval ||
		single.Items[0].Email != fixture+"-approval@example.invalid" || !single.Items[0].AppliedAt.Equal(appliedAt) {
		t.Fatalf("unexpected application list: %+v", single)
	}
	for _, tc := range []struct {
		who         string
		wantApplied bool
	}{{"approval", true}, {"role-only", false}} {
		response := request(http.MethodGet, userDetail, tc.who, "")
		check(response, http.StatusOK)
		var detail deliveredOpportunity
		if err := json.Unmarshal(response.Body.Bytes(), &detail); err != nil ||
			!detail.AcceptsApplications || (detail.AppliedAt != nil) != tc.wantApplied ||
			(detail.AppliedAt != nil && !detail.AppliedAt.Equal(appliedAt)) {
			t.Fatalf("incorrect personal application status for %s: %+v, %v", tc.who, detail, err)
		}
		feed := request(http.MethodGet, "/api/v1/jobs", tc.who, "")
		check(feed, http.StatusOK)
		if strings.Contains(feed.Body.String(), `"appliedAt"`) != tc.wantApplied {
			t.Fatalf("incorrect application status in %s's feed: %s", tc.who, feed.Body)
		}
	}
	exec("UPDATE app_user SET verified=false WHERE id=$1", roleOnly)
	check(request(http.MethodPut, applicationPath, "role-only", ""), http.StatusNotFound)

	expired := newJob(strings.ReplaceAll(details, "2030-08-01", "2000-08-01"))
	check(request(http.MethodPut, fmt.Sprintf("%s/%d/publication", adminPath, expired.ID), "publisher",
		`{"revision":1,"audience":{"verifiedUsers":true}}`), http.StatusOK)
	check(request(http.MethodPut, fmt.Sprintf("/api/v1/jobs/%d/application", expired.ID), "verified", ""), http.StatusConflict)

	// Seed enough additional deliveries and applications to cross a page boundary.
	exec(`WITH users AS (
		INSERT INTO app_user (firstname, lastname, email, password, verified)
		SELECT 'Job', 'Fixture', $1 || '-paged-' || n || '@example.invalid', 'unused', true
		FROM generate_series(1, $2::integer) n RETURNING id
	)
	INSERT INTO job_deliveries (user_id, job_id) SELECT id, $3 FROM users`, fixture, pageSize, job.ID)
	exec(`INSERT INTO job_applications (user_id, job_id)
		SELECT d.user_id, d.job_id FROM job_deliveries d JOIN app_user u ON u.id=d.user_id
		WHERE d.job_id=$1 AND u.email LIKE $2`, job.ID, fixture+"-paged-%@example.invalid")
	pageOne := readApplications("")
	if len(pageOne.Items) != pageSize || pageOne.NextBefore != pageOne.Items[pageSize-1].ID {
		t.Fatalf("invalid first applicant page: %d items, cursor %d", len(pageOne.Items), pageOne.NextBefore)
	}
	pageTwo := readApplications(fmt.Sprintf("?before=%d", pageOne.NextBefore))
	if len(pageTwo.Items) != 1 || pageTwo.Items[0].UserID != approval || pageTwo.NextBefore != 0 {
		t.Fatalf("invalid last applicant page: %+v", pageTwo)
	}

	const shortForm = "https://forms.gle/Responder_123"
	const longForm = "https://docs.google.com/forms/d/e/Responder_456/viewform?usp=pp_url&entry.123=CV%20ready"
	check(request(http.MethodPost, adminPath, "publisher",
		`{"applicationFormUrl":"https://docs.google.com/forms/d/PrivateForm/edit"}`), http.StatusBadRequest)
	formDraft := newJob(details[:len(details)-1] + `,"applicationFormUrl":"` + longForm + `"}`)
	if formDraft.ApplicationFormURL != longForm {
		t.Fatalf("draft lost its form link: %+v", formDraft)
	}

	editPath := adminDetail + "/application-details"
	edit := fmt.Sprintf(`{"revision":1,"applicationInstructions":"Bring your CV","applicationFormUrl":%q}`, shortForm)
	check(request(http.MethodPut, editPath, "applicant-viewer", edit), http.StatusForbidden)
	check(request(http.MethodPut, fmt.Sprintf("%s/%d/application-details", adminPath, formDraft.ID), "publisher", edit), http.StatusNotFound)
	check(request(http.MethodPut, editPath, "publisher", `{"revision":1,"applicationFormUrl":"https://example.invalid"}`), http.StatusBadRequest)
	edited := readJob(request(http.MethodPut, editPath, "publisher", edit), http.StatusOK)
	if edited.ApplicationRevision != 2 || edited.Revision != first.Revision || edited.ApplicationFormURL != shortForm ||
		edited.ApplicationInstructions != "Bring your CV" || edited.RecipientCount != first.RecipientCount ||
		edited.PublishedAt == nil || !edited.PublishedAt.Equal(*first.PublishedAt) {
		t.Fatalf("unexpected published job after editing application details: %+v", edited)
	}
	check(request(http.MethodPut, editPath, "publisher", edit), http.StatusOK)
	check(request(http.MethodPut, editPath, "publisher", `{"revision":1,"applicationInstructions":"Old edit"}`), http.StatusConflict)
	check(request(http.MethodPut, publication, "publisher", combined), http.StatusOK)

	detail := request(http.MethodGet, userDetail, "verified", "")
	check(detail, http.StatusOK)
	if !strings.Contains(detail.Body.String(), shortForm) || strings.Contains(detail.Body.String(), "appliedAt") {
		t.Fatalf("viewing the linked job should show the form without recording an application: %s", detail.Body)
	}
	check(request(http.MethodPut, applicationPath, "verified", ""), http.StatusConflict)
	check(request(http.MethodPut, applicationPath, "verified", `{"submittedFormUrl":"`+longForm+`"}`), http.StatusConflict)
	check(request(http.MethodPut, applicationPath, "outsider", `{"submittedFormUrl":"`+shortForm+`"}`), http.StatusNotFound)
	confirmation := `{"submittedFormUrl":"` + shortForm + `"}`
	receipt := request(http.MethodPut, applicationPath, "verified", confirmation)
	check(receipt, http.StatusOK)
	var externalReceipt applicationReceipt
	if err := json.Unmarshal(receipt.Body.Bytes(), &externalReceipt); err != nil || !externalReceipt.FormSelfReported || externalReceipt.AppliedAt.IsZero() {
		t.Fatalf("unexpected external receipt: %s, %v", receipt.Body, err)
	}
	repeat := request(http.MethodPut, applicationPath, "verified", confirmation)
	check(repeat, http.StatusOK)
	if repeat.Body.String() != receipt.Body.String() {
		t.Fatalf("repeat confirmation returned a different receipt: %s", repeat.Body)
	}
	applicantRows := readApplications("")
	if applicantRows.Items[0].UserID != verified || !applicantRows.Items[0].FormSelfReported ||
		applicantRows.Items[1].FormSelfReported {
		t.Fatalf("application method was not recorded per applicant: %+v", applicantRows.Items[:2])
	}
	cleared := readJob(request(http.MethodPut, editPath, "publisher", `{"revision":2}`), http.StatusOK)
	if cleared.ApplicationFormURL != "" || cleared.ApplicationInstructions != "" {
		t.Fatalf("published application details were not cleared: %+v", cleared)
	}
	afterRemoval := request(http.MethodPut, applicationPath, "verified", confirmation)
	check(afterRemoval, http.StatusOK)
	if afterRemoval.Body.String() != receipt.Body.String() {
		t.Fatalf("removing the link changed the original receipt: %s", afterRemoval.Body)
	}
}
