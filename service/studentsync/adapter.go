package studentsync

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	maxResponseBytes = 4 << 20
	maxRecords       = 10000
)

// Adapter supplies a versioned JSON snapshot. Each element is decoded separately
// so a malformed record does not prevent the rest of the snapshot from syncing.
type Adapter interface {
	Snapshot(context.Context) (Snapshot, error)
}

type Snapshot struct {
	Version int               `json:"version"`
	Records []json.RawMessage `json:"records"`
}

var errInvalidSnapshot = errors.New("invalid version 1 snapshot")

type httpAdapter struct {
	url   string
	token string
}

var adapterClient = &http.Client{
	Timeout:       10 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (a httpAdapter) Snapshot(ctx context.Context) (Snapshot, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.url, nil)
	if err != nil {
		return Snapshot{}, err
	}
	req.Header.Set("Accept", "application/json")
	if a.token != "" {
		req.Header.Set("Authorization", "Bearer "+a.token)
	}
	resp, err := adapterClient.Do(req)
	if err != nil {
		return Snapshot{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Snapshot{}, errors.New("connector returned an unsuccessful response")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return Snapshot{}, err
	}
	var snapshot Snapshot
	if len(body) > maxResponseBytes || json.Unmarshal(body, &snapshot) != nil {
		return Snapshot{}, errInvalidSnapshot
	}
	return snapshot, nil
}

var sourceID = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,63}$")

type source struct {
	ID       string
	Interval time.Duration
	Adapter  Adapter
}

type Settings struct {
	sources        []source
	schedulerToken string
}

// ReadSettings uses deployment configuration. Source URLs and tokens are never
// supplied by the admin UI or returned by the status endpoint.
func ReadSettings(raw, schedulerToken string) (Settings, error) {
	settings := Settings{schedulerToken: schedulerToken}
	if raw == "" {
		return settings, nil
	}
	var configured []struct {
		ID              string `json:"id"`
		URL             string `json:"url"`
		Token           string `json:"token"`
		IntervalMinutes int    `json:"intervalMinutes"`
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&configured); err != nil || configured == nil || len(configured) > 20 || decoder.Decode(new(any)) != io.EOF {
		return Settings{}, errors.New("STUDENT_SYNC_SOURCES must be a JSON array of up to 20 source definitions")
	}
	seen := make(map[string]bool)
	for _, item := range configured {
		if !sourceID.MatchString(item.ID) || seen[item.ID] {
			return Settings{}, errors.New("student sync source IDs must be unique lowercase slugs")
		}
		if !validAdapterURL(item.URL) {
			return Settings{}, errors.New("student sync source URL must use HTTPS (HTTP is allowed on loopback for local fixtures)")
		}
		if item.IntervalMinutes < 0 || item.IntervalMinutes > 525600 {
			return Settings{}, errors.New("student sync intervalMinutes must be between 0 and 525600")
		}
		if item.IntervalMinutes > 0 && len(schedulerToken) < 32 {
			return Settings{}, errors.New("scheduled student sync requires a STUDENT_SYNC_SCHEDULER_TOKEN of at least 32 characters")
		}
		seen[item.ID] = true
		settings.sources = append(settings.sources, source{
			ID: item.ID, Interval: time.Duration(item.IntervalMinutes) * time.Minute, Adapter: httpAdapter{url: item.URL, token: item.Token},
		})
	}
	return settings, nil
}

func validAdapterURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	return u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback())
}

type audienceAttributes struct {
	Department     string         `json:"department,omitempty"`
	CurrentYear    int            `json:"currentYear,omitempty"`
	GraduationYear int            `json:"graduationYear,omitempty"`
	YearOfStudy    int            `json:"yearOfStudy,omitempty"`
	ProgramYears   int            `json:"programYears,omitempty"`
	Custom         map[string]any `json:"custom,omitempty"`
}

var attributeName = regexp.MustCompile("^[a-zA-Z][a-zA-Z0-9_]{0,63}$")

type record struct {
	audienceAttributes
	StudentID string      `json:"studentId"`
	Email     *string     `json:"email"`
	CGPA      *gradePoint `json:"cgpa"`
	Backlogs  *int32      `json:"activeBacklogCount"`
}

type gradePoint struct {
	Value *float64 `json:"value"`
	Scale *float64 `json:"scale"`
}

func decodeRecord(raw json.RawMessage) (record, string) {
	var r record
	decodeErr := json.Unmarshal(raw, &r)
	if r.StudentID == "" || len(r.StudentID) > 128 || strings.TrimSpace(r.StudentID) != r.StudentID || strings.ContainsAny(r.StudentID, "\x00\r\n\t") {
		if decodeErr != nil {
			return record{}, "invalid_record"
		}
		return record{}, "invalid_student_id"
	}
	if decodeErr != nil {
		return r, "invalid_record"
	}
	if r.Email != nil {
		email := strings.ToLower(strings.TrimSpace(*r.Email))
		address, err := mail.ParseAddress(email)
		if err != nil || address.Address != email || len(email) > 254 {
			return r, "invalid_email"
		}
		r.Email = &email
	}
	if r.CGPA != nil {
		grade := r.CGPA
		if grade.Value == nil || grade.Scale == nil || *grade.Scale <= 0 || *grade.Value < 0 || *grade.Value > *grade.Scale {
			return r, "invalid_cgpa"
		}
	}
	if r.Backlogs != nil && *r.Backlogs < 0 {
		return r, "invalid_backlog_count"
	}
	r.Department = strings.TrimSpace(r.Department)
	if len(r.Department) > 128 || strings.ContainsRune(r.Department, 0) || len(r.Custom) > 50 ||
		r.CurrentYear != 0 && (r.CurrentYear < 1000 || r.CurrentYear > 9999) ||
		r.GraduationYear != 0 && (r.GraduationYear < 1000 || r.GraduationYear > 9999) ||
		r.YearOfStudy < 0 || r.YearOfStudy > 100 || r.ProgramYears < 0 || r.ProgramYears > 100 {
		return r, "invalid_attribute"
	}
	for key, v := range r.Custom {
		if !attributeName.MatchString(key) {
			return r, "invalid_attribute"
		}
		switch value := v.(type) {
		case bool, float64:
		case string:
			if len(value) > 256 || strings.ContainsRune(value, 0) {
				return r, "invalid_attribute"
			}
			if strings.TrimSpace(value) == "" {
				delete(r.Custom, key)
			}
		case nil:
			delete(r.Custom, key)
		default:
			return r, "invalid_attribute"
		}
	}
	return r, ""
}

// SourceIDs lets publishers choose a connector without exposing its settings or run details.
func (s Settings) SourceIDs() []string {
	ids := make([]string, len(s.sources))
	for i, source := range s.sources {
		ids[i] = source.ID
	}
	return ids
}
