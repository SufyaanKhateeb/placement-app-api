package jobs

import (
	"context"
	"github.com/SufyaanKhateeb/college-placement-app-api/utils"
	"github.com/jackc/pgx/v5"
	"net/http"
	"strconv"
	"time"
)

type reportChoice struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}
type reportRow struct {
	Label string `json:"label"`
	Value *int64 `json:"value"`
	Base  *int64 `json:"base"`
	Unit  string `json:"unit"`
}
type report struct {
	reportChoice
	Updated  time.Time   `json:"updated"`
	Coverage string      `json:"coverage"`
	Metrics  []reportRow `json:"metrics"`
	Groups   []reportRow `json:"groups"`
}

func (h handler) reportOptions(w http.ResponseWriter, r *http.Request) {
	rows, err := h.db.Query(r.Context(), `SELECT id,name,'cohort' FROM current_placement_groups UNION ALL
 SELECT id,company||' · '||title,CASE WHEN employer_url='' THEN 'internal' ELSE 'external' END FROM job_opportunities j WHERE `+publishedOpportunitySQL+` ORDER BY 3,2,1`)
	if err != nil {
		respond(w, 200, nil, err)
		return
	}
	options, err := pgx.CollectRows(rows, pgx.RowToStructByPos[reportChoice])
	respond(w, 200, options, err)
}
func (h handler) dashboard(w http.ResponseWriter, r *http.Request) {
	out, err := h.snapshot(r.Context(), r.PathValue("kind"), r.PathValue("id"))
	if err != nil {
		respond(w, 200, nil, err)
		return
	}
	utils.WriteJson(w, 200, out)
}
func (h handler) snapshot(ctx context.Context, kind, raw string) (report, error) {
	id, err := strconv.ParseInt(raw, 10, 64)
	out := report{reportChoice: reportChoice{ID: id, Kind: kind}, Metrics: []reportRow{}, Groups: []reportRow{}}
	if err != nil || id < 1 {
		return out, pgx.ErrNoRows
	}
	err = pgx.BeginFunc(ctx, h.db, func(tx pgx.Tx) error {
		// workspace setup has already issued a query. Use a single statement per report
		// so all measures and breakdowns have the same MVCC snapshot.
		if kind == "cohort" {
			return out.cohort(ctx, tx)
		}
		if kind != "internal" && kind != "external" {
			return pgx.ErrNoRows
		}
		return out.opening(ctx, tx)
	})
	return out, err
}
func measure(label string, n, total int64, unit string) reportRow {
	if total < 5 {
		return reportRow{Label: label, Unit: "suppressed"}
	}
	return reportRow{label, &n, &total, unit}
}
func (o *report) cohort(ctx context.Context, tx pgx.Tx) error {
	rows, err := tx.Query(ctx, `SELECT c.name,statement_timestamp(),p.department,p.graduation_year,
 p.placed,p.unplaced,p.unknown,p.excluded,p.offers,p.offered_students,p.acceptances FROM current_placement_groups c
 JOIN placement_summary p ON c.id=p.cohort_id WHERE c.id=$1 ORDER BY p.graduation_year,p.department`, o.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var placed, unplaced, unknown, excluded, offers, students, accepted int64
	small := false
	for rows.Next() {
		var dep string
		var year *int
		var p, u, x, e, f, s, a int64
		if err := rows.Scan(&o.Name, &o.Updated, &dep, &year, &p, &u, &x, &e, &f, &s, &a); err != nil {
			return err
		}
		placed += p
		unplaced += u
		unknown += x
		excluded += e
		offers += f
		students += s
		accepted += a
		if year != nil {
			dep += " · " + strconv.Itoa(*year)
		} else {
			dep += " · Year unknown"
		}
		small = small || p+u+x < 5
		o.Groups = append(o.Groups, measure(dep, p, p+u+x, "students"))
	}
	if rows.Err() != nil {
		return rows.Err()
	}
	if o.Updated.IsZero() {
		return pgx.ErrNoRows
	}
	total := placed + unplaced + unknown
	o.Coverage = "Current graduation year · Verified acceptances only. Excluded students are outside the placement rate."
	if small {
		o.Groups = []reportRow{{Label: "Department breakdown", Unit: "suppressed"}}
	}
	for _, v := range []struct {
		name string
		n    int64
	}{{"Placed", placed}, {"Verified unplaced", unplaced}, {"Unknown", unknown}, {"Known outcomes", placed + unplaced}, {"Students with offers", students}} {
		o.Metrics = append(o.Metrics, measure(v.name, v.n, total, "students"))
	}
	o.Metrics = append(o.Metrics, measure("Excluded", excluded, total+excluded, "students"), measure("Offers", offers, total, "offers"), measure("Acceptances", accepted, total, "offers"))
	return nil
}

const openingReport = `
WITH events AS (
 SELECT e.*,c.user_id FROM activity_events e JOIN activity_choices c USING(organization_id,actor)
 JOIN activity_policy p USING(organization_id)
 WHERE e.job_id=$1 AND NOT c.opted_out AND received_at>=now()-make_interval(days=>p.retention_days)
), intervals AS (
 SELECT actor,range_agg(tstzrange(occurred_at-duration_ms*interval '1 millisecond',occurred_at,'[)')) spans
 FROM events WHERE event='active_view' GROUP BY actor
), facts AS (
 SELECT d.user_id,CASE WHEN j.employer_url='' THEN a.applied_at ELSE x.recorded_at END happened,
 a.id IS NOT NULL AND NOT a.form_self_reported AS internal,coalesce(a.updates,0) updates,
 x.submitted AND x.verified AS confirmed,x.submitted AND NOT x.verified AS reported,
 coalesce(a.form_self_reported,false) AS legacy,x.submitted IS NULL AS missing,
 coalesce(c.opted_out,false) AS opted_out
 FROM job_deliveries d JOIN job_opportunities j ON j.id=d.job_id
 LEFT JOIN internal_receipts a USING(job_id,user_id)
 LEFT JOIN external_claims x USING(job_id,user_id)
 LEFT JOIN activity_choices c USING(user_id)
 WHERE d.job_id=$1
), days AS (
 SELECT (happened AT TIME ZONE 'UTC')::date AS report_day,count(*) AS verified_count FROM facts
 WHERE internal OR confirmed GROUP BY 1
)
SELECT j.company||' · '||j.title,statement_timestamp(),p.approved_at,p.disabled_at,p.retention_days,
 (SELECT count(*) FROM facts),(SELECT count(*) FROM facts WHERE opted_out),
 (SELECT count(*) FROM facts WHERE internal),(SELECT coalesce(sum(updates),0)::bigint FROM facts),
 (SELECT count(*) FROM facts WHERE confirmed),(SELECT count(*) FROM facts WHERE reported OR legacy),
 (SELECT count(*) FROM facts WHERE missing),(SELECT count(*) FROM events WHERE event='external_redirect'),
 (SELECT coalesce(sum(extract(epoch FROM upper(t)-lower(t))),0)::bigint FROM intervals CROSS JOIN LATERAL unnest(spans) t),
 ARRAY(SELECT count(DISTINCT actor) FROM events RIGHT JOIN
 unnest(ARRAY['post_impression','post_opened','post_saved','attachment_opened','apply_clicked','application_started','external_redirect']) WITH ORDINALITY AS k(kind,i)
 ON event=k.kind GROUP BY i ORDER BY i),
 ARRAY(SELECT report_day::text FROM days ORDER BY report_day),ARRAY(SELECT verified_count FROM days ORDER BY report_day)
 FROM job_opportunities j LEFT JOIN activity_policy p USING(organization_id)
 WHERE j.id=$1 AND (j.employer_url='')=$2 AND ` + publishedOpportunitySQL

func (o *report) opening(ctx context.Context, tx pgx.Tx) error {
	var start, stop *time.Time
	var days *int
	var total, opted, internal, updates, verified, self, missing, hops, seconds int64
	var stats, counts []int64
	var dates []string
	err := tx.QueryRow(ctx, openingReport, o.ID, o.Kind == "internal").Scan(&o.Name, &o.Updated, &start, &stop, &days, &total, &opted, &internal, &updates, &verified, &self, &missing, &hops, &seconds, &stats, &dates, &counts)
	if err != nil {
		return err
	}
	o.Coverage = "Optional measurement unavailable. Receipts remain available."
	add := func(label string, n int64, unit string) {
		o.Metrics = append(o.Metrics, measure(label, n, total, unit))
	}
	if o.Kind == "internal" {
		add("Verified applications", internal, "students")
		add("Receipt updates", updates, "updates")
		add("Earlier self-reports", self, "students")
	} else {
		add("Employer confirmed", verified, "students")
		add("Self-reported only", self, "students")
		add("No report", missing, "students")
	}
	if start != nil && days != nil && stop == nil {
		o.Coverage = "Partial · Tracking approved " + start.UTC().Format(time.DateOnly) + ". Last " + strconv.Itoa(*days) + " days at most. Active time merges overlapping tabs."
		add("Not opted out", total-opted, "students")
		for i, name := range []string{"Feed impressions", "Detail opens", "Saved at least once", "Attachments opened", "Apply clicks", "Forms started", "Referred students"} {
			if i == 5 && o.Kind == "external" || i == 6 && o.Kind == "internal" {
				continue
			}
			add(name, stats[i], "students")
		}
		if o.Kind == "external" {
			add("Referral attempts", hops, "visits")
		}
		add("Active time", seconds, "seconds")
	}
	for i, label := range dates {
		if counts[i] < 5 {
			o.Groups = []reportRow{{Label: "Daily breakdown", Unit: "suppressed"}}
			break
		}
		o.Groups = append(o.Groups, measure(label, counts[i], total, "students"))
	}
	return nil
}
