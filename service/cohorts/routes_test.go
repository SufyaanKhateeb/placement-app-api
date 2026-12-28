package cohorts

import (
	"testing"
	"time"
)

func TestVerifiedOutcome(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	base := outcome{Reference: "A-1", State: "accepted", EffectiveOn: "2026-01-01", Source: "Employer", Evidence: "Letter 42"}
	if !base.valid(now) {
		t.Fatal("valid acceptance rejected")
	}
	for _, edit := range []func(*outcome){
		func(o *outcome) { o.Source = " " }, func(o *outcome) { o.Evidence = "" }, func(o *outcome) { o.Reference = "" },
		func(o *outcome) { o.State = "revoked" }, func(o *outcome) { o.EffectiveOn = "2026-01-02" },
		func(o *outcome) { o.PreviousID = 10 }, func(o *outcome) { o.State = "unplaced" },
	} {
		changed := base
		edit(&changed)
		if changed.valid(now) {
			t.Errorf("accepted invalid outcome %+v", changed)
		}
	}
	base.State = "revoked"
	base.PreviousID = 10
	base.Reason = "Employer correction"
	if !base.valid(now) {
		t.Fatal("valid correction rejected")
	}
}
