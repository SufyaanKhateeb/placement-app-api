package jobs

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SufyaanKhateeb/college-placement-app-api/service/access"
	"github.com/SufyaanKhateeb/college-placement-app-api/types"
	"github.com/jackc/pgx/v5"
)

const pageSize = 50

var sourceDomainPattern = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]([a-z0-9-]{0,61}[a-z0-9])?$`)

func validSourceDomain(domain string) bool {
	return len(domain) <= 253 && sourceDomainPattern.MatchString(domain)
}

var (
	errInvalidAudience = errors.New("choose a valid audience and check each filter, operator and value")
	errIncompleteDraft = errors.New("post text is required, and job opportunities also need a company and job title")
	errConflict        = errors.New("the job has changed or is already published")
)

type draft struct {
	Attachments      []attachment `json:"attachments,omitempty"`
	AcademicSource   string       `json:"academicSource,omitempty"`
	MinimumCGPA      *float64     `json:"minimumCgpa,omitempty"`
	GradingScale     *float64     `json:"gradingScale,omitempty"`
	NoActiveBacklogs bool         `json:"noActiveBacklogs,omitempty"`
	Kind             string       `json:"kind"`
	Location         string       `json:"location"`
	Company          string       `json:"company"`
	SourceDomain     string       `json:"sourceDomain,omitempty"`
	Title            string       `json:"title"`
	Description      string       `json:"description"`
	Requirements     string       `json:"requirements"`
	Deadline         *time.Time   `json:"deadline,omitempty"`
	Contact          string       `json:"contact"`
	applicationDetails
}

func (d *draft) normalize(sources []string) error {
	switch d.Kind {
	case "", "job":
		d.Kind = "job"
	case "post":
		d.EmployerURL = ""
		d.Company, d.Title, d.Requirements, d.Contact, d.ApplicationInstructions = "", "", "", "", ""
		d.SourceDomain = ""
		d.ApplicationFormID, d.ApplicationFormVersion = 0, 0
		d.Deadline = nil
		d.MinimumCGPA, d.GradingScale, d.NoActiveBacklogs = nil, nil, false
	default:
		return errors.New("choose a blank post or job opportunity")
	}
	if (d.MinimumCGPA == nil) != (d.GradingScale == nil) || (d.MinimumCGPA != nil && (*d.GradingScale <= 0 || *d.MinimumCGPA < 0 || *d.MinimumCGPA > *d.GradingScale)) {
		return errors.New("enter a minimum CGPA between zero and the grading scale maximum")
	}
	if d.MinimumCGPA == nil && !d.NoActiveBacklogs {
		d.AcademicSource = ""
	} else if !slices.Contains(sources, d.AcademicSource) {
		return errors.New("choose a configured student sync source")
	}
	d.SourceDomain = strings.ToLower(strings.TrimSpace(d.SourceDomain))
	if d.SourceDomain != "" && !validSourceDomain(d.SourceDomain) {
		return errors.New("enter a company email domain such as example.com")
	}
	for _, field := range []struct {
		value *string
		name  string
		limit int
	}{
		{&d.Company, "company", 160}, {&d.Title, "title", 160}, {&d.Description, "description", 10000},
		{&d.Requirements, "requirements", 5000}, {&d.Contact, "contact", 320},
		{&d.Location, "location", 160},
	} {
		*field.value = strings.TrimSpace(*field.value)
		if utf8.RuneCountInString(*field.value) > field.limit || strings.ContainsRune(*field.value, 0) {
			return fmt.Errorf("%s exceeds its character limit or contains an invalid character", field.name)
		}
	}
	return d.applicationDetails.normalize()
}

type opportunity struct {
	ID int64 `json:"id"`
	draft
	PublishedAt *time.Time `json:"publishedAt,omitempty"`
}

type actor struct {
	AccountType string `json:"accountType"`
	AccountID   int    `json:"accountId"`
}

type audience struct {
	SavedIDs      []int64 `json:"savedIds,omitempty"`
	VerifiedUsers bool    `json:"verifiedUsers"`
	RoleIDs       []int64 `json:"roleIds"`
}

func (a *audience) normalize() error {
	slices.Sort(a.SavedIDs)
	a.SavedIDs = slices.Compact(a.SavedIDs)
	if len(a.SavedIDs) > 20 || len(a.SavedIDs) > 0 && a.SavedIDs[0] <= 0 || len(a.RoleIDs) > 100 {
		return errInvalidAudience
	}
	if a.RoleIDs == nil {
		a.RoleIDs = []int64{}
	}
	slices.Sort(a.RoleIDs)
	a.RoleIDs = slices.Compact(a.RoleIDs)
	if (len(a.RoleIDs) == 0 && len(a.SavedIDs) == 0 && !a.VerifiedUsers) || (len(a.RoleIDs) > 0 && a.RoleIDs[0] <= 0) {
		return errInvalidAudience
	}
	return nil
}

type adminOpportunity struct {
	Snapshot []savedAudience `json:"savedSnapshot,omitempty"`
	opportunity
	ApplicationRevision int       `json:"applicationRevision"`
	Revision            int       `json:"revision"`
	CreatedAt           time.Time `json:"createdAt"`
	PublishedBy         *actor    `json:"publishedBy,omitempty"`
	Audience            *audience `json:"audience,omitempty"`
	RecipientCount      int64     `json:"recipientCount"`
}

type page[T any] struct {
	Items      []T   `json:"items"`
	NextBefore int64 `json:"nextBefore,omitempty"`
}

const visibleColumns = `j.id, j.company, j.title, j.description, j.requirements, j.deadline,
	j.contact, j.employer_url, j.application_instructions, COALESCE(j.application_form_id,0), COALESCE(j.application_form_version,0),
	j.published_at, j.post_kind, j.location, j.source_domain, j.academic_source, j.minimum_cgpa, j.grading_scale, j.no_active_backlogs,
    (SELECT COALESCE(jsonb_agg(pm.metadata ORDER BY pm.position),'[]'::jsonb) FROM post_media pm
     WHERE pm.organization_id=j.organization_id AND pm.job_id=j.id)`
const adminColumns = visibleColumns + `, j.revision, j.created_at, j.publisher_type, j.publisher_id,
	j.verified_audience, j.audience_role_ids, j.recipient_count, j.application_revision, j.saved_snapshot`

type deliveredOpportunity struct {
	EligibilityReason string `json:"eligibilityReason,omitempty"`
	opportunity
	AcceptsApplications bool       `json:"acceptsApplications"`
	AppliedAt           *time.Time `json:"appliedAt,omitempty"`
	FormSelfReported    bool       `json:"formSelfReported,omitempty"`
}

func scanDelivered(row pgx.Row) (deliveredOpportunity, error) {
	var j deliveredOpportunity
	err := row.Scan(append(j.destinations(), &j.AcceptsApplications, &j.AppliedAt, &j.FormSelfReported, &j.EligibilityReason)...)
	return j, err
}

func (j *opportunity) destinations() []any {
	return []any{&j.ID, &j.Company, &j.Title, &j.Description, &j.Requirements,
		&j.Deadline, &j.Contact, &j.EmployerURL, &j.ApplicationInstructions, &j.ApplicationFormID, &j.ApplicationFormVersion,
		&j.PublishedAt, &j.Kind, &j.Location, &j.SourceDomain, &j.AcademicSource, &j.MinimumCGPA, &j.GradingScale, &j.NoActiveBacklogs, &j.Attachments}
}

func scanAdmin(row pgx.Row) (adminOpportunity, error) {
	var j adminOpportunity
	var publisherType *string
	var publisherID *int
	var target audience
	err := row.Scan(append(j.destinations(), &j.Revision, &j.CreatedAt, &publisherType, &publisherID,
		&target.VerifiedUsers, &target.RoleIDs, &j.RecipientCount, &j.ApplicationRevision, &j.Snapshot)...)
	if err == nil && j.PublishedAt != nil {
		j.PublishedBy = &actor{AccountType: *publisherType, AccountID: *publisherID}
		for _, s := range j.Snapshot {
			target.SavedIDs = append(target.SavedIDs, s.ID)
		}
		j.Audience = &target
	}
	return j, err
}

func createDraft(ctx context.Context, tx pgx.Tx, input draft, creator types.TokenInput) (adminOpportunity, error) {
	if err := input.validateForm(ctx, tx); err != nil {
		return adminOpportunity{}, err
	}
	return scanAdmin(tx.QueryRow(ctx, `
		INSERT INTO job_opportunities AS j (company, title, description, requirements, deadline, contact,
		    application_instructions, application_form_id, application_form_version, post_kind, location, source_domain, academic_source, minimum_cgpa, grading_scale, no_active_backlogs, creator_type, creator_id, employer_url)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NULLIF($8::bigint,0), NULLIF($9::integer,0), $10, $11, $12, $13, $14, $15, $16, $17, $18, $19) RETURNING `+adminColumns,
		input.Company, input.Title, input.Description, input.Requirements, input.Deadline, input.Contact,
		input.ApplicationInstructions, input.ApplicationFormID, input.ApplicationFormVersion, input.Kind, input.Location, input.SourceDomain, input.AcademicSource, input.MinimumCGPA, input.GradingScale, input.NoActiveBacklogs, creator.Type, creator.Id, input.EmployerURL))
}

func updateDraft(ctx context.Context, tx pgx.Tx, id int64, revision int, input draft) (adminOpportunity, error) {
	current, err := lockOpportunity(ctx, tx, id)
	if err != nil {
		return current, err
	}
	if current.PublishedAt != nil || current.Revision != revision {
		return current, errConflict
	}
	if err := input.validateForm(ctx, tx); err != nil {
		return current, err
	}
	return scanAdmin(tx.QueryRow(ctx, `
		UPDATE job_opportunities AS j
		SET company=$2, title=$3, description=$4, requirements=$5, deadline=$6, contact=$7,
		    application_instructions=$8, application_form_id=NULLIF($9::bigint,0),
		    application_form_version=NULLIF($10::integer,0), post_kind=$11, location=$12, source_domain=$13, academic_source=$14, minimum_cgpa=$15, grading_scale=$16, no_active_backlogs=$17, employer_url=$18, revision=revision+1
		WHERE id=$1 RETURNING `+adminColumns,
		id, input.Company, input.Title, input.Description, input.Requirements, input.Deadline, input.Contact,
		input.ApplicationInstructions, input.ApplicationFormID, input.ApplicationFormVersion, input.Kind, input.Location, input.SourceDomain, input.AcademicSource, input.MinimumCGPA, input.GradingScale, input.NoActiveBacklogs, input.EmployerURL))
}

func lockOpportunity(ctx context.Context, tx pgx.Tx, id int64) (adminOpportunity, error) {
	return scanAdmin(tx.QueryRow(ctx, "SELECT "+adminColumns+" FROM job_opportunities j WHERE j.id=$1 AND j.deleted_at IS NULL FOR UPDATE", id))
}

const placementVerifiedSQL = `(u.verified OR EXISTS (
	SELECT 1 FROM form_verifications v
	JOIN form_submissions sub ON sub.id=v.submission_id WHERE sub.user_id=u.id
))`

const recipientIDsSQL = `
	SELECT u.id AS user_id FROM workspace_users u
	WHERE ` + placementVerifiedSQL + ` AND ($1 OR u.id IN (
		SELECT account_id FROM access_assignments WHERE account_type='user' AND role_id=ANY($2::bigint[])
		UNION ALL
		SELECT user_id FROM (` + access.UserApprovalRoleGrantsSQL + `) grants WHERE role_id=ANY($2::bigint[])
	))
