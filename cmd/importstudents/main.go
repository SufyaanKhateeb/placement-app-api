// Command importstudents reconciles the approved PLA-64 development snapshot.
package main

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/SufyaanKhateeb/college-placement-app-api/config"
	"github.com/jackc/pgx/v5"
	"github.com/lpernett/godotenv"
)

//go:embed students.sql
var query string

//go:embed reconcile.sql
var reconcile string

//go:embed apply.sql
var apply string

func main() {
	env := flag.String("env", ".env.local", "API development environment file")
	confirm := flag.String("apply", "", "apply only the preview with this digest")
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := run(ctx, *env, *confirm); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func connect(ctx context.Context, cfg *pgx.ConnConfig) (*pgx.Conn, error) {
	db, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	var ok bool
	if err := db.QueryRow(ctx, `SELECT current_database()=$1 AND current_setting('neon.branch_id',true)='br-long-band-bd8m1qku'`, cfg.Database).Scan(&ok); err != nil || !ok {
		db.Close(ctx)
		return nil, errors.New("unexpected development branch or database")
	}
	return db, nil
}

func run(ctx context.Context, env, confirm string) error {
	if err := godotenv.Overload(env); err != nil {
		return err
	}
	url, err := config.LocalDatabaseURL()
	if err != nil {
		return err
	}
	cfg, err := pgx.ParseConfig(url)
	if err != nil || cfg.Host != "ep-green-bird-bdanx31v.c-8.us-east-2.aws.neon.tech" || cfg.Database != "placement_dev" {
		return errors.New("expected pinned placement_dev")
	}
	college := cfg.Copy()
	college.Database = "college_legacy_test"
	src, err := connect(ctx, college)
	if err != nil {
		return err
	}
	defer src.Close(ctx)
	var records [][]any
	err = pgx.BeginTxFunc(ctx, src, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, query)
		if err != nil {
			return err
		}
		records, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) ([]any, error) { return row.Values() })
		return err
	})
	if err != nil {
		return err
	}
	dst, err := connect(ctx, cfg)
	if err != nil {
		return err
	}
	defer dst.Close(ctx)
	return pgx.BeginFunc(ctx, dst, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout='5s';
  SET LOCAL placement.organization_id='1';
  LOCK TABLE app_user,admin_user,synced_student_records,workspace_students,student_source_keys IN SHARE ROW EXCLUSIVE MODE;
  CREATE TEMP TABLE incoming(student_id text PRIMARY KEY,email text UNIQUE NOT NULL,first_name text NOT NULL,last_name text NOT NULL,
    department text, graduation_year int,cgpa float8,cgpa_scale float8,backlogs int NOT NULL) ON COMMIT DROP`); err != nil {
			return err
		}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"incoming"}, []string{"student_id", "email", "first_name", "last_name", "department", "graduation_year", "cgpa", "cgpa_scale", "backlogs"}, pgx.CopyFromRows(records)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, reconcile); err != nil {
			return err
		}
		var matched, added, existing, outcomes int
		if err := tx.QueryRow(ctx, `SELECT count(*) FILTER(WHERE campus),count(*) FILTER(WHERE id IS NULL),
    count(*) FILTER(WHERE mapped), (SELECT count(*) FROM placement_outcomes) FROM plan`).Scan(&matched, &added, &existing, &outcomes); err != nil {
			return err
		}
		if len(records) != 5000 || matched != 600 || outcomes != 768 || !((added == 4400 && existing == 0) || (added == 0 && existing == 5000)) {
			return errors.New("unexpected roster or placement baseline")
		}
		payload, err := json.Marshal(records)
		if err != nil {
			return err
		}
		digest := fmt.Sprintf("%x", sha256.Sum256(payload))
		fmt.Printf("Campus SIS matches=%d new=%d already mapped=%d outcomes=%d digest=%s\n", matched, added, existing, outcomes, digest)
		if confirm == "" {
			return nil
		}
		if confirm != digest {
			return errors.New("source changed, preview again")
		}
		if existing == 5000 {
			return nil
		}
		_, err = tx.Exec(ctx, apply)
		return err
	})
}
