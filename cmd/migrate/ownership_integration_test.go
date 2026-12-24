package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// Replay the schema through PLA-46 in a disposable namespace. Other suites may
// be using the same database, so no existing tables or versions are touched.
func TestOrganizationOwnershipPostgres(t *testing.T) {
	url := os.Getenv("PLACEMENT_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("requires PLACEMENT_TEST_DATABASE_URL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	db, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("could not open test database")
	}
	defer db.Close(context.Background())

	schema := fmt.Sprintf("ownership_%d", time.Now().UnixNano())
	exec := func(sql string) {
		t.Helper()
		if _, err := db.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	script := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(string(data), "public.", schema+".")
	}
	exec("CREATE SCHEMA " + schema)
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		if _, err := db.Exec(cleanup, "ROLLBACK; DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	}()
	exec("SET search_path TO " + schema)
	const version = "migrations/20261223010000_organization_ownership"
	paths, err := filepath.Glob("migrations/*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		if path >= version {
			break
		}
		exec(script(path))
	}
	exec(`
        INSERT INTO app_user(firstname, lastname, email, password) VALUES
            ('U','One','same@example.invalid','unused'), ('U','Missing','missing@example.invalid','unused');
        INSERT INTO admin_user(firstname, lastname, email, password) VALUES ('A','One','same@example.invalid','unused');
        DELETE FROM access_accounts WHERE account_type='user' AND account_id=2;
        INSERT INTO admin_memberships VALUES (1);
        INSERT INTO admin_membership_roles SELECT 1,id FROM access_roles WHERE key='reviewer';
        INSERT INTO forms(draft) VALUES ('{}');
        INSERT INTO form_versions(form_id, version, definition) VALUES (1,1,'{"title":"Retain"}');
        INSERT INTO job_opportunities(company,title,description,requirements,contact,application_instructions)
          VALUES ('Company','Engineer','Role','','','');
        INSERT INTO job_deliveries VALUES (1,1);
        INSERT INTO job_applications(user_id,job_id,form_id,form_version,answers)
          VALUES (1,1,1,1,'{"a":"original"}');
        CREATE TEMP TABLE prior_grants AS SELECT * FROM access_assignments;
        CREATE TEMP TABLE prior_audit AS SELECT * FROM access_audit;
    `)
	audit := script("ownership-audit.sql")
	up, down := script(version+".up.sql"), script(version+".down.sql")
	exec(audit)
	exec(up)
	exec(audit)
	check := func(condition string) {
		t.Helper()
		var ok bool
		if err := db.QueryRow(ctx, "SELECT "+condition).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		if !ok {
			t.Fatalf("failed reconciliation: %s", condition)
		}
	}
	check(`(SELECT count(*) FROM organization_memberships WHERE organization_id=1 AND account_id=1 AND revoked_at IS NULL) = 2`)
	check(`(SELECT count(*) FROM organization_memberships) = 2`)
	check(`(SELECT count(*) FROM organization_ownership_quarantine WHERE reason IN ('missing_access_account','unknown_creator'))=2`)
	check(`EXISTS (SELECT FROM job_application_history WHERE organization_id=1 AND application_id=1 AND answers='{"a":"original"}' AND form_version=1)`)
	check(`NOT EXISTS (SELECT * FROM prior_grants EXCEPT SELECT account_type,account_id,role_id FROM access_assignments WHERE organization_id=1)`)
	check(`NOT EXISTS (SELECT * FROM prior_audit EXCEPT SELECT id,occurred_at,actor_type,actor_id,action,detail FROM access_audit WHERE organization_id=1)`)
	exec("INSERT INTO app_user(firstname, lastname, email, password) VALUES ('U','Three','new@example.invalid','unused')")
	check(`EXISTS (SELECT FROM organization_memberships WHERE organization_id=1 AND account_type='user' AND account_id=3)`)
	exec(down)
	check(`EXISTS (SELECT FROM job_applications WHERE id=1 AND answers='{"a":"original"}')`)
	exec(up)
	check(`(SELECT count(*) FROM organization_memberships)=3`)
	exec("INSERT INTO organizations (slug,name) VALUES ('second','Second')")
	if _, err := db.Exec(ctx, down); err == nil {
		t.Fatal("rollback must not flatten a second organization")
	}
	exec("ROLLBACK")
	check(`(SELECT count(*) FROM organizations)=2`)
}
