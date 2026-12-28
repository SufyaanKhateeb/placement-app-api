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
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestFollowUpTenThousandRecipients(t *testing.T) {
	database := os.Getenv("PLACEMENT_TEST_DATABASE_URL")
	if database == "" {
		t.Skip("requires a migrated test database in PLACEMENT_TEST_DATABASE_URL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	fixture := fmt.Sprintf("followup-%d", time.Now().UnixNano())
	var actor int
	var opening, role int64
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		run := func(query string, args ...any) {
			if _, err := pool.Exec(ctx, query, args...); err != nil {
				t.Errorf("clean follow-up fixture: %v", err)
			}
		}
		run("DELETE FROM access_audit WHERE action IN ('follow_up.previewed','follow_up.sent') AND detail->>'jobId'=$1", fmt.Sprint(opening))
		run("DELETE FROM notifications WHERE kind='application_reminder' AND target_id=$1", opening)
		run("DELETE FROM job_opportunities WHERE id=$1", opening)
		run("DELETE FROM app_user WHERE email LIKE $1", fixture+"-%@example.invalid")
		run("DELETE FROM access_roles WHERE id=$1", role)
	})
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	scan := func(target any, query string, args ...any) {
		t.Helper()
		if err := pool.QueryRow(ctx, query, args...).Scan(target); err != nil {
			t.Fatal(err)
		}
	}

	scan(&actor, `INSERT INTO app_user(firstname,lastname,email,password)
 VALUES ('Follow-up','Fixture',$1,'unused') RETURNING id`, fixture+"-actor@example.invalid")
	exec("INSERT INTO admin_memberships(user_id) VALUES ($1)", actor)
	scan(&role, "INSERT INTO access_roles(key,name) VALUES ($1,'Follow-up fixture') RETURNING id", fixture)
	exec("INSERT INTO access_role_permissions(role_id,permission_key) VALUES ($1,$2)", role, followUpPermission)
	exec("INSERT INTO admin_membership_roles(user_id,role_id) VALUES ($1,$2)", actor, role)
	scan(&opening, `INSERT INTO job_opportunities(company,title,description,requirements,contact,application_instructions,
 published_at,publisher_type,publisher_id,verified_audience,recipient_count)
 VALUES ('Fixture','Follow-up fixture','Measure candidate selection','','','',now(),'user',$1,true,10000)
 RETURNING id`, actor)
	exec(`WITH students AS (
 INSERT INTO app_user(firstname,lastname,email,password,verified)
 SELECT 'Follow-up','Fixture',$1||'-'||i||'@example.invalid','unused',true FROM generate_series(1,10000) i
 RETURNING id)
 INSERT INTO job_deliveries(user_id,job_id) SELECT id,$2 FROM students`, fixture, opening)
	var students []int
	scan(&students, "SELECT array(SELECT user_id FROM job_deliveries WHERE job_id=$1 ORDER BY user_id LIMIT 4)", opening)
	if len(students) != 4 {
		t.Fatal("expected fixture recipients")
	}
	exec("INSERT INTO job_applications(user_id,job_id) VALUES ($1,$2)", students[0], opening)
	exec("INSERT INTO activity_choices(user_id,reminders) VALUES ($1,false)", students[1])

	mux := http.NewServeMux()
	session := fixtureSessions{claims: map[string]types.CustomClaims{
		"coordinator": {Id: actor, Type: types.RoleUser, AdminMode: true},
	}}
	RegisterRoutes(mux, pool, session, "https://example.invalid", nil)
	path := fmt.Sprintf("/api/v1/admin/reports/opening/%d/follow-up", opening)
	request := func(method, path, body string, want int, out any) time.Duration {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctx)
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: "ACCESS_TOKEN", Value: "coordinator"})
		w := httptest.NewRecorder()
		start := time.Now()
		mux.ServeHTTP(w, r)
		elapsed := time.Since(start)
		if w.Code != want {
			t.Fatalf("got HTTP %d, want %d: %s", w.Code, want, w.Body)
		}
		if out != nil {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
		return elapsed
	}
	var preview followUpPreview
	previewTime := request(http.MethodPost, path, "{}", http.StatusOK, &preview)
	if preview.Count != 9998 {
		t.Fatalf("got %d previewed recipients, want 9998", preview.Count)
	}
	previewPath := fmt.Sprintf("%s/%d", path, preview.ID)
	var recipients []followUpRecipient
	pageTime := request(http.MethodGet, previewPath+"?page=1", "", http.StatusOK, &recipients)
	if len(recipients) != followUpPageSize || recipients[0].ID != students[2] {
		t.Fatal("the first page did not reflect the active fixture recipients")
	}

	request(http.MethodPost, previewPath+"/send", "{}", http.StatusBadRequest, nil)
	exec("INSERT INTO job_applications(user_id,job_id) VALUES ($1,$2)", students[2], opening)
	exec("INSERT INTO activity_choices(user_id,reminders) VALUES ($1,false)", students[3])
	var result struct{ Sent, Skipped int }
	sendTime := request(http.MethodPost, previewPath+"/send", `{"confirmed":true}`, http.StatusOK, &result)
	if result.Sent != 9996 || result.Skipped != 2 {
		t.Fatalf("got %+v, want 9996 sent and 2 skipped", result)
	}
	request(http.MethodPost, previewPath+"/send", `{"confirmed":true}`, http.StatusOK, &result)
	var count int
	scan(&count, "SELECT count(*) FROM notifications WHERE kind='application_reminder' AND target_id=$1", opening)
	if count != 9996 {
		t.Fatalf("got %d reminder notifications after retry, want 9996", count)
	}
	exec("DELETE FROM access_role_permissions WHERE role_id=$1 AND permission_key=$2", role, followUpPermission)
	request(http.MethodPost, path, "{}", http.StatusForbidden, nil)
	t.Logf("10,000 deliveries: preview %s, first page %s, send and recheck %s", previewTime, pageTime, sendTime)
}
