package jobs

import (
	"context"
	"errors"
	"math"

	"github.com/SufyaanKhateeb/college-placement-app-api/service/workspace"
)

type dashboardResult struct {
	Columns []string `json:"columns"`
	Rows    [][]any  `json:"rows"`
}

type dashboardSource struct {
	query          string
	textColumns    []string
	numericColumns []string
}

var dashboardSources = map[string]dashboardSource{
	"analytics.placement_summary": {
		query:       dashboardPlacementSource,
		textColumns: []string{"cohort", "department"},
		numericColumns: []string{
			"cohort_id", "graduation_year", "placed", "unplaced", "unknown",
			"excluded", "offers", "offered_students", "acceptances", "placement_rate",
		},
	},
	"analytics.openings": {
		query:       dashboardOpeningSource,
		textColumns: []string{"company", "title", "kind"},
		numericColumns: []string{
			"opening_id", "recipients", "verified_applications", "employer_confirmed", "self_reported",
		},
	},
}

var dashboardSchema = func() map[string][]string {
	schema := make(map[string][]string, len(dashboardSources))
	for name, source := range dashboardSources {
		schema[name] = append(append([]string{}, source.textColumns...), source.numericColumns...)
	}
	return schema
}()

// When any breakdown cell is small, expose only the same cohort-wide totals as
// the placement report. Returning the large cells alone would understate totals
// and allow deriving the hidden cell by comparing reports.
const dashboardPlacementSource = `
WITH summaries AS (
 SELECT p.cohort_id,c.name AS cohort,p.department,p.graduation_year,c.graduation_year AS cohort_year,
        p.placed,p.unplaced,p.unknown,p.excluded,p.offers,p.offered_students,p.acceptances,
        bool_and(p.placed+p.unplaced+p.unknown>=5) OVER (PARTITION BY p.cohort_id) AS show_breakdown
 FROM placement_summary p
 JOIN current_placement_groups c ON c.organization_id=p.organization_id AND c.id=p.cohort_id
 WHERE p.organization_id=active_organization_id() AND ($1::integer=0 OR c.graduation_year=$1)
), safe_groups AS (
 SELECT cohort_id,cohort,department,graduation_year,placed,unplaced,unknown,
        excluded,offers,offered_students,acceptances
 FROM summaries WHERE show_breakdown
 UNION ALL
 SELECT cohort_id,cohort,NULL,cohort_year,sum(placed),sum(unplaced),sum(unknown),
        sum(excluded),sum(offers),sum(offered_students),sum(acceptances)
 FROM summaries WHERE NOT show_breakdown
 GROUP BY cohort_id,cohort,cohort_year
 HAVING sum(placed+unplaced+unknown)>=5
)
SELECT safe_groups.*, 100.0*placed/NULLIF(placed+unplaced+unknown,0) AS placement_rate
FROM safe_groups`

const dashboardOpeningSource = `
SELECT j.id AS opening_id,j.company,j.title,
       CASE WHEN j.employer_url='' THEN 'internal' ELSE 'external' END AS kind,
       count(*) AS recipients,
       count(*) FILTER (WHERE j.employer_url='' AND a.id IS NOT NULL AND NOT a.form_self_reported) AS verified_applications,
       count(*) FILTER (WHERE j.employer_url<>'' AND x.submitted AND x.verified) AS employer_confirmed,
       count(*) FILTER (WHERE a.form_self_reported OR (x.submitted AND NOT x.verified)) AS self_reported
FROM job_opportunities j
JOIN job_deliveries d ON d.organization_id=j.organization_id AND d.job_id=j.id
LEFT JOIN internal_receipts a ON a.organization_id=d.organization_id AND a.job_id=d.job_id AND a.user_id=d.user_id
LEFT JOIN external_claims x ON x.organization_id=d.organization_id AND x.job_id=d.job_id AND x.user_id=d.user_id
WHERE j.organization_id=active_organization_id() AND ` + publishedOpportunitySQL + `
GROUP BY j.id,j.company,j.title,j.employer_url
HAVING count(*)>=5`

func validateDashboardQuery(sql string) error {
	_, err := compileDashboardQuery(sql, 0)
	return err
}

func runDashboardQuery(ctx context.Context, db workspace.Database, sql string, batch int) (dashboardResult, error) {
	query, err := compileDashboardQuery(sql, batch)
	if err != nil {
		return dashboardResult{}, err
	}
	rows, err := db.Query(ctx, query.sql, query.args...)
	if err != nil {
		return dashboardResult{}, err
	}
	defer rows.Close()
	result := dashboardResult{Columns: query.columns, Rows: [][]any{}}
	for rows.Next() {
		values, err := rows.Values()
		if err != nil {
			return dashboardResult{}, err
		}
		for i, value := range values {
			switch n := value.(type) {
			case nil, string:
			case float64:
				if math.IsInf(n, 0) || math.IsNaN(n) {
					values[i] = nil
				}
			default:
				return dashboardResult{}, errors.New("unsupported analytics result type")
			}
		}
		result.Rows = append(result.Rows, values)
	}
	return result, rows.Err()
}

func (s dashboardSource) columnType(name string) (string, bool) {
	for _, c := range s.textColumns {
		if c == name {
			return "text", true
		}
	}
	for _, c := range s.numericColumns {
		if c == name {
			return "numeric", true
		}
	}
	return "", false
}