`

func publish(ctx context.Context, tx pgx.Tx, id int64, revision int, target audience, publisher types.TokenInput) (adminOpportunity, error) {
	current, err := lockOpportunity(ctx, tx, id)
	if err != nil {
		return current, err
	}
	if current.Revision != revision {
		return current, errConflict
	}
	if current.PublishedAt != nil {
		if current.Audience.VerifiedUsers == target.VerifiedUsers && slices.Equal(current.Audience.RoleIDs, target.RoleIDs) && slices.Equal(current.Audience.SavedIDs, target.SavedIDs) {
			return current, nil
		}
		return current, errConflict
	}
	if current.Description == "" || (current.Kind == "job" && (current.Company == "" || current.Title == "")) {
		return current, errIncompleteDraft
	}
	var roleCount int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM access_roles WHERE id=ANY($1::bigint[])", target.RoleIDs).Scan(&roleCount); err != nil {
		return current, err
	}
	if roleCount != len(target.RoleIDs) {
		return current, errInvalidAudience
	}

	// Snapshot the same deduplicated audience used by the estimate.
	sql, args, snapshot, err := target.recipients(ctx, tx, id, current.Kind == "job")
	if err != nil {
		return current, err
	}
	var deliveries int64
	err = tx.QueryRow(ctx, `
		WITH delivered AS (
			INSERT INTO job_deliveries (user_id, job_id)
			SELECT recipients.user_id, $3 FROM (`+sql+`) recipients
			ON CONFLICT (user_id, job_id) DO NOTHING RETURNING user_id, job_id
		), notified AS (
			INSERT INTO notifications (recipient_type, recipient_id, kind, target_id, revision)
			SELECT 'user', user_id, 'job_delivered', job_id, 1 FROM delivered WHERE $4
			  AND EXISTS (SELECT 1 FROM organization_memberships m
			    WHERE m.account_type='user' AND m.account_id=delivered.user_id
			      AND m.organization_id=active_organization_id() AND m.revoked_at IS NULL AND m.opportunity_alerts)
			ON CONFLICT DO NOTHING
		)
		SELECT count(*) FROM delivered
	`, args...).Scan(&deliveries)
	if err != nil {
		return current, err
	}
	current, err = scanAdmin(tx.QueryRow(ctx, `
		UPDATE job_opportunities AS j
		SET published_at=clock_timestamp(), publisher_type=$2, publisher_id=$3,
		    verified_audience=$4, audience_role_ids=$5, recipient_count=$6, saved_snapshot=$7
		WHERE id=$1 RETURNING `+adminColumns,
		id, publisher.Type, publisher.Id, target.VerifiedUsers, target.RoleIDs, deliveries, snapshot))
	if err != nil {
		return current, err
	}
	err = access.Audit(ctx, tx, publisher, "job.published", map[string]any{
		"jobId": id, "audience": target, "savedSnapshot": snapshot, "recipientCount": current.RecipientCount,
	})
	return current, err
}
