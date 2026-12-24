package jobs

import (
	"testing"
	"time"
)

func TestPublicationCursor(t *testing.T) {
	at := time.Date(2026, 12, 15, 12, 59, 59, 123456000, time.FixedZone("IST", 19800))
	cursor := publicationCursor{&at, 9007199254740993}
	parsed, err := parsePublicationCursor(cursor.String())
	if err != nil || parsed.ID != cursor.ID || !parsed.PublishedAt.Equal(at) {
		t.Fatalf("cursor lost precision: %v %v", parsed, err)
	}
	for _, invalid := range []string{"123", "yesterday,1", "2026-12-01T00:00:00Z,0", "2026-12-01T00:00:00Z,-2", cursor.String() + ",1"} {
		if _, err := parsePublicationCursor(invalid); err == nil {
			t.Errorf("accepted %q", invalid)
		}
	}
}
