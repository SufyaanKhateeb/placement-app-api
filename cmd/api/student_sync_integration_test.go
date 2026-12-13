package api

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SufyaanKhateeb/college-placement-app-api/config"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/auth"
	"github.com/SufyaanKhateeb/college-placement-app-api/types"
)

type syncRun struct {
	Status, Trigger, Failure     string
	Updated, Unchanged, Rejected int
	Issues                       []struct {
		Row  int
		Code string
	}
}

func TestStudentSyncPostgres(t *testing.T) {
	ctx, pool, migration := isolatedTestDatabase(t)
	if err := migration.Up(); err != nil {
		t.Fatal(err)
	}
	// Check that the migration can be rolled back and reapplied on an existing database.
	if err := migration.Steps(-1); err != nil {
		t.Fatal(err)
	}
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

	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO admin_user (id, firstname, lastname, email, password)
		VALUES (1,'Super','Admin','super@example.invalid','unused')`)
	exec(`INSERT INTO admin_user (id, firstname, lastname, email, password)
		VALUES (2,'Other','Admin','ordinary@example.invalid','unused')`)
	exec(`INSERT INTO app_user (id, firstname, lastname, email, password, verified) VALUES
		(1,'Original','Name','one@example.invalid','original',FALSE),
		(2,'Original','Name','two@example.invalid','',FALSE),
		(3,'Original','Name','duplicate@example.invalid','unused',FALSE),
		(4,'Original','Name','DUPLICATE@example.invalid','unused',FALSE),
		(5,'Original','Name','unverified@example.invalid','unused',TRUE),
		(6,'Original','Name','two-ids@example.invalid','unused',FALSE)`)
	exec(`INSERT INTO verified_user_emails VALUES
		(1,'one@example.invalid'),(3,'duplicate@example.invalid'),(4,'duplicate@example.invalid'),(6,'two-ids@example.invalid')`)
	exec(`INSERT INTO oidc_identity (issuer, subject, user_id) VALUES ('https://accounts.google.com','two',2)`)

	var fixture struct {
		sync.Mutex
		body    string
		status  int
		entered chan struct{}
		release chan struct{}
	}
	setFixture := func(status int, body string, entered, release chan struct{}) {
		fixture.Lock()
		defer fixture.Unlock()
		fixture.status, fixture.body, fixture.entered, fixture.release = status, body, entered, release
	}
	adapter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer fixture-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fixture.Lock()
		status, body, entered, release := fixture.status, fixture.body, fixture.entered, fixture.release
		fixture.Unlock()
		if entered != nil {
			close(entered)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer adapter.Close()

	const (
		origin      = "http://localhost:3000"
		scheduleKey = "example-scheduler-token-with-32-characters"
		listPath    = "/api/v1/admin/student-sync"
		manualPath  = listPath + "/registrar"
		tickPath    = "/api/v1/internal/student-sync/registrar"
	)
	t.Setenv("STUDENT_SYNC_SOURCES", `[{"id":"registrar","url":"`+adapter.URL+`","token":"fixture-secret","intervalMinutes":60}]`)
	t.Setenv("STUDENT_SYNC_SCHEDULER_TOKEN", scheduleKey)
	server, err := configuredHandler(ctx, pool, origin, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	token := func(accountType string, id int) string {
		t.Helper()
		signed, err := (&auth.AuthService{}).SignJwt(time.Minute, types.CustomClaims{Type: accountType, Id: id})
		if err != nil {
			t.Fatal(err)
		}
		return signed
	}
	super, ordinary, student := token(types.RoleAdmin, 1), token(types.RoleAdmin, 2), token(types.RoleUser, 1)
	send := func(method, path, requestOrigin, cookie, bearer string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, nil).WithContext(ctx)
		if requestOrigin != "" {
			request.Header.Set("Origin", requestOrigin)
		}
		if cookie != "" {
			request.AddCookie(&http.Cookie{Name: "ACCESS_TOKEN", Value: cookie})
		}
		if bearer != "" {
			request.Header.Set("Authorization", "Bearer "+bearer)
		}
		response := httptest.NewRecorder()
		server.ServeHTTP(response, request)
		return response
	}
	expect := func(response *httptest.ResponseRecorder, want int) {
		t.Helper()
		if response.Code != want {
			t.Fatalf("want HTTP %d, got %d: %s", want, response.Code, response.Body)
		}
	}
	decode := func(response *httptest.ResponseRecorder, target any) {
		t.Helper()
		if err := json.Unmarshal(response.Body.Bytes(), target); err != nil {
			t.Fatal(err)
		}
	}
	readStatus := func() (bool, *syncRun) {
		t.Helper()
		response := send("GET", listPath, origin, super, "")
		expect(response, 200)
		var sources []struct {
			ID      string
			Running bool
			Latest  *syncRun
		}
		decode(response, &sources)
		if len(sources) != 1 || sources[0].ID != "registrar" {
			t.Fatalf("unexpected sources: %+v", sources)
		}
		return sources[0].Running, sources[0].Latest
	}
	manual := func() syncRun {
		t.Helper()
		response := send("POST", manualPath, origin, super, "")
		expect(response, 200)
		var result syncRun
		decode(response, &result)
		return result
	}

	for _, method := range []string{"GET", "POST"} {
		path := listPath
		if method == "POST" {
			path = manualPath
		}
		expect(send(method, path, origin, "", ""), 401)
		expect(send(method, path, origin, ordinary, ""), 403)
		expect(send(method, path, origin, student, ""), 403)
	}
	expect(send("POST", manualPath, "https://untrusted.example.invalid", super, ""), 403)
	expect(send("POST", tickPath, "", super, ""), 401)
	expect(send("POST", tickPath, "", "", "invalid-token"), 401)
	if running, latest := readStatus(); running || latest != nil {
		t.Fatalf("new source has a run: running=%v, latest=%+v", running, latest)
	}

	const snapshot = `{"version":1,"records":[
		{"studentId":"A","email":" ONE@example.invalid ","cgpa":{"value":8.5,"scale":10},"activeBacklogCount":0},
		{"studentId":"B","email":"two@example.invalid","cgpa":null},
		{"studentId":"C","email":"duplicate@example.invalid"},
		{"studentId":"D","email":"unverified@example.invalid"},
		{"studentId":"E","email":"absent@example.invalid"},
		{"studentId":"F"},
		{"studentId":"G","cgpa":{"value":3}},
		{"studentId":"H","activeBacklogCount":-1},
		{"email":"one@example.invalid"},
		false,
		{"studentId":"J","email":"two-ids@example.invalid"},
		{"studentId":"K","email":"two-ids@example.invalid"},
		{"studentId":"L","email":"two-ids@example.invalid"},
		{"studentId":"L","email":"two-ids@example.invalid"}
	]}`
	entered, release := make(chan struct{}), make(chan struct{})
	setFixture(200, snapshot, entered, release)
	first := make(chan *httptest.ResponseRecorder, 1)
	go func() { first <- send("POST", manualPath, origin, super, "") }()
	select {
	case <-entered:
	case response := <-first:
		t.Fatalf("request did not reach the adapter: %d %s", response.Code, response.Body)
	case <-time.After(5 * time.Second):
		t.Fatal("request did not reach the adapter")
	}
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	if running, latest := readStatus(); !running || latest != nil {
		t.Fatalf("expected first run in progress: running=%v, latest=%+v", running, latest)
	}
	expect(send("POST", manualPath, origin, super, ""), 409)
	expect(send("POST", tickPath, "", "", scheduleKey), 204)
	close(release)
	response := <-first
	expect(response, 200)
	var firstRun syncRun
	decode(response, &firstRun)
	if firstRun.Status != "partial" || firstRun.Trigger != "manual" || firstRun.Updated != 2 || firstRun.Unchanged != 0 || firstRun.Rejected != 12 {
		t.Fatalf("unexpected initial run: %+v", firstRun)
	}
	codes := []string{}
	for _, issue := range firstRun.Issues {
		codes = append(codes, issue.Code)
	}
	if !slices.Equal(codes, []string{"ambiguous_account", "unmatched_account", "unmatched_account", "missing_match_email",
		"invalid_cgpa", "invalid_backlog_count", "invalid_student_id", "invalid_record", "ambiguous_account", "ambiguous_account",
		"duplicate_student_id", "duplicate_student_id"}) {
		t.Fatalf("unexpected rejection codes: %v", codes)
	}

	var cgpa, scale float64
	var backlogs int
	var seen time.Time
	if err := pool.QueryRow(ctx, `SELECT cgpa,cgpa_scale,active_backlog_count,last_seen_at
		FROM synced_student_records WHERE source='registrar' AND user_id=1`).Scan(&cgpa, &scale, &backlogs, &seen); err != nil ||
		cgpa != 8.5 || scale != 10 || backlogs != 0 {
		t.Fatalf("stored values: %v/%v, backlogs=%d, err=%v", cgpa, scale, backlogs, err)
	}
	var untouched bool
	if err := pool.QueryRow(ctx, `SELECT firstname='Original' AND lastname='Name' AND email='one@example.invalid'
		AND password='original' AND NOT verified FROM app_user WHERE id=1`).Scan(&untouched); err != nil || !untouched {
		t.Fatalf("app user changed: %v", err)
	}
	setFixture(200, snapshot, nil, nil)
	if rerun := manual(); rerun.Updated != 0 || rerun.Unchanged != 2 || rerun.Rejected != 12 {
		t.Fatalf("unexpected rerun: %+v", rerun)
	}
	var fresh time.Time
	if err := pool.QueryRow(ctx, `SELECT last_seen_at FROM synced_student_records WHERE user_id=1`).Scan(&fresh); err != nil || !fresh.After(seen) {
		t.Fatalf("unchanged row freshness did not advance: %v (%v)", fresh, err)
	}
	expect(send("POST", tickPath, "", "", scheduleKey), 204)

	setFixture(200, `{"version":1,"records":[{"studentId":"A","email":"two@example.invalid"},{"studentId":"B","cgpa":{"value":3,"scale":4},"activeBacklogCount":0}]}`, nil, nil)
	// Student B has no grades until the scheduled connector run.
	exec(`UPDATE app_user SET verified=true WHERE id=2`)
	exec(`INSERT INTO job_opportunities(company,title,description,requirements,contact,application_instructions,
 published_at,publisher_type,publisher_id,verified_audience,recipient_count,academic_source,minimum_cgpa,grading_scale,no_active_backlogs)
 VALUES ('Employer','Intern','Open','','','',now(),'admin',1,true,1,'registrar',7.5,10,true)`)
	exec(`INSERT INTO job_deliveries(user_id,job_id) VALUES (2,1)`)
	applicant := token(types.RoleUser, 2)
	const applyPath = "/api/v1/jobs/1/application"
	expect(send("PUT", applyPath, origin, applicant, ""), http.StatusForbidden)
	exec(`UPDATE student_sync_runs SET started_at = started_at - interval '2 hours'`)
	response = send("POST", tickPath, "", "", scheduleKey)
	expect(response, 200)
	expect(send("PUT", applyPath, origin, applicant, ""), http.StatusOK)
	var scheduled syncRun
	decode(response, &scheduled)
	if scheduled.Trigger != "scheduled" || scheduled.Updated != 1 || scheduled.Rejected != 1 ||
		len(scheduled.Issues) != 1 || scheduled.Issues[0].Code != "conflicting_link" {
		t.Fatalf("unexpected scheduled run: %+v", scheduled)
	}
	var preserved bool
	if err := pool.QueryRow(ctx, `SELECT cgpa=8.5 AND last_seen_at=$1 FROM synced_student_records WHERE user_id=1`, fresh).
		Scan(&preserved); err != nil || !preserved {
		t.Fatalf("rejected row changed: %v", err)
	}
	setFixture(200, `{"version":1,"records":[{"studentId":"A"}]}`, nil, nil)
	if missing := manual(); missing.Status != "succeeded" || missing.Updated != 1 {
		t.Fatalf("missing academic fields should clear values: %+v", missing)
	}
	if err := pool.QueryRow(ctx, `SELECT cgpa IS NULL AND cgpa_scale IS NULL AND active_backlog_count IS NULL
		FROM synced_student_records WHERE user_id=1`).Scan(&preserved); err != nil || !preserved {
		t.Fatalf("missing values were not cleared: %v", err)
	}
	setFixture(200, `{"version":2,"records":[]}`, nil, nil)
	if failure := manual(); failure.Status != "failed" || failure.Failure != "invalid_snapshot" {
		t.Fatalf("unexpected invalid snapshot result: %+v", failure)
	}
	setFixture(502, "private connector error", nil, nil)
	if failure := manual(); failure.Status != "failed" || failure.Failure != "connector_unavailable" {
		t.Fatalf("unexpected connector failure: %+v", failure)
	}
	if running, latest := readStatus(); running || latest == nil || latest.Failure != "connector_unavailable" {
		t.Fatalf("connector failure not persisted: running=%v, latest=%+v", running, latest)
	}
	exec(`ALTER TABLE synced_student_records ADD CHECK (cgpa IS NULL OR cgpa < 9)`)
	setFixture(200, `{"version":1,"records":[{"studentId":"A","cgpa":{"value":9,"scale":10}}]}`, nil, nil)
	if failure := manual(); failure.Status != "failed" || failure.Failure != "storage_failure" || failure.Updated != 0 {
		t.Fatalf("unexpected storage failure: %+v", failure)
	}
	if err := pool.QueryRow(ctx, `SELECT cgpa IS NULL FROM synced_student_records WHERE user_id=1`).Scan(&preserved); err != nil || !preserved {
		t.Fatalf("failed storage changed the record: %v", err)
	}

	t.Run("dynamic audiences follow sync and freeze on publication", func(t *testing.T) {
		const jobs = "/api/v1/admin/jobs"
		const audiences = jobs + "/audiences"
		call := func(method, path, body, cookie string, status int) string {
			t.Helper()
			req := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctx)
			req.Header.Set("Origin", origin)
			req.Header.Set("Content-Type", "application/json")
			req.AddCookie(&http.Cookie{Name: "ACCESS_TOKEN", Value: cookie})
			res := httptest.NewRecorder()
			server.ServeHTTP(res, req)
			expect(res, status)
			return res.Body.String()
		}
		for _, cookie := range []string{ordinary, student} {
			call("GET", audiences, "", cookie, 403)
			call("POST", audiences+"/preview", "{}", cookie, 403)
			call("POST", audiences, "{}", cookie, 403)
		}
		preview := func(rule string, count string) {
			t.Helper()
			got := call("POST", audiences+"/preview", `{"rule":`+rule+"}", super, 200)
			if !strings.Contains(got, `"total":`+count) {
				t.Fatal(got)
			}
		}
		const years = `{"field":"currentYear","op":"eq","other":"graduationYear"}`
		preview(years, "0")
		preview(`{"field":"department","op":"missing"}`, "6")
		call("POST", audiences+"/preview", `{"rule":{"field":"yearOfStudy","op":"eq","other":"graduationYear"}}`, super, 400)
		call("POST", audiences, `{"name":"Bad","rule":{"field":"password","op":"present"}}`, super, 400)
		estimate := func(count string) {
			got := call("POST", jobs+"/audience-preview", `{"savedIds":[1,2]}`, super, 200)
			if !strings.Contains(got, `"recipientCount":`+count) {
				t.Fatal(got)
			}
		}
		estimate("0")
		setFixture(200, `{"version":1,"records":[{"studentId":"A","currentYear":2026,"graduationYear":2026},{"studentId":"B","department":"Engineering","programYears":4,"yearOfStudy":4,"custom":{"campus":"Main"}}]}`, nil, nil)
		if result := manual(); result.Updated != 2 {
			t.Fatal(result)
		}
		preview(years, "1")
		preview(`{"field":"finalYear","op":"eq","value":"true"}`, "2")
		estimate("1")
		const campus = `{"field":"custom.string.campus","op":"eq","value":"Main"}`
		preview(campus, "1")
		preview(`{"join":"or","rules":[`+years+`,{"join":"and","rules":[`+campus+`,{"field":"verified","op":"eq","value":"true"}]}]}`, "2")
		preview(`{"field":"department","op":"ne","value":"Engineering"}`, "0")
		preview(`{"field":"createdAt","op":"gte","value":"2000-01-01"}`, "6")
		call("POST", audiences+"/preview", `{"rule":{"field":"activeBacklogCount","op":"gt","value":"NaN"}}`, super, 400)
		call("POST", audiences+"/preview", `{"rule":{"join":"or","rules":[]}}`, super, 400)
		call("POST", audiences, `{"name":"Main campus","rule":`+campus+"}", super, 200)
		call("POST", jobs, `{"company":"Employer","title":"Engineer","description":"Join"}`, super, 201)
		publish := func() {
			got := call("PUT", jobs+"/2/publication", `{"revision":1,"audience":{"savedIds":[5,2,1,1]}}`, super, 200)
			if !strings.Contains(got, `"recipientCount":1`) || !strings.Contains(got, "Main campus") {
				t.Fatal(got)
			}
		}
		publish()
		call("POST", audiences, `{"id":5,"name":"Calendar years","rule":`+years+"}", super, 200)
		setFixture(200, `{"version":1,"records":[{"studentId":"B","programYears":4,"yearOfStudy":3}]}`, nil, nil)
		manual()
		estimate("0")
		publish()
		var ok bool
		if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM job_deliveries WHERE job_id=2 AND user_id=2)=1
 AND (SELECT count(*) FROM notifications WHERE target_id=2 AND kind='job_delivered')=1
 AND (SELECT count(*) FROM access_audit WHERE action IN ('audience.created','audience.updated'))=2
 AND EXISTS(SELECT FROM access_audit WHERE action='job.published' AND detail->'savedSnapshot'->2->>'name'='Main campus')`).Scan(&ok); err != nil || !ok {
			t.Fatalf("delivery or audit mismatch: %v", err)
		}
	})
}
