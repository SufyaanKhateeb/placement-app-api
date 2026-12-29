// Command legacyfixture builds and checks the isolated PLA-64 college source.
package main

import (
	"context"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"net/mail"
	"os"
	"reflect"
	"strings"
	"time"

	"github.com/SufyaanKhateeb/college-placement-app-api/config"
	"github.com/jackc/pgx/v5"
	"github.com/lpernett/godotenv"
)

//go:embed students.sql
var studentsSQL string

//go:embed rebuild.sql
var rebuildSQL string

const campusSQL = `
 SELECT s.student_id, u.email, u.firstname, u.lastname,
        s.attributes->>'department', (s.attributes->>'graduationYear')::int,
        s.cgpa, s.cgpa_scale, s.active_backlog_count
 FROM public.synced_student_records s JOIN public.app_user u ON u.id=s.user_id
 WHERE s.source='Campus SIS' AND s.organization_id=1
   AND u.email LIKE '%@campus.example.test'
 ORDER BY s.student_id`

type student struct {
	ID, Email, First, Last string
	Department             *string
	Graduation             *int
	Grade, Scale           *float64
	Backlogs               int
}

func main() {
	env := flag.String("env", ".env.local", "API development environment file")
	rebuild := flag.Bool("rebuild", false, "replace the six college fixture tables")
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := run(ctx, *env, *rebuild); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, env string, rebuild bool) error {
	if err := godotenv.Overload(env); err != nil {
		return err
	}
	url, err := config.LocalDatabaseURL()
	if err != nil {
		return err
	}
	cfg, err := pgx.ParseConfig(url)
	if err != nil || cfg.Host != "ep-green-bird-bdanx31v.c-8.us-east-2.aws.neon.tech" || cfg.Database != "placement_dev" {
		return errors.New("expected placement_dev on the verified Neon development endpoint")
	}
	source, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return err
	}
	defer source.Close(ctx)
	var campus []student
	err = pgx.BeginTxFunc(ctx, source, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		campus, err = read(ctx, tx, campusSQL)
		return err
	})
	if err != nil {
		return err
	}
	if len(campus) != 600 {
		return fmt.Errorf("expected 600 Campus SIS rows, got %d", len(campus))
	}

	target := cfg.Copy()
	target.Database = "college_legacy_test"
	db, err := pgx.ConnectConfig(ctx, target)
	if err != nil {
		return err
	}
	defer db.Close(ctx)
	opts := pgx.TxOptions{AccessMode: pgx.ReadOnly}
	if rebuild {
		opts.AccessMode = pgx.ReadWrite
	}
	err = pgx.BeginTxFunc(ctx, db, opts, func(tx pgx.Tx) error {
		var name string
		if err := tx.QueryRow(ctx, "SELECT current_database()").Scan(&name); err != nil {
			return err
		}
		if name != target.Database {
			return errors.New("unexpected college database")
		}
		if rebuild {
			if err := seed(ctx, tx, campus); err != nil {
				return err
			}
		}
		var total, current int
		if err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM college.students),
            count(*) FROM college.enrollments WHERE ended_on IS NULL`).Scan(&total, &current); err != nil {
			return err
		}
		if total != 5000 || current != total {
			return fmt.Errorf("expected 5000 students and current enrollments, got %d and %d", total, current)
		}
		rows, err := read(ctx, tx, studentsSQL)
		if err != nil {
			return err
		}
		return validate(campus, rows)
	})
	if err == nil {
		fmt.Println("college_legacy_test: 5000 unique students, 600 Campus SIS matches, 4400 new, 0 conflicts, 0 invalid")
	}
	return err
}

func read(ctx context.Context, tx pgx.Tx, sql string) ([]student, error) {
	rows, err := tx.Query(ctx, sql)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[student])
}

func seed(ctx context.Context, tx pgx.Tx, campus []student) error {
	_, err := tx.Exec(ctx, `CREATE TEMP TABLE roster (
 student_id text PRIMARY KEY, email text UNIQUE, first_name text, last_name text,
 department text, graduation_year int, cgpa float8, cgpa_scale float8, active_backlog_count int,
 admitted int GENERATED ALWAYS AS (substring(student_id,3,4)::int) STORED
 ) ON COMMIT DROP`)
	if err != nil {
		return err
	}
	columns := strings.Fields("student_id email first_name last_name department graduation_year cgpa cgpa_scale active_backlog_count")
	_, err = tx.CopyFrom(ctx, pgx.Identifier{"roster"}, columns, pgx.CopyFromSlice(len(campus), func(i int) ([]any, error) {
		s := campus[i]
		return []any{s.ID, s.Email, s.First, s.Last, s.Department, s.Graduation, s.Grade, s.Scale, s.Backlogs}, nil
	}))
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, rebuildSQL)
	return err
}

func validate(campus, rows []student) error {
	if len(rows) != 5000 {
		return fmt.Errorf("expected 5000 current students, got %d", len(rows))
	}
	ids := make(map[string]student)
	emails := make(map[string]bool)
	for i, s := range rows {
		if !s.valid() {
			return fmt.Errorf("invalid student at row %d", i+1)
		}
		email := strings.ToLower(s.Email)
		if _, exists := ids[s.ID]; exists || emails[email] {
			return fmt.Errorf("duplicate identity at row %d", i+1)
		}
		ids[s.ID] = s
		emails[email] = true
	}
	for i, s := range campus {
		if !reflect.DeepEqual(ids[s.ID], s) {
			return fmt.Errorf("Campus SIS mismatch at source row %d", i+1)
		}
	}
	return nil
}

func (s student) valid() bool {
	if s.ID == "" || len(s.ID) > 128 || strings.TrimSpace(s.ID) != s.ID || strings.ContainsAny(s.ID, "\r\n\t") {
		return false
	}
	email := strings.ToLower(s.Email)
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email || !strings.HasSuffix(email, "@campus.example.test") || len(email) > 254 {
		return false
	}
	if strings.TrimSpace(s.First) == "" || strings.TrimSpace(s.Last) == "" || s.Backlogs < 0 {
		return false
	}
	if s.Department != nil && (strings.TrimSpace(*s.Department) == "" || len(*s.Department) > 128) {
		return false
	}
	if s.Graduation != nil && (*s.Graduation < 1000 || *s.Graduation > 9999) {
		return false
	}
	if s.Grade == nil || s.Scale == nil {
		return s.Grade == nil && s.Scale == nil
	}
	return *s.Scale == 10 && *s.Grade >= 0 && *s.Grade <= 10
}
