package jobs

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/SufyaanKhateeb/college-placement-app-api/middlewares"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/access"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/forms"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/resumes"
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
	var formID, submissionID, jobFormID, publicEmployerID int64
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		run := func(query string, args ...any) {
			if _, err := pool.Exec(cleanup, query, args...); err != nil {
				t.Errorf("clean job fixture: %v", err)
			}
		}
		run("DELETE FROM access_audit WHERE action IN ('job.published', 'job.application_details.updated', 'job.deleted', 'job.public_visibility_changed') AND (detail->>'jobId')::bigint=ANY($1::bigint[])", jobs)
		run("DELETE FROM job_opportunities WHERE id=ANY($1::bigint[])", jobs)
		run("DELETE FROM public_employers WHERE id=$1", publicEmployerID)
		run("DELETE FROM form_verifications WHERE submission_id=$1", submissionID)
		run("DELETE FROM form_submissions WHERE id=$1", submissionID)
		run("DELETE FROM form_versions WHERE form_id=$1", formID)
		run("DELETE FROM forms WHERE id=$1", formID)
		run("UPDATE forms SET draft='{}', published_version=NULL WHERE id=$1", jobFormID)
		run("DELETE FROM form_versions WHERE form_id=$1", jobFormID)
		run("DELETE FROM forms WHERE id=$1", jobFormID)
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
	exec("INSERT INTO access_role_permissions VALUES ($1,'forms.manage')", publisherRole)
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
	RegisterRoutes(mux, pool, sessions, "https://example.invalid", []string{"college"})
	forms.RegisterRoutes(mux, pool, sessions, "https://example.invalid")
	resumes.RegisterRoutes(mux, pool, sessions, "https://example.invalid", access.Store{DB: pool}.Resolve)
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
	t.Run("public job projections exclude closed and withdrawn jobs without changing delivery", func(t *testing.T) {
		check(request(http.MethodGet, publicJobsPath, "", ""), http.StatusNotFound)
		check(request(http.MethodGet, seekerPath+"/jobs", "verified", ""), http.StatusNotFound)

		// Exercise the launch candidate handlers under a private test mux.
		registerPublicJobRoutes(mux, pool)
		h := handler{db: pool, access: access.Store{DB: pool}, origin: "https://example.invalid"}
		admin := middlewares.Authenticate(sessions, h.access.Resolve, types.RoleAdmin, access.PublishJobs)
		mux.Handle("PUT "+adminPublicVisibilityPath, admin(h.write(h.writePublicVisibility)))
		mux.Handle("DELETE "+adminPublicVisibilityPath, admin(h.write(h.writePublicVisibility)))
		if err := pool.QueryRow(ctx, "INSERT INTO public_employers (name) VALUES ($1) RETURNING id", fixture).Scan(&publicEmployerID); err != nil {
			t.Fatal(err)
		}

		publishListing := func(job adminOpportunity, applicationAccess string) publicVisibility {
			t.Helper()
			path := fmt.Sprintf("%s/%d", adminPath, job.ID)
			check(request(http.MethodPut, path+"/publication", "publisher", `{"revision":1,"audience":{"verifiedUsers":true}}`), http.StatusOK)
			body := fmt.Sprintf(`{"confirmed":true,"applicationAccess":%q,"description":"Public job summary","requirements":"Public skills"}`, applicationAccess)
			check(request(http.MethodPut, path+"/public-visibility", "publisher", body), http.StatusForbidden)
			exec(`INSERT INTO public_job_publisher_grants (job_id,employer_id,account_type,account_id,verified_at,verification_reference)
                VALUES ($1,$2,'user',$3,clock_timestamp(),'test fixture')`, job.ID, publicEmployerID, publisher)
			response := request(http.MethodPut, path+"/public-visibility", "publisher", body)
			check(response, http.StatusOK)
			var visibility publicVisibility
			if err := json.Unmarshal(response.Body.Bytes(), &visibility); err != nil || !visibility.Visible || !publicJobSlug.MatchString(visibility.Slug) {
				t.Fatalf("invalid public visibility: %s", response.Body)
			}
			return visibility
		}
		restricted := newJob(`{"title":"College only","company":"Private employer label","description":"Private text","contact":"private@example.invalid","academicSource":"college","minimumCgpa":7.5,"gradingScale":10}`)
		open := newJob(`{"title":"Open listing","company":"Private employer label","description":"Private text"}`)
		college := publishListing(restricted, "college_only")
		independent := publishListing(open, "independent_allowed")
		for _, listing := range []publicVisibility{college, independent} {
			response := request(http.MethodGet, publicJobsPath+"/"+listing.Slug, "", "")
			check(response, http.StatusOK)
			var got publicJob
			if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil || got.ApplicationAccess != listing.ApplicationAccess ||
				got.CompanyName != fixture || got.Description != listing.Description || got.Requirements != listing.Requirements {
				t.Fatalf("invalid public projection: %s", response.Body)
			}
			for _, private := range []string{"private@example.invalid", "Private text", "minimumCgpa", "recipientCount", "Private employer label"} {
				if strings.Contains(response.Body.String(), private) {
					t.Fatalf("public payload exposed private value %q", private)
				}
			}
			if response.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("public projection can be cached")
			}
		}
		check(request(http.MethodGet, fmt.Sprintf("/api/v1/jobs/%d", open.ID), "outsider", ""), http.StatusNotFound)

		user := middlewares.Authenticate(sessions, h.access.Resolve, types.RoleUser)
		h.registerSeekerRoutes(mux, user)
		check(request("GET", seekerPath+"/jobs", "", ""), 401)
		var listingID int64
		if err := pool.QueryRow(ctx, "SELECT id FROM public_jobs WHERE slug=$1", independent.Slug).Scan(&listingID); err != nil {
			t.Fatal(err)
		}
		check(request("PUT", fmt.Sprintf("%s/saved/%d", seekerPath, listingID), "verified", ""), 204)
		check(request("PUT", fmt.Sprintf("%s/following/%d", seekerPath, publicEmployerID), "verified", ""), 204)
		readSeekerFeed := func(who, filter string) seekerFeed {
			t.Helper()
			response := request("GET", seekerPath+"/jobs?q=Open+listing&filter="+filter, who, "")
			check(response, 200)
			var feed seekerFeed
			if err := json.Unmarshal(response.Body.Bytes(), &feed); err != nil {
				t.Fatal(err)
			}
			return feed
		}
		if feed := readSeekerFeed("verified", "saved"); len(feed.Items) != 1 || !feed.Items[0].Saved || !feed.Items[0].Following || feed.Personalized {
			t.Fatalf("incorrect private feed marks or default preference: %+v", feed)
		}
		if feed := readSeekerFeed("outsider", "saved"); len(feed.Items) != 0 {
			t.Fatal("one seeker's saved jobs were visible to another seeker")
		}
		check(request("PUT", seekerPath+"/preferences", "verified", `{"personalized":true}`), 204)
		if feed := readSeekerFeed("verified", "recommended"); len(feed.Items) != 1 || !feed.Personalized {
			t.Fatal("recommendations should honor opt-in and employer following")
		}
		check(request("PUT", seekerPath+"/preferences", "verified", `{"personalized":false}`), 204)
		if feed := readSeekerFeed("verified", "recommended"); len(feed.Items) != 0 || feed.Personalized {
			t.Fatal("recommendations should stop after opt-out")
		}

		upload := request("POST", "/api/v1/resumes", "verified",
			fmt.Sprintf(`{"name":"seeker.txt","content":%q}`, base64.StdEncoding.EncodeToString([]byte("Public skills listed in a project."))))
		check(upload, 200)
		var version resumes.Version
		if err := json.Unmarshal(upload.Body.Bytes(), &version); err != nil || version.ID < 1 {
			t.Fatal("comparison fixture resume did not upload")
		}
		comparison := seekerPath + "/jobs/" + independent.Slug + "/resume-comparison"
		input := fmt.Sprintf(`{"resumeId":%d}`, version.ID)
		response := request("POST", comparison, "verified", input)
		check(response, 200)
		if !strings.Contains(response.Body.String(), "Public skills listed in a project.") {
			t.Fatal("comparison should cite the exact resume line")
		}
		check(request("POST", comparison, "outsider", input), 404)

		exec("UPDATE job_opportunities SET deadline=statement_timestamp()-interval '1 second' WHERE id=$1", open.ID)
		check(request(http.MethodGet, publicJobsPath+"/"+independent.Slug, "", ""), http.StatusNotFound)
		check(request("POST", comparison, "verified", input), 404)
		check(request(http.MethodDelete, fmt.Sprintf("%s/%d/public-visibility", adminPath, restricted.ID), "publisher", ""), http.StatusNoContent)
		check(request(http.MethodGet, publicJobsPath+"/"+college.Slug, "", ""), http.StatusNotFound)
		response = request(http.MethodGet, publicJobsPath+"?q="+fixture, "", "")
		check(response, http.StatusOK)
		if strings.Contains(response.Body.String(), independent.Slug) || strings.Contains(response.Body.String(), college.Slug) {
			t.Fatalf("closed or withdrawn listing still discoverable: %s", response.Body)
		}
	})
	t.Run("academic eligibility follows the current synced record", func(t *testing.T) {
		job := newJob(`{"title":"Graduate","company":"College","description":"Hiring","academicSource":"college","minimumCgpa":7.5,"gradingScale":10,"noActiveBacklogs":true}`)
		check(request(http.MethodPut, fmt.Sprintf("%s/%d/publication", adminPath, job.ID), "publisher", `{"revision":1,"audience":{"verifiedUsers":true}}`), http.StatusOK)
		path := fmt.Sprintf("/api/v1/jobs/%d", job.ID)
		denied := func(reason string) {
			t.Helper()
			detail := request(http.MethodGet, path, "verified", "")
			check(detail, http.StatusOK)
			if !strings.Contains(detail.Body.String(), reason) {
				t.Fatal(detail.Body.String())
			}
			response := request(http.MethodPut, path+"/application", "verified", "")
			check(response, http.StatusForbidden)
			if !strings.Contains(response.Body.String(), reason) {
				t.Fatal(response.Body.String())
			}
		}
		denied("Student information is missing")
		exec("INSERT INTO synced_student_records(source,student_id,user_id,last_seen_at) VALUES ('college',$1,$2,now())", fixture, verified)
		denied("CGPA is missing")
		exec("UPDATE synced_student_records SET cgpa=2.99,cgpa_scale=4,active_backlog_count=0 WHERE user_id=$1", verified)
		denied("minimum CGPA")
		exec("UPDATE synced_student_records SET cgpa=3,active_backlog_count=1 WHERE user_id=$1", verified)
		denied("no active backlogs")
		exec("UPDATE synced_student_records SET active_backlog_count=0,last_seen_at=now()-interval '8 days' WHERE user_id=$1", verified)
		denied("seven days")
		exec("UPDATE synced_student_records SET last_seen_at=now() WHERE user_id=$1", verified)
		check(request(http.MethodPut, path+"/application", "verified", ""), http.StatusOK)
		exec("DELETE FROM job_opportunities WHERE id=$1", job.ID)
	})
	check(request(http.MethodPost, adminPath, "", "{}"), http.StatusUnauthorized)
	check(request(http.MethodPost, adminPath, "denied-admin", "{}"), http.StatusForbidden)
	check(request(http.MethodPost, adminPath, "outsider", "{}"), http.StatusForbidden)
	check(request(http.MethodPost, adminPath, "publisher", `{"sourceDomain":"recruiter@example.com"}`), http.StatusBadRequest)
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

	const details = `{"company":"Example Company","sourceDomain":" Example.COM ","title":"Summer internship","description":"Work with the team.","deadline":"2030-08-01T12:00:00Z","applicationInstructions":"Contact placement office"}`
	job := newJob("{}")
	if job.SourceDomain != "" {
		t.Fatal("a draft without a source unexpectedly has a domain")
	}
	adminDetail := fmt.Sprintf("%s/%d", adminPath, job.ID)
	userDetail := fmt.Sprintf("/api/v1/jobs/%d", job.ID)
	publication := adminDetail + "/publication"
	combined := fmt.Sprintf(`{"revision":2,"audience":{"verifiedUsers":true,"roleIds":[%d,%d,%d]}}`, secondRole, firstRole, firstRole)
	check(request(http.MethodPut, publication, "denied-admin", combined), http.StatusForbidden)
	check(request(http.MethodPut, publication, "publisher", `{"revision":1,"audience":{"verifiedUsers":true}}`), http.StatusBadRequest)
	check(request(http.MethodGet, userDetail, "verified", ""), http.StatusNotFound)
	check(request(http.MethodGet, userDetail+"/company-icon", "verified", ""), http.StatusNotFound)
	check(request(http.MethodGet, userDetail+"/company-icon", "", ""), http.StatusUnauthorized)
	check(request(http.MethodGet, adminPath+"/company-icon?domain=mail.gmail.com", "publisher", ""), http.StatusNotFound)
	check(request(http.MethodGet, adminPath+"/company-icon?domain=example.com", "denied-admin", ""), http.StatusForbidden)
	check(request(http.MethodPut, userDetail+"/application", "verified", ""), http.StatusNotFound)
	updated := readJob(request(http.MethodPut, adminDetail+"/draft", "publisher", `{"revision":1,`+details[1:]), http.StatusOK)
	if updated.Revision != 2 || updated.Deadline == nil || updated.SourceDomain != "example.com" {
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
		if !strings.Contains(result.Body.String(), `"sourceDomain":"example.com"`) {
			t.Fatal("delivered detail is missing the source domain")
		}
		feed := request(http.MethodGet, "/api/v1/jobs", who, "")
		check(feed, http.StatusOK)
		if !strings.Contains(feed.Body.String(), "Summer internship") {
			t.Fatalf("feed did not include delivered job for %s", who)
		}
	}
	check(request(http.MethodGet, userDetail, "outsider", ""), http.StatusNotFound)
	check(request(http.MethodGet, userDetail+"/company-icon", "outsider", ""), http.StatusNotFound)
	outsideFeed := request(http.MethodGet, "/api/v1/jobs", "outsider", "")
	check(outsideFeed, http.StatusOK)
	if strings.TrimSpace(outsideFeed.Body.String()) != `{"items":[]}` {
		t.Fatalf("unexpected feed for an excluded account: %s", outsideFeed.Body)
	}
	for _, tc := range []struct {
		query, who string
		match      bool
	}{
		{"%20INTERNSHIP%20", "verified", true},
		{"EXAMPLE%20COMPANY", "verified", true},
		{"%25", "verified", false},
		{"internship", "outsider", false},
	} {
		result := request(http.MethodGet, "/api/v1/jobs?q="+tc.query, tc.who, "")
		check(result, http.StatusOK)
		if strings.Contains(result.Body.String(), `"sourceDomain":"example.com"`) != tc.match {
			t.Fatalf("unexpected search results for %s: %s", tc.who, result.Body)
		}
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
	check(request(http.MethodGet, userDetail+"/company-icon", "role-only", ""), http.StatusNotFound)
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
		`{"revision":1,"kind":"post","description":"Campus briefing 🎓","location":"Room 104","sourceDomain":"example.com"}`), http.StatusOK)
	if plain.Kind != "post" || plain.Location != "Room 104" || plain.Company != "" || plain.Title != "" || plain.SourceDomain != "" {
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

	const formDefinition = `{"title":"Company questions","description":"","fields":[{"id":"question","label":"Why this role?","type":"text","required":true},{"id":"portfolio","label":"Portfolio","type":"text","required":false}]}`
	readForm := func(response *httptest.ResponseRecorder, status int) forms.Form {
		t.Helper()
		check(response, status)
		var form forms.Form
		if err := json.Unmarshal(response.Body.Bytes(), &form); err != nil {
			t.Fatal(err)
		}
		return form
	}
	form := readForm(request(http.MethodPost, "/api/v1/admin/forms", "publisher", `{"jobApplication":true}`), http.StatusCreated)
	jobFormID = form.ID
	if !form.JobApplication {
		t.Fatal("the form builder did not create a job application form")
	}
	builderPath := fmt.Sprintf("/api/v1/admin/forms/%d", form.ID)
	snapshot := fmt.Sprintf(`"applicationFormId":%d,"applicationFormVersion":1`, form.ID)
	attachment := details[:len(details)-1] + "," + snapshot + "}"
	check(request(http.MethodPost, adminPath, "publisher", attachment), http.StatusBadRequest)
	check(request(http.MethodPut, builderPath+"/draft", "publisher",
		fmt.Sprintf(`{"revision":%d,"draft":%s}`, form.Revision,
			strings.Replace(formDefinition, `"description":""`, `"description":"","requiresApprovalGrant":true`, 1))), http.StatusBadRequest)
	saveForm := func(revision int64, definition string) forms.Form {
		t.Helper()
		draft := readForm(request(http.MethodPut, builderPath+"/draft", "publisher",
			fmt.Sprintf(`{"revision":%d,"draft":%s}`, revision, definition)), http.StatusOK)
		return readForm(request(http.MethodPost, builderPath+"/versions", "publisher",
			fmt.Sprintf(`{"revision":%d}`, draft.Revision)), http.StatusCreated)
	}
	form = saveForm(form.Revision, formDefinition)
	choices := request(http.MethodGet, adminPath+"/application-forms", "publisher", "")
	check(choices, http.StatusOK)
	if !strings.Contains(choices.Body.String(), "Company questions") {
		t.Fatal("published job form is missing from the job composer")
	}
	check(request(http.MethodGet, fmt.Sprintf("%s/application-forms/%d/1", adminPath, form.ID), "publisher", ""), http.StatusOK)
	standalonePath := fmt.Sprintf("/api/v1/forms/%d", form.ID)
	directory := request(http.MethodGet, "/api/v1/forms", "verified", "")
	check(directory, http.StatusOK)
	if strings.Contains(directory.Body.String(), "Company questions") {
		t.Fatal("a job application form was exposed in the student form directory")
	}
	check(request(http.MethodGet, standalonePath, "verified", ""), http.StatusNotFound)
	check(request(http.MethodPost, standalonePath+"/submissions", "verified",
		`{"version":1,"values":{"question":"Example"}}`), http.StatusNotFound)
	check(request(http.MethodPost, adminPath, "publisher",
		fmt.Sprintf(`{"applicationFormId":%d,"applicationFormVersion":1}`, formID)), http.StatusBadRequest)
	formDraft := newJob(attachment)
	if formDraft.ApplicationFormID != form.ID || formDraft.ApplicationFormVersion != 1 {
		t.Fatalf("draft lost its application form: %+v", formDraft)
	}

	editPath := adminDetail + "/application-details"
	edit := `{"revision":1,"applicationInstructions":"Bring your CV",` + snapshot + "}"
	check(request(http.MethodPut, editPath, "applicant-viewer", edit), http.StatusForbidden)
	check(request(http.MethodPut, fmt.Sprintf("%s/%d/application-details", adminPath, formDraft.ID), "publisher", edit), http.StatusNotFound)
	check(request(http.MethodPut, editPath, "publisher", `{"revision":1,"applicationFormId":123}`), http.StatusBadRequest)
	edited := readJob(request(http.MethodPut, editPath, "publisher", edit), http.StatusOK)
	if edited.ApplicationRevision != 2 || edited.Revision != first.Revision || edited.ApplicationFormID != form.ID ||
		edited.ApplicationInstructions != "Bring your CV" || edited.RecipientCount != first.RecipientCount ||
		edited.PublishedAt == nil || !edited.PublishedAt.Equal(*first.PublishedAt) {
		t.Fatalf("unexpected published job after editing application details: %+v", edited)
	}
	check(request(http.MethodPut, editPath, "publisher", edit), http.StatusOK)
	check(request(http.MethodPut, editPath, "publisher", `{"revision":1,"applicationInstructions":"Old edit"}`), http.StatusConflict)
	check(request(http.MethodPut, publication, "publisher", combined), http.StatusOK)

	editForm := readForm(request(http.MethodPost, builderPath+"/drafts", "publisher",
		fmt.Sprintf(`{"revision":%d}`, form.Revision)), http.StatusCreated)
	changedDefinition := strings.Replace(formDefinition, "Why this role?", "Why this company?", 1)
	form = saveForm(editForm.Revision, changedDefinition)
	detail := request(http.MethodGet, applicationPath, "verified", "")
	check(detail, http.StatusOK)
	if !strings.Contains(detail.Body.String(), "Why this role?") || strings.Contains(detail.Body.String(), "appliedAt") {
		t.Fatalf("opening the job's form should show the attached version without recording an application: %s", detail.Body)
	}
	check(request(http.MethodGet, applicationPath, "outsider", ""), http.StatusNotFound)
	check(request(http.MethodPut, applicationPath, "verified", ""), http.StatusConflict)
	check(request(http.MethodPut, applicationPath, "verified", fmt.Sprintf(`{"formId":%d,"version":2,"values":{}}`, form.ID)), http.StatusConflict)
	invalidAnswers := request(http.MethodPut, applicationPath, "verified", fmt.Sprintf(`{"formId":%d,"version":1,"values":{}}`, form.ID))
	check(invalidAnswers, http.StatusUnprocessableEntity)
	if !strings.Contains(invalidAnswers.Body.String(), `"question":`) {
		t.Fatalf("expected a field validation error: %s", invalidAnswers.Body)
	}
	submit := fmt.Sprintf(`{"formId":%d,"version":1,"values":{"question":"I enjoy Go"}}`, form.ID)
	check(request(http.MethodPut, applicationPath, "outsider", submit), http.StatusNotFound)
	receipt := request(http.MethodPut, applicationPath, "verified", submit)
	check(receipt, http.StatusOK)
	var application applicationReceipt
	if err := json.Unmarshal(receipt.Body.Bytes(), &application); err != nil || application.FormSelfReported || application.AppliedAt.IsZero() {
		t.Fatalf("unexpected in-app receipt: %s, %v", receipt.Body, err)
	}
	repeat := request(http.MethodPut, applicationPath, "verified", strings.Replace(submit, "I enjoy Go", "Different answer", 1))
	check(repeat, http.StatusOK)
	if repeat.Body.String() != receipt.Body.String() {
		t.Fatalf("repeat submission returned a different receipt: %s", repeat.Body)
	}
	applicantRows := readApplications("")
	if applicantRows.Items[0].UserID != verified || !applicantRows.Items[0].HasAnswers || applicantRows.Items[1].HasAnswers {
		t.Fatalf("application answers were not recorded per applicant: %+v", applicantRows.Items[:2])
	}
	cleared := readJob(request(http.MethodPut, editPath, "publisher", `{"revision":2}`), http.StatusOK)
	if cleared.ApplicationFormID != 0 || cleared.ApplicationInstructions != "" {
		t.Fatalf("published application details were not cleared: %+v", cleared)
	}
	answersPath := fmt.Sprintf("%s/%d/answers", applicantsPath, applicantRows.Items[0].ID)
	check(request(http.MethodGet, answersPath, "publisher", ""), http.StatusForbidden)
	check(request("GET", fmt.Sprintf("%s/%d/applicants/%d/answers", adminPath, expired.ID, applicantRows.Items[0].ID), "applicant-viewer", ""), 404)
	if found := readApplications("?q=" + fixture + "-VERIFIED"); len(found.Items) != 1 || found.Items[0].UserID != verified {
		t.Fatal("expected a case-insensitive applicant email match")
	}
	if found := readApplications("?q=absent-person"); len(found.Items) != 0 {
		t.Fatal("unexpected applicant match")
	}
	summary := request("GET", applicantsPath, "applicant-viewer", "").Body.String()
	if strings.Contains(summary, "I enjoy Go") || strings.Contains(summary, "Why this role?") {
		t.Fatal("applicant list included answer data")
	}
	answerDetail := request("GET", answersPath, "applicant-viewer", "").Body.String()
	if !strings.Contains(answerDetail, fixture+"-verified@example.invalid") || !strings.Contains(answerDetail, "Summer internship") {
		t.Fatal("answer detail missing applicant or job context")
	}
	for _, view := range []struct{ path, who string }{{answersPath, "applicant-viewer"}, {applicationPath, "verified"}} {
		saved := request(http.MethodGet, view.path, view.who, "")
		check(saved, http.StatusOK)
		if !strings.Contains(saved.Body.String(), "I enjoy Go") || !strings.Contains(saved.Body.String(), "Why this role?") {
			t.Fatalf("saved response lost its original answers or form version: %s", saved.Body)
		}
	}
	afterRemoval := request(http.MethodPut, applicationPath, "verified", submit)
	check(afterRemoval, http.StatusOK)
	if afterRemoval.Body.String() != receipt.Body.String() {
		t.Fatalf("removing the form changed the original receipt: %s", afterRemoval.Body)
	}
	check(request(http.MethodPut, fmt.Sprintf("%s/%d/application-details", adminPath, expired.ID), "publisher", edit), http.StatusOK)
	expiredApplication := fmt.Sprintf("/api/v1/jobs/%d/application", expired.ID)
	check(request(http.MethodGet, expiredApplication, "verified", ""), http.StatusConflict)
	check(request(http.MethodPut, expiredApplication, "verified", submit), http.StatusConflict)

	const updatesPath = "/api/v1/jobs/application-updates"
	check(request(http.MethodGet, updatesPath, "", ""), http.StatusUnauthorized)
	checkPending := func(who string, want bool) {
		t.Helper()
		response := request(http.MethodGet, updatesPath, who, "")
		check(response, http.StatusOK)
		var pending page[pendingApplicationUpdate]
		if err := json.Unmarshal(response.Body.Bytes(), &pending); err != nil {
			t.Fatal(err)
		}
		if pending.Items == nil || (len(pending.Items) == 1) != want || len(pending.Items) > 1 ||
			(want && pending.Items[0].ID != job.ID) {
			t.Fatalf("unexpected pending updates for %s: %s", who, response.Body)
		}
	}
	readView := func(path, who string) applicationView {
		t.Helper()
		response := request(http.MethodGet, path, who, "")
		check(response, http.StatusOK)
		var view applicationView
		if err := json.Unmarshal(response.Body.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
		return view
	}
	attach := func(version int) {
		t.Helper()
		cleared = readJob(request(http.MethodPut, editPath, "publisher", fmt.Sprintf(
			`{"revision":%d,"applicationFormId":%d,"applicationFormVersion":%d}`, cleared.ApplicationRevision, form.ID, version)), http.StatusOK)
	}
	sendUpdate := func(who string, version int, values string) *httptest.ResponseRecorder {
		return request(http.MethodPut, applicationPath, who, fmt.Sprintf(
			`{"update":true,"formId":%d,"version":%d,"values":%s}`, form.ID, version, values))
	}

	checkPending("approval", false)
	cleared = readJob(request(http.MethodPut, editPath, "publisher",
		fmt.Sprintf(`{"revision":%d,"applicationInstructions":"Notes only"}`, cleared.ApplicationRevision)), http.StatusOK)
	checkPending("approval", false)
	attach(1)

	// Put the affected job beyond the feed's first page without giving it new applications.
	rows, err := pool.Query(ctx, `WITH posts AS (
		INSERT INTO job_opportunities (
			company, title, description, requirements, contact, application_instructions,
			post_kind, published_at, publisher_type, publisher_id, verified_audience, recipient_count
		)
		SELECT '', '', 'Newer post', '', '', '', 'post', now(), publisher_type, publisher_id, true, 1
		FROM job_opportunities CROSS JOIN generate_series(1, $3::integer) WHERE id=$2
		RETURNING id
	)
	INSERT INTO job_deliveries (user_id, job_id) SELECT $1, id FROM posts RETURNING job_id`, approval, job.ID, pageSize)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		jobs = append(jobs, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	feed := request(http.MethodGet, "/api/v1/jobs", "approval", "")
	check(feed, http.StatusOK)
	var firstPage page[deliveredOpportunity]
	if err := json.Unmarshal(feed.Body.Bytes(), &firstPage); err != nil || len(firstPage.Items) != pageSize ||
		firstPage.Items[pageSize-1].ID <= job.ID || firstPage.NextBefore == 0 {
		t.Fatalf("updated job should be older than the first feed page: %v", err)
	}
	checkPending("approval", true)
	checkPending("verified", false)
	checkPending("overlap", false)
	const myApplicationsPath = "/api/v1/my-applications"
	historyPath := fmt.Sprintf("%s/%d", myApplicationsPath, single.Items[0].ID)
	listApplications := func(who string) page[studentApplication] {
		t.Helper()
		response := request(http.MethodGet, myApplicationsPath, who, "")
		check(response, http.StatusOK)
		var listed page[studentApplication]
		if err := json.Unmarshal(response.Body.Bytes(), &listed); err != nil {
			t.Fatal(err)
		}
		return listed
	}
	readHistory := func(path, who string) studentApplicationHistory {
		t.Helper()
		response := request(http.MethodGet, path, who, "")
		check(response, http.StatusOK)
		if response.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("application history must not be cached")
		}
		var history studentApplicationHistory
		if err := json.Unmarshal(response.Body.Bytes(), &history); err != nil {
			t.Fatal(err)
		}
		return history
	}
	check(request(http.MethodGet, myApplicationsPath, "", ""), http.StatusUnauthorized)
	check(request(http.MethodGet, historyPath, "verified", ""), http.StatusNotFound)
	check(request(http.MethodGet, historyPath, "applicant-viewer", ""), http.StatusNotFound)
	if applications := listApplications("approval"); len(applications.Items) != 1 ||
		applications.Items[0].JobID != job.ID || !applications.Items[0].UpdatePending {
		t.Fatalf("the older application should still be listed with its update: %+v", applications)
	}
	if history := readHistory(historyPath, "approval"); len(history.Submissions) != 1 ||
		history.Submissions[0].Kind != "initial" || history.Submissions[0].Definition != nil ||
		history.Submissions[0].SubmittedAt == nil || !history.Submissions[0].SubmittedAt.Equal(appliedAt) {
		t.Fatalf("the one-click application should record only the original receipt: %+v", history)
	}
	verifiedHistoryPath := fmt.Sprintf("%s/%d", myApplicationsPath, applicantRows.Items[0].ID)
	if history := readHistory(verifiedHistoryPath, "verified"); len(history.Submissions) != 1 ||
		history.Submissions[0].Kind != "initial" || history.Submissions[0].Definition == nil ||
		string(history.Submissions[0].Values["question"]) != `"I enjoy Go"` {
		t.Fatalf("the original in-app answers should be readable: %+v", history)
	}
	check(sendUpdate("overlap", 1, `{"question":"No prior application"}`), http.StatusNotFound)
	view := readView(applicationPath, "approval")
	if !view.UpdatePending || view.Form == nil || view.Form.Version != 1 || len(view.Values) != 0 ||
		view.AppliedAt == nil || !view.AppliedAt.Equal(appliedAt) {
		t.Fatalf("the first form should open on the original one-click receipt: %+v", view)
	}
	check(sendUpdate("approval", 1, `{}`), http.StatusUnprocessableEntity)
	checkPending("approval", true)
	firstUpdate := sendUpdate("approval", 1, `{"question":"Original response","portfolio":"https://example.invalid"}`)
	check(firstUpdate, http.StatusOK)
	checkPending("approval", false)
	approvalAnswersPath := fmt.Sprintf("%s/%d/answers", applicantsPath, single.Items[0].ID)
	if saved := readView(approvalAnswersPath, "applicant-viewer"); saved.AppliedAt == nil || !saved.AppliedAt.Equal(appliedAt) ||
		string(saved.Values["question"]) != `"Original response"` {
		t.Fatalf("first update should use the original application: %+v", saved)
	}

	attach(2)
	checkPending("approval", true)
	view = readView(applicationPath, "approval")
	if !view.UpdatePending || view.Form == nil || view.Form.Version != 2 ||
		len(view.Values) != 1 || string(view.Values["portfolio"]) != `"https://example.invalid"` {
		t.Fatalf("only the unchanged answer should carry forward: %+v", view)
	}
	check(sendUpdate("approval", 1, `{"question":"Stale form"}`), http.StatusConflict)
	check(sendUpdate("approval", 2, `{"portfolio":"https://example.invalid"}`), http.StatusUnprocessableEntity)
	exec("DELETE FROM form_verifications WHERE submission_id=$1", submissionID)
	checkPending("approval", false)
	check(request(http.MethodGet, applicationPath, "approval", ""), http.StatusNotFound)
	check(request(http.MethodGet, historyPath, "approval", ""), http.StatusNotFound)
	if listed := listApplications("approval"); listed.Items == nil || len(listed.Items) != 0 {
		t.Fatalf("loss of placement verification should hide applications: %+v", listed)
	}
	check(sendUpdate("approval", 2, `{"question":"Access lost"}`), http.StatusNotFound)
	exec("INSERT INTO form_verifications (submission_id, access_role_id) VALUES ($1,$2)", submissionID, firstRole)

	// Concurrent submissions for the same revision return the same receipt and only one answer wins.
	bodies := []string{`{"question":"Updated A"}`, `{"question":"Updated B"}`}
	for _, body := range bodies {
		go func() { results <- sendUpdate("approval", 2, body) }()
	}
	for range bodies {
		if response := <-results; response.Code != http.StatusOK || response.Body.String() != firstUpdate.Body.String() {
			t.Fatalf("concurrent update should return the original receipt: %d %s", response.Code, response.Body)
		}
	}
	checkPending("approval", false)
	saved := readView(approvalAnswersPath, "applicant-viewer")
	if saved.Form == nil || saved.Form.Version != 2 ||
		(string(saved.Values["question"]) != `"Updated A"` && string(saved.Values["question"]) != `"Updated B"`) {
		t.Fatalf("coordinator should see the current saved answers: %+v", saved)
	}
	check(sendUpdate("approval", 2, `{"question":"Retry cannot overwrite"}`), http.StatusOK)
	if retried := readView(approvalAnswersPath, "applicant-viewer"); string(retried.Values["question"]) != string(saved.Values["question"]) {
		t.Fatal("retry overwrote the winning answer")
	}
	history := readHistory(historyPath, "approval")
	entries := history.Submissions
	if !history.AppliedAt.Equal(appliedAt) || history.UpdatePending || len(entries) != 3 ||
		entries[0].Kind != "update" || entries[1].Kind != "update" || entries[2].Kind != "initial" ||
		entries[0].SubmittedAt == nil || entries[1].SubmittedAt == nil || entries[2].SubmittedAt == nil ||
		entries[0].SubmittedAt.Before(*entries[1].SubmittedAt) || entries[1].SubmittedAt.Before(*entries[2].SubmittedAt) ||
		entries[0].Definition == nil || entries[1].Definition == nil ||
		string(entries[0].Values["question"]) != string(saved.Values["question"]) ||
		string(entries[1].Values["question"]) != `"Original response"` {
		t.Fatalf("each accepted update should appear once with its own date and saved answers: %+v", history)
	}

	editForm = readForm(request(http.MethodPost, builderPath+"/drafts", "publisher",
		fmt.Sprintf(`{"revision":%d}`, form.Revision)), http.StatusCreated)
	saveForm(editForm.Revision, strings.Replace(changedDefinition, "Company questions", "Renamed form", 1))
	attach(3)
	checkPending("approval", false)
	checkPending("verified", true)

	exec("UPDATE job_opportunities SET deadline=now() WHERE id=$1", job.ID)
	checkPending("verified", false)
	check(sendUpdate("verified", 3, `{"question":"Too late"}`), http.StatusConflict)
	if history := readHistory(historyPath, "approval"); history.AcceptsApplications || history.UpdatePending || len(history.Submissions) != 3 {
		t.Fatalf("closing the job should leave its history readable and disable updates: %+v", history)
	}
	if closedView := readView(applicationPath, "verified"); closedView.UpdatePending || closedView.Form == nil || closedView.Form.Version != 1 {
		t.Fatalf("the deadline should leave the existing receipt and saved version readable: %+v", closedView)
	}

	exec("UPDATE job_opportunities SET deadline=NULL WHERE id=$1", job.ID)
	check(request("DELETE", adminDetail, "applicant-viewer", ""), 403)
	check(request("DELETE", adminDetail, "publisher", ""), 204)
	check(request("GET", adminDetail, "publisher", ""), 404)
	check(request("GET", userDetail, "verified", ""), 404)
	check(request("PUT", applicationPath, "verified", ""), 404)
	checkPending("verified", false)
	if history := readHistory(historyPath, "approval"); history.AcceptsApplications || history.UpdatePending || len(history.Submissions) != 3 {
		t.Fatal("deletion must preserve closed application history")
	}

	t.Run("create, publish and delete as owner or administrator", func(t *testing.T) {
		sessions.claims["owner"] = types.CustomClaims{Id: publisher, Type: types.RoleUser}
		const own = "/api/v1/my-posts"
		draftPost := newJob(`{"kind":"post","description":"Private draft"}`)
		path := fmt.Sprintf("%s/%d", own, draftPost.ID)
		check(request("DELETE", path, "", ""), 401)
		check(request("DELETE", path, "outsider", ""), 404)
		if strings.Contains(request("GET", own, "outsider", "").Body.String(), "Private draft") || !strings.Contains(request("GET", own, "owner", "").Body.String(), "Private draft") {
			t.Fatal("my posts should only show the creator's drafts")
		}
		check(request("DELETE", path, "owner", ""), 204)
		check(request("DELETE", path, "owner", ""), 404)
		check(request("PUT", fmt.Sprintf("%s/%d/draft", adminPath, draftPost.ID), "publisher", `{"revision":1}`), 404)
		check(request("POST", adminPath, "publisher", `{"kind":"post","description":"Rollback example","audience":{"roleIds":[9223372036854775807]}}`), 400)
		if strings.Contains(request("GET", own, "owner", "").Body.String(), "Rollback example") {
			t.Fatal("failed publish left a draft")
		}
		post := readJob(request("POST", adminPath, "publisher", `{"kind":"post","description":"Direct","audience":{"verifiedUsers":true}}`), 201)
		jobs = append(jobs, post.ID)
		if post.PublishedAt == nil {
			t.Fatal("expected immediate publication")
		}
		check(request("DELETE", fmt.Sprintf("%s/%d", own, post.ID), "owner", ""), 204)
		other := newJob(`{"kind":"post","description":"Another author"}`)
		exec("UPDATE job_opportunities SET creator_id=$2 WHERE id=$1", other.ID, outsider)
		check(request("DELETE", fmt.Sprintf("%s/%d", own, other.ID), "owner", ""), 404)
		check(request("DELETE", fmt.Sprintf("%s/%d", adminPath, other.ID), "publisher", ""), 204)
	})
	t.Run("opening report reads committed receipts", func(t *testing.T) {
		account("report-applicant", true, false)
		opening := readJob(request("POST", adminPath, "publisher", `{"title":"Report fixture","company":"Test","description":"Test","audience":{"verifiedUsers":true}}`), 201)
		jobs = append(jobs, opening.ID)
		check(request("PUT", fmt.Sprintf("/api/v1/jobs/%d/application", opening.ID), "report-applicant", ""), 200)
		path := fmt.Sprintf("/api/v1/admin/reports/internal/%d", opening.ID)
		check(request("GET", path, "applicant-viewer", ""), 403)
		exec("INSERT INTO access_role_permissions(role_id,permission_key) VALUES ($1,'reports.read')", publisherRole)
		response := request("GET", path, "publisher", "")
		check(response, 200)
		var snapshot report
		if err := json.Unmarshal(response.Body.Bytes(), &snapshot); err != nil || snapshot.ID != opening.ID ||
			len(snapshot.Metrics) == 0 || snapshot.Metrics[0].Label != "Verified applications" {
			t.Fatalf("opening report did not return the receipt metric: %s", response.Body)
		}
	})
	t.Run("feed visibility and private bookmarks", func(t *testing.T) {
		account("reader", true, false)
		account("feed-outsider", false, false)
		post := readJob(request("POST", adminPath, "publisher", `{"kind":"post","description":"Feed example","audience":{"verifiedUsers":true}}`), 201)
		jobs = append(jobs, post.ID)
		path := fmt.Sprintf("%s/%d", feedPath, post.ID)
		check(request("GET", feedPath, "", ""), 401)
		check(request("GET", feedPath, "applicant-viewer", ""), 403)
		check(request("GET", feedPath+"?before=123", "reader", ""), 400)
		check(request("GET", path, "feed-outsider", ""), 404)
		check(request("PUT", path+"/bookmark", "feed-outsider", ""), 404)
		exec("INSERT INTO access_role_permissions VALUES ($1,'feed.staff.view')", publisherRole)
		check(request("GET", path, "publisher", ""), 200)
		draft := newJob("{}")
		check(request("GET", fmt.Sprintf("%s/%d", feedPath, draft.ID), "publisher", ""), 404)
		saved := func(who string, expected int) {
			t.Helper()
			response := request("GET", feedPath+"?view=saved", who, "")
			check(response, 200)
			var page feedPage
			if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil || len(page.Items) != expected ||
				expected == 1 && (!page.Items[0].Saved || page.Items[0].ID != post.ID || page.Items[0].RecipientCount != nil) {
				t.Fatalf("unexpected saved content for %s: %s", who, response.Body)
			}
		}
		for i := 0; i < 2; i++ {
			check(request("PUT", path+"/bookmark", "reader", ""), 204)
		}
		saved("reader", 1)
		saved("publisher", 0)
		if strings.Contains(request("GET", feedPath+"?view=jobs", "reader", "").Body.String(), "Feed example") {
			t.Fatal("announcement in job view")
		}
		for i := 0; i < 2; i++ {
			check(request("DELETE", path+"/bookmark", "reader", ""), 204)
		}
		saved("reader", 0)
		check(request("PUT", path+"/bookmark", "reader", ""), 204)
		check(request("DELETE", fmt.Sprintf("%s/%d", adminPath, post.ID), "publisher", ""), 204)
		saved("reader", 0)
		check(request("GET", path, "publisher", ""), 404)
	})
	t.Run("private media follows its post", func(t *testing.T) {
		account("media-reader", true, false)
		account("media-outsider", false, false)
		post := newJob(`{"kind":"post","description":"Office hours","attachments":[{"type":"application/pdf","name":"schedule.pdf","download":true,"data":"JVBERi0xLjQKJSVFT0YK"}]}`)
		if len(post.Attachments) != 1 || post.Attachments[0].ID == "" || post.Attachments[0].Data != nil {
			t.Fatal("draft missing private attachment metadata")
		}
		url := "/api/v1/post-media/" + post.Attachments[0].ID
		check(request("GET", url, "", ""), 401)
		check(request("GET", url, "publisher", ""), 200)
		check(request("GET", url, "media-reader", ""), 404)
		path := fmt.Sprintf("%s/%d", adminPath, post.ID)
		check(request("PUT", path+"/publication", "publisher", `{"revision":1,"audience":{"verifiedUsers":true}}`), 200)
		check(request("GET", url, "media-outsider", ""), 404)
		check(request("GET", url, "media-reader", ""), 200)
		check(request("DELETE", path, "publisher", ""), 204)
		check(request("GET", url, "media-reader", ""), 404)
	})

	t.Run("submitted resumes keep their exact bytes and their opening access", func(t *testing.T) {
		const owner = "resume-owner"
		student := account(owner, true, false)
		const resumePath = "/api/v1/resumes"
		const first = "First resume"
		const second = "Second resume"
		version := func(name, text string) int64 {
			t.Helper()
			body := fmt.Sprintf(`{"name":%q,"content":%q}`, name, base64.StdEncoding.EncodeToString([]byte(text)))
			response := request("POST", resumePath, owner, body)
			check(response, 200)
			var v resumes.Version
			if err := json.Unmarshal(response.Body.Bytes(), &v); err != nil || v.ID == 0 {
				t.Fatalf("invalid upload receipt: %s", response.Body)
			}
			return v.ID
		}
		versionID := version("first.txt", first)
		original := fmt.Sprintf("%s/%d", resumePath, versionID)
		replacement := fmt.Sprintf("%s/%d/default", resumePath, version("second.txt", second))
		check(request("PUT", original+"/default", owner, ""), 200)
		check(request("POST", original+"/preview", "verified", ""), 404)
		opening := newJob(`{"title":"Resume fixture","company":"Test","description":"Test"}`)
		check(request("PUT", fmt.Sprintf("%s/%d/publication", adminPath, opening.ID), "publisher", `{"revision":1,"audience":{"verifiedUsers":true}}`), 200)
		applyPath := fmt.Sprintf("/api/v1/jobs/%d/application", opening.ID)
		body := fmt.Sprintf(`{"resumeId":%d}`, versionID)
		check(request("PUT", applyPath, "verified", body), 409)
		check(request("PUT", applyPath, owner, body), 200)

		var applicationID int64
		if err := pool.QueryRow(ctx, "SELECT id FROM job_applications WHERE job_id=$1 AND user_id=$2", opening.ID, student).Scan(&applicationID); err != nil {
			t.Fatal(err)
		}
		reviewerURL := fmt.Sprintf("%s/%d/applicants/%d/resume", adminPath, opening.ID, applicationID)
		ownerURL := fmt.Sprintf("/api/v1/my-applications/%d/resume", applicationID)
		verify := func(url, who string) {
			t.Helper()
			response := request("POST", url, who, "")
			check(response, 200)
			var file resumes.File
			if err := json.Unmarshal(response.Body.Bytes(), &file); err != nil || string(file.Content) != first {
				t.Fatal("submission did not retain the selected version")
			}
			if !strings.Contains(response.Header().Get("Cache-Control"), "no-store") {
				t.Fatal("private resume must not be cached")
			}
			check(request("GET", url, who, ""), 405)
		}
		verify(reviewerURL, "applicant-viewer")
		check(request("PUT", replacement, owner, ""), 200)
		check(request("DELETE", original, owner, ""), 200)
		check(request("POST", original+"/preview", owner, ""), 404)
		verify(reviewerURL, "applicant-viewer")
		verify(ownerURL, owner)
		check(request("POST", reviewerURL, "publisher", ""), 403)
		check(request("POST", ownerURL, "verified", ""), 404)
		check(request("POST", fmt.Sprintf("%s/%d/applicants/%d/resume", adminPath, expired.ID, applicationID), "applicant-viewer", ""), 404)
	})
}
