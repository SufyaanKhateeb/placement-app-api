package organizations

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestVerifiedRecipientFormat(t *testing.T) {
	for input, want := range map[string]string{
		" Alice@College.EDU ":         "alice@college.edu",
		"A <alice@college.edu>":       "",
		"a@b.edu, b@c.edu":            "",
		"a@b.edu\r\nBcc: other@c.edu": "",
		"":                            "", "not-an-address": "",
	} {
		if got := normalizeEmail(input); got != want {
			t.Errorf("%q normalized to %q, want %q", input, got, want)
		}
	}
}

func TestWriteGate(t *testing.T) {
	for _, tc := range []struct {
		enabled bool
		origin  string
		status  int
	}{
		{false, "https://placement.example", 403}, {true, "https://untrusted.example", 403}, {true, "https://placement.example", 204},
	} {
		h := handler{origin: "https://placement.example", enabled: tc.enabled}
		r := httptest.NewRequest(http.MethodPost, path+"/invitations", nil)
		r.Header.Set("Origin", tc.origin)
		w := httptest.NewRecorder()
		h.write(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })(w, r)
		if w.Code != tc.status {
			t.Errorf("enabled=%t origin=%s status=%d", tc.enabled, tc.origin, w.Code)
		}
	}
}
