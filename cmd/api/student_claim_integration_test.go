package api

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SufyaanKhateeb/college-placement-app-api/config"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/auth"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/studentsync"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/user"
)

func TestStudentClaimsPostgres(t *testing.T) {
	ctx, db, migration := isolatedTestDatabase(t)
	if err := migration.Migrate(20261229110000); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO app_user(firstname,lastname,email,password) VALUES ('Existing','User','old@example.test','');
 INSERT INTO synced_student_records(source,student_id,user_id,last_seen_at) VALUES ('Campus SIS','1',1,now()),('Another','2',1,now())`)
	if err := migration.Up(); err != nil {
		t.Fatal(err)
	}
	check := func(q string, want int, args ...any) {
		t.Helper()
		var got int
		if err := db.QueryRow(ctx, q, args...).Scan(&got); err != nil || got != want {
			t.Fatalf("%s: got %d want %d (%v)", q, got, want, err)
		}
	}
	check("SELECT count(distinct workspace_student_id) FROM synced_student_records WHERE user_id=1", 1)
	exec(`WITH roster AS (
 INSERT INTO workspace_students(college_email,first_name) VALUES
 ('student601@campus.example.test','College'),('duplicate@example.test','First'),('duplicate@example.test','Second') RETURNING id
 ) INSERT INTO synced_student_records(source,student_id,workspace_student_id,last_seen_at)
 SELECT 'Legacy College',id::text,id,now() FROM roster`)

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	previous := config.Env
	t.Cleanup(func() { config.Env = previous })
	const origin = "http://localhost:5173"
	config.Env.PrivateKey, config.Env.PublicKey = key, &key.PublicKey
	config.Env.JWTExpirationTime, config.Env.FrontendOrigin = 300, origin
	var code string
	handler := newHandler(db, origin, studentsync.Settings{}, nil, nil, func(_ context.Context, _ string, c string) error { code = c; return nil })
	post := func(path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/v1/"+path, strings.NewReader(body))
		req.Header.Set("Origin", origin)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		r := httptest.NewRecorder()
		handler.ServeHTTP(r, req)
		return r
	}
	for _, email := range []string{"Student601@campus.example.test", "duplicate@example.test"} {
		r := post("users", fmt.Sprintf(`{"firstName":"Account","lastName":"User","email":%q,"password":"FixturePassword!8"}`, email), nil)
		if r.Code != 202 {
			t.Fatal(r.Code, r.Body)
		}
		cookie := r.Result().Cookies()[0]
		check("SELECT count(*) FROM workspace_students WHERE college_email=lower($1) AND user_id IS NOT NULL", 0, email)
		confirm := func() int {
			return post("auth/email-verifications/current/confirmations", fmt.Sprintf(`{"code":%q}`, code), cookie).Code
		}
		results := make(chan int, 2)
		for range 2 {
			go func() { results <- confirm() }()
		}
		a, b := <-results, <-results
		if !(a == 201 && b == 410 || a == 410 && b == 201) || confirm() != 410 {
			t.Fatalf("concurrent verification: %d %d", a, b)
		}
	}
	check(`SELECT count(*) FROM workspace_students w JOIN app_user u ON u.id=w.user_id
 JOIN synced_student_records s ON s.workspace_student_id=w.id AND s.user_id=u.id
 WHERE w.first_name='College' AND u.firstname='Account' AND w.college_email=lower(u.email)`, 1)
	check("SELECT count(*) FROM held_student_claims", 1)
	check("SELECT count(*) FROM workspace_students WHERE college_email='duplicate@example.test' AND user_id IS NULL", 2)
	check("SELECT count(*) FROM access_audit WHERE action='student.claimed'", 1)
	// A verified third-party Google address alone is not proof of current
	// college mailbox ownership. A managed-domain sign-in can claim it.
	exec("INSERT INTO workspace_students(college_email) VALUES ('managed@example.test')")
	identity := auth.GoogleIdentity{Issuer: "https://accounts.google.com", Subject: "managed", Email: "managed@example.test"}
	store := user.NewStore(db)
	if _, err := store.ResolveGoogleAccount(ctx, identity); err != nil {
		t.Fatal(err)
	}
	check("SELECT count(*) FROM workspace_students WHERE college_email='managed@example.test' AND user_id IS NULL", 1)
	identity.HostedDomain = "example.test"
	for range 2 {
		if _, err := store.ResolveGoogleAccount(ctx, identity); err != nil {
			t.Fatal(err)
		}
	}
	check("SELECT count(*) FROM workspace_students WHERE college_email='managed@example.test' AND user_id IS NOT NULL", 1)
	check("SELECT count(*) FROM access_audit WHERE action='student.claimed'", 2)
	exec("DELETE FROM app_user WHERE firstname='Account'")
	check("SELECT count(*) FROM synced_student_records WHERE source='Legacy College' AND user_id IS NULL", 3)
}
