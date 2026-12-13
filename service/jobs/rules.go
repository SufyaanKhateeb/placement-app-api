package jobs

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type queryer interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

type rule struct {
	Join  string `json:"join,omitempty"`
	Rules []rule `json:"rules,omitempty"`
	Field string `json:"field,omitempty"`
	Op    string `json:"op,omitempty"`
	Value string `json:"value,omitempty"`
	Other string `json:"other,omitempty"`
}

type filterField struct {
	Kind  string `json:"kind"`
	Scale string `json:"scale"`
	sql   string
}

type catalog map[string]filterField

func fields(ctx context.Context, db queryer) (catalog, error) {
	f := catalog{
		"userId":             {"number", "id", "u.id"},
		"firstName":          {"string", "text", "NULLIF(btrim(u.firstname),'')"},
		"lastName":           {"string", "text", "NULLIF(btrim(u.lastname),'')"},
		"email":              {"string", "text", "u.email"},
		"verified":           {"boolean", "boolean", placementVerifiedSQL},
		"createdAt":          {"date", "date", "u.createdat::date"},
		"source":             {"string", "text", "s.source"},
		"studentId":          {"string", "text", "s.student_id"},
		"cgpa":               {"number", "grade", "s.cgpa"},
		"cgpaScale":          {"number", "grade", "s.cgpa_scale"},
		"activeBacklogCount": {"number", "count", "s.active_backlog_count"},
		"lastSeenAt":         {"date", "date", "(s.last_seen_at AT TIME ZONE 'UTC')::date"},
		"department":         {"string", "text", "s.attributes->>'department'"},
		"currentYear":        {"number", "calendar", "(s.attributes->>'currentYear')::int"},
		"graduationYear":     {"number", "calendar", "(s.attributes->>'graduationYear')::int"},
		"yearOfStudy":        {"number", "study", "(s.attributes->>'yearOfStudy')::int"},
		"programYears":       {"number", "study", "(s.attributes->>'programYears')::int"},
		"finalYear": {"boolean", "boolean", `COALESCE(s.attributes->>'currentYear'=s.attributes->>'graduationYear',
 s.attributes->>'yearOfStudy'=s.attributes->>'programYears')`},
	}
	rows, err := db.Query(ctx, "SELECT name,kind FROM audience_fields")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name, kind string
		if err := rows.Scan(&name, &kind); err != nil {
			return nil, err
		}
		f[name] = filterField{kind, kind, ""}
	}
	return f, rows.Err()
}

// SQL identifiers and operators come only from the catalog. User values and custom keys are parameters.
type predicate struct {
	fields catalog
	args   []any
	nodes  int
}

func (p *predicate) bind(v any) string {
	p.args = append(p.args, v)
	return fmt.Sprintf("$%d", len(p.args))
}

var casts = map[string]string{"number": "double precision", "string": "text", "boolean": "boolean", "date": "date"}

func (p *predicate) column(name string) string {
	f := p.fields[name]
	if f.sql != "" {
		return "(" + f.sql + ")"
	}
	key := p.bind(strings.SplitN(name, ".", 3)[2]) + "::text"
	return "(CASE WHEN jsonb_typeof(s.attributes->'custom'->" + key + ")=" + p.bind(f.Kind) + "::text THEN (s.attributes->'custom'->>" + key + ")::" + casts[f.Kind] + " END)"
}

func (p *predicate) compile(r rule, depth int) (string, error) {
	p.nodes++
	if depth > 5 || p.nodes > 64 {
		return "", errInvalidAudience
	}
	if r.Join != "" {
		if (r.Join != "and" && r.Join != "or") || len(r.Rules) == 0 || r.Field != "" || r.Op != "" || r.Value != "" || r.Other != "" {
			return "", errInvalidAudience
		}
		var parts []string
		for _, child := range r.Rules {
			part, err := p.compile(child, depth+1)
			if err != nil {
				return "", err
			}
			parts = append(parts, part)
		}
		return "(" + strings.Join(parts, " "+r.Join+" ") + ")", nil
	}
	f, ok := p.fields[r.Field]
	if !ok || r.Rules != nil {
		return "", errInvalidAudience
	}
	left := p.column(r.Field)
	if r.Op == "missing" || r.Op == "present" {
		if r.Other != "" || r.Value != "" {
			return "", errInvalidAudience
		}
		if r.Op == "missing" {
			return left + " IS NULL", nil
		}
		return left + " IS NOT NULL", nil
	}
	op := map[string]string{"eq": "=", "ne": "<>", "gt": ">", "lt": "<", "gte": ">=", "lte": "<=", "contains": "contains"}[r.Op]
	if op == "" || (op == "contains" && f.Kind != "string") || (op != "contains" && op != "=" && op != "<>" && f.Kind != "number" && f.Kind != "date") {
		return "", errInvalidAudience
	}
	var right string
	if r.Other != "" {
		if r.Value != "" || p.fields[r.Other].Scale != f.Scale || r.Other == r.Field {
			return "", errInvalidAudience
		}
		right = p.column(r.Other)
	} else {
		v := strings.TrimSpace(r.Value)
		if v == "" || len(v) > 256 || strings.ContainsRune(v, 0) {
			return "", errInvalidAudience
		}
		switch f.Kind {
		case "number":
			n, err := strconv.ParseFloat(v, 64)
			if err != nil || math.IsInf(n, 0) || math.IsNaN(n) {
				return "", errInvalidAudience
			}
			right = p.bind(n) + "::double precision"
		case "boolean":
			if v != "true" && v != "false" {
				return "", errInvalidAudience
			}
			right = p.bind(v == "true") + "::boolean"
		case "date":
			d, err := time.Parse("2006-01-02", v)
			if err != nil || d.Year() == 0 {
				return "", errInvalidAudience
			}
			right = p.bind(d) + "::date"
		default:
			right = p.bind(v) + "::text"
		}
	}
	if f.Kind == "string" {
		left, right = "lower("+left+")", "lower("+right+")"
		if op == "contains" {
			return "strpos(" + left + "," + right + ")>0", nil
		}
	}
	return left + op + right, nil
}
