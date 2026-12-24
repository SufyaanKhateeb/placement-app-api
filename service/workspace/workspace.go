// Package workspace scopes business queries to the selected organization.
// The header selects a workspace. access.Store.Resolve verifies membership.
package workspace

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/SufyaanKhateeb/college-placement-app-api/utils"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type organizationKey struct{}

const Legacy int64 = 1
const Header = "X-Organization-ID"

func ID(ctx context.Context) int64 {
	if id, ok := ctx.Value(organizationKey{}).(int64); ok {
		return id
	}
	return Legacy
}

// Scope is also used by background jobs after resolving their configured owner.
func Scope(ctx context.Context, id int64) context.Context {
	return context.WithValue(ctx, organizationKey{}, id)
}

func Select(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Vary", Header)
		w.Header().Set("Cache-Control", "private, no-store")
		values := r.Header.Values(Header)
		if len(values) == 0 {
			next.ServeHTTP(w, r)
			return
		}
		id, err := strconv.ParseInt(values[0], 10, 64)
		if err != nil || id < 1 || len(values) != 1 || strconv.FormatInt(id, 10) != values[0] {
			utils.WriteJsonError(w, http.StatusBadRequest, errors.New("invalid workspace"))
			return
		}
		if id != Legacy {
			// Deployment-level connectors and old invitation flows belong to the
			// original college. New organizations use membership invitations.
			for _, prefix := range []string{"/api/v1/internal/", "/api/v1/admin/student-sync", "/api/v1/auth/admin-invitation", "/api/v1/admin/access/invitations"} {
				if strings.HasPrefix(r.URL.Path, prefix) {
					utils.WriteJsonError(w, http.StatusForbidden, errors.New("service unavailable in this workspace"))
					return
				}
			}
		}
		next.ServeHTTP(w, r.WithContext(Scope(r.Context(), id)))
	})
}

type Database interface {
	Begin(context.Context) (pgx.Tx, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}
type pool struct{ db *pgxpool.Pool }

func Pool(db *pgxpool.Pool) Database { return pool{db} }

// SET LOCAL is transaction-bound, including when using a transaction pooler.
// A bypass-capable runtime role must never serve a shared database.
func (p pool) Begin(ctx context.Context) (pgx.Tx, error) {
	tx, err := p.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	var allowed bool
	err = tx.QueryRow(ctx, `SELECT set_config('placement.organization_id',$1,true)=$1 AND
 (NOT (rolsuper OR rolbypassrls) OR ($1='1' AND NOT EXISTS(SELECT 1 FROM organizations WHERE id<>1)))
 FROM pg_roles WHERE rolname=current_user`, strconv.FormatInt(ID(ctx), 10)).Scan(&allowed)
	if err != nil || !allowed {
		_ = tx.Rollback(context.Background())
		if err != nil {
			return nil, err
		}
		return nil, errors.New("workspace database role cannot enforce row policies")
	}
	return tx, nil
}

func (p pool) Exec(ctx context.Context, q string, args ...any) (tag pgconn.CommandTag, err error) {
	err = pgx.BeginFunc(ctx, p, func(tx pgx.Tx) error {
		var e error
		tag, e = tx.Exec(ctx, q, args...)
		return e
	})
	return
}

type scan func(...any) error

func (s scan) Scan(dst ...any) error { return s(dst...) }
func (p pool) QueryRow(ctx context.Context, q string, args ...any) pgx.Row {
	return scan(func(dst ...any) error {
		return pgx.BeginFunc(ctx, p, func(tx pgx.Tx) error { return tx.QueryRow(ctx, q, args...).Scan(dst...) })
	})
}

// Query is for read-only row sets. Writes use Exec, QueryRow or an explicit transaction.
func (p pool) Query(ctx context.Context, q string, args ...any) (pgx.Rows, error) {
	tx, err := p.Begin(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, q, args...)
	if err != nil {
		_ = tx.Rollback(context.Background())
		return nil, err
	}
	return &readRows{Rows: rows, tx: tx}, nil
}

type readRows struct {
	pgx.Rows
	tx pgx.Tx
}

func (r *readRows) Close() {
	r.Rows.Close()
	if r.tx != nil {
		_ = r.tx.Rollback(context.Background())
		r.tx = nil
	}
}
func (r *readRows) Next() bool {
	ok := r.Rows.Next()
	if !ok {
		r.Close()
	}
	return ok
}
