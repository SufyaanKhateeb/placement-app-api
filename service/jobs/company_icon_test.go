package jobs

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"net/http"
	"testing"
)

type iconTransport func(*http.Request) (*http.Response, error)

func (transport iconTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func TestFetchCompanyIconRejectsProviderPlaceholder(t *testing.T) {
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 32, 32))); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		status int
		body   []byte
	}{
		{"available", http.StatusOK, pngData.Bytes()},
		{"placeholder", http.StatusNotFound, pngData.Bytes()},
		{"corrupt", http.StatusOK, []byte("not an image")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: iconTransport(func(request *http.Request) (*http.Response, error) {
				if request.URL.Host != "www.google.com" || request.URL.Query().Get("domain") != "example.com" {
					t.Fatalf("unexpected icon URL: %s", request.URL)
				}
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(bytes.NewReader(tc.body))}, nil
			})}
			got, err := fetchCompanyIcon(context.Background(), client, "example.com")
			if tc.name == "available" {
				if err != nil || !bytes.Equal(got, tc.body) {
					t.Fatalf("favicon not returned: %v", err)
				}
			} else if err == nil || len(got) != 0 {
				t.Fatal("unusable favicon was returned")
			}
		})
	}
}
