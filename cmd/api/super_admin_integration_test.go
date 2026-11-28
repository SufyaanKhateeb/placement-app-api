package api

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/SufyaanKhateeb/college-placement-app-api/service/access"
	"github.com/SufyaanKhateeb/college-placement-app-api/types"
	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/postgres"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestSuperAdminBootstrapPostgres(t *testing.T) {
	for _, existing := range []bool{false, true} {
		name := "fresh with concurrent inserts"
		if existing {
			name = "upgrade with existing roles"
		}
		t.Run(name, func(t *testing.T) {
			ctx, pool, migration := superAdminTestDatabase(t)
			exec := func(query string, args ...any) {
				t.Helper()
				if _, err := pool.Exec(ctx, query, args...); err != nil {
					t.Fatal(err)
				}
			}
			const insertAdmin = `INSERT INTO admin_user (id, firstname, lastname, email, password, createdat)
				VALUES ($1, 'Test', 'Admin', $2, 'fixture', $3)`
			created := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

			if existing {
				// These accounts predate RBAC, so its original backfill uses timestamp then ID.
				if err := migration.Migrate(20261124151000); err != nil {
					t.Fatal(err)
				}
				exec(insertAdmin, 3, "newer@example.invalid", created.Add(time.Hour))
				exec(insertAdmin, 2, "second@example.invalid", created)
				exec(insertAdmin, 1, "first@example.invalid", created)
				if err := migration.Migrate(20261128180000); err != nil {
					t.Fatal(err)
				}
				exec(`INSERT INTO access_roles (key, name) VALUES ('super-admin', 'Existing custom role')`)
				exec(`INSERT INTO access_assignments SELECT 'admin', 2, id FROM access_roles WHERE key = 'super-admin'`)
			}
			if err := migration.Up(); err != nil {
				t.Fatal(err)
			}

			if !existing {
				first, err := pool.Begin(ctx)
				if err != nil {
					t.Fatal(err)
				}
				defer first.Rollback(ctx)
				if _, err := first.Exec(ctx, insertAdmin, 1, "first@example.invalid", created); err != nil {
					t.Fatal(err)
				}
				done := make(chan error, 1)
				go func() {
					_, err := pool.Exec(ctx, insertAdmin, 2, "second@example.invalid", created)
					done <- err
				}()
				if err := first.Commit(ctx); err != nil {
					t.Fatal(err)
				}
				if err := <-done; err != nil {
					t.Fatal(err)
				}
			}

			exec(`SELECT bootstrap_role_manager(2)`)
			exec(`INSERT INTO access_permissions (key, label, reserved) VALUES ('test.future', 'Future admin capability', TRUE)`)
			store := access.Store{DB: pool}
			for _, id := range []int{1, 2} {
				permissions, err := store.Resolve(ctx, types.TokenInput{Id: id, Type: types.RoleAdmin})
				if err != nil {
					t.Fatal(err)
				}
				for _, permission := range []string{access.ManageRoles, access.PublishJobs, access.SyncStudents, "test.future"} {
					if got := slices.Contains(permissions, permission); got != (id == 1) {
						t.Fatalf("admin %d has %s = %v", id, permission, got)
					}
				}
			}
			var grants int
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM access_audit
				WHERE action = 'role.super_admin_bootstrapped' AND (detail->>'accountId')::int = 1`).Scan(&grants); err != nil || grants != 1 {
				t.Fatalf("expected a single audited grant, got %d (%v)", grants, err)
			}
			if existing {
				var preserved bool
				err := pool.QueryRow(ctx, `SELECT EXISTS (
					SELECT 1 FROM access_assignments a JOIN access_roles r ON r.id = a.role_id
					WHERE a.account_type = 'admin' AND a.account_id = 2 AND r.key = 'super-admin' AND NOT r.bootstrap_only
				)`).Scan(&preserved)
				if err != nil || !preserved {
					t.Fatalf("existing custom grant was not preserved (%v)", err)
				}
				if err := migration.Steps(-1); err != nil {
					t.Fatal(err)
				}
				if err := migration.Up(); err != nil {
					t.Fatal(err)
				}
			}

			exec(`DELETE FROM admin_user WHERE id = 1`)
			exec(insertAdmin, 4, "later@example.invalid", created.Add(2*time.Hour))
			var lost bool
			if err := pool.QueryRow(ctx, `SELECT admin_id IS NULL FROM access_bootstrap`).Scan(&lost); err != nil || !lost {
				t.Fatalf("bootstrap moved to a later admin (%v)", err)
			}
		})
	}
}

func superAdminTestDatabase(t *testing.T) (context.Context, *pgxpool.Pool, *migrate.Migrate) {
	t.Helper()
	source := os.Getenv("PLACEMENT_TEST_DATABASE_URL")
	if source == "" {
		t.Skip("requires PLACEMENT_TEST_DATABASE_URL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	control, err := pgx.Connect(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { control.Close(context.Background()) })
	name := fmt.Sprintf("placement_super_admin_%d", time.Now().UnixNano())
	identifier := pgx.Identifier{name}.Sanitize()
	if _, err := control.Exec(ctx, "CREATE DATABASE "+identifier); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := control.Exec(ctx, "DROP DATABASE "+identifier); err != nil {
			t.Errorf("drop isolated test database: %v", err)
		}
	})
	dsn, err := url.Parse(source)
	if err != nil {
		t.Fatal(err)
	}
	dsn.Path = "/" + name
	migration, err := migrate.New("file://../migrate/migrations", dsn.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		sourceErr, dbErr := migration.Close()
		if err := errors.Join(sourceErr, dbErr); err != nil {
			t.Error(err)
		}
	})
	pool, err := pgxpool.New(ctx, dsn.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return ctx, pool, migration
}
