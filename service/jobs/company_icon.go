package jobs

import (
	"bytes"
	"context"
	"errors"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SufyaanKhateeb/college-placement-app-api/middlewares"
)

const maxCompanyIconBytes = 64 << 10

var sharedEmailDomains = map[string]bool{
	"aol.com": true, "gmail.com": true, "googlemail.com": true, "hotmail.com": true,
	"icloud.com": true, "live.com": true, "mail.com": true, "me.com": true, "msn.com": true,
	"outlook.com": true, "proton.me": true, "protonmail.com": true, "qq.com": true,
	"yahoo.com": true, "yandex.com": true, "ymail.com": true, "zoho.com": true,
}

var companyIconClient = &http.Client{
	Timeout: 3 * time.Second,
	CheckRedirect: func(next *http.Request, via []*http.Request) error {
		host := next.URL.Host
		if len(via) > 1 || next.URL.Scheme != "https" || next.URL.Path != "/faviconV2" ||
			(host != "t0.gstatic.com" && host != "t1.gstatic.com" && host != "t2.gstatic.com" && host != "t3.gstatic.com") {
			return http.ErrUseLastResponse
		}
		next.Header.Del("Referer")
		return nil
	},
}

func fetchCompanyIcon(ctx context.Context, client *http.Client, domain string) ([]byte, error) {
	address := "https://www.google.com/s2/favicons?" + url.Values{"domain": {domain}, "sz": {"64"}}.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, errors.New("company icon unavailable")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxCompanyIconBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxCompanyIconBytes {
		return nil, errors.New("invalid company icon")
	}
	if image, err := png.DecodeConfig(bytes.NewReader(data)); err != nil || image.Width > 256 || image.Height > 256 {
		return nil, errors.New("invalid company icon")
	}
	return data, nil
}

func serveCompanyIcon(w http.ResponseWriter, r *http.Request, domain string) {
	if !validSourceDomain(domain) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	for candidate := domain; candidate != ""; {
		if sharedEmailDomains[candidate] {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, candidate, _ = strings.Cut(candidate, ".")
	}
	data, err := fetchCompanyIcon(r.Context(), companyIconClient, domain)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}

func (h handler) previewCompanyIcon(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	serveCompanyIcon(w, r, r.URL.Query().Get("domain"))
}

func (h handler) deliveredCompanyIcon(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id, ok := readPositive(w, r.PathValue("id"), "job ID")
	if !ok {
		return
	}
	session, _ := middlewares.Session(r.Context())
	var domain string
	err := h.db.QueryRow(r.Context(), "SELECT j.source_domain"+deliveredJobs+" AND d.job_id=$2", session.Id, id).Scan(&domain)
	if err != nil {
		respond(w, http.StatusOK, nil, err)
		return
	}
	serveCompanyIcon(w, r, domain)
}
