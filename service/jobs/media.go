package jobs

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"mime"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/SufyaanKhateeb/college-placement-app-api/middlewares"
	"github.com/SufyaanKhateeb/college-placement-app-api/service/access"
	"github.com/jackc/pgx/v5"
)

var errInvalidMedia = errors.New("check attachment formats, descriptions and captions (up to four files, 8 MB total)")

type attachment struct {
	ID       string `json:"id,omitempty"`
	Type     string `json:"type"`
	Name     string `json:"name"`
	Alt      string `json:"alt,omitempty"`
	Caption  string `json:"caption,omitempty"`
	Warning  string `json:"warning,omitempty"`
	Download bool   `json:"download,omitempty"`
	Data     []byte `json:"data,omitempty"`
	Size     int    `json:"size"`
}

func validateAttachments(files []attachment) error {
	if len(files) > 4 {
		return errInvalidMedia
	}
	total := 0
	for i := range files {
		f := &files[i]
		f.Name = strings.TrimSpace(f.Name)
		f.Alt = strings.TrimSpace(f.Alt)
		f.Caption = strings.TrimSpace(f.Caption)
		if f.Name == "" || strings.ContainsAny(f.Name, "/\\") || strings.IndexFunc(f.Name, unicode.IsControl) >= 0 ||
			utf8.RuneCountInString(f.Name) > 180 || utf8.RuneCountInString(f.Alt) > 500 || utf8.RuneCountInString(f.Warning) > 160 ||
			utf8.RuneCountInString(f.Caption) > 2000 || strings.ContainsRune(f.Alt+f.Caption+f.Warning, 0) {
			return errInvalidMedia
		}
		if f.ID != "" {
			if len(f.ID) != 32 || f.Data != nil {
				return errInvalidMedia
			}
		} else {
			f.Size = len(f.Data)
			if f.Size == 0 || http.DetectContentType(f.Data) != f.Type {
				return errInvalidMedia
			}
		}
		if f.Size <= 0 || f.Size > 8<<20 {
			return errInvalidMedia
		}
		total += f.Size
		switch f.Type {
		case "image/jpeg", "image/png", "image/gif":
			if f.Alt == "" {
				return errInvalidMedia
			}
			if f.ID == "" {
				cfg, _, err := image.DecodeConfig(bytes.NewReader(f.Data))
				if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 8192 || cfg.Height > 8192 || cfg.Width*cfg.Height > 20000000 {
					return errInvalidMedia
				}
			}
		case "video/mp4":
			if f.Caption == "" {
				return errInvalidMedia
			}
		case "application/pdf":
			if !f.Download || !strings.HasSuffix(strings.ToLower(f.Name), ".pdf") {
				return errInvalidMedia
			}
		default:
			return errInvalidMedia
		}
	}
	if total > 8<<20 {
		return errInvalidMedia
	}
	return nil
}

// Files are committed with the draft. The job lock and revision check precede
// this operation. IDs only retain files already attached to this same draft.
func storeAttachments(ctx context.Context, tx pgx.Tx, job *adminOpportunity, files []attachment) error {
	if files == nil {
		return nil
	}
	existing := map[string]attachment{}
	for _, file := range job.Attachments {
		existing[file.ID] = file
	}
	for i := range files {
		f := &files[i]
		if f.ID != "" {
			original, ok := existing[f.ID]
			if !ok || original.Type != f.Type || original.Size != f.Size || original.Name != f.Name {
				return errInvalidMedia
			}
			delete(existing, f.ID)
			_, err := tx.Exec(ctx, "UPDATE post_media SET metadata=$1,position=$2 WHERE job_id=$3 AND id=$4", f, i, job.ID, f.ID)
			if err != nil {
				return err
			}
			continue
		}
		key := make([]byte, 16)
		if _, err := rand.Read(key); err != nil {
			return err
		}
		f.ID = hex.EncodeToString(key)
		data := f.Data
		f.Data = nil
		if _, err := tx.Exec(ctx, `INSERT INTO post_media(job_id,id,position,metadata,content)
            VALUES ($1,$2,$3,$4,$5)`, job.ID, f.ID, i, f, data); err != nil {
			return err
		}
	}
	for id := range existing {
		if _, err := tx.Exec(ctx, "DELETE FROM post_media WHERE job_id=$1 AND id=$2", job.ID, id); err != nil {
			return err
		}
	}
	job.Attachments = files
	return nil
}

func (h handler) serveMedia(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	viewer, _ := middlewares.Session(r.Context())
	scope := feedScope(viewer.IsAdmin())
	if viewer.IsAdmin() && middlewares.HasPermission(r.Context(), access.PublishJobs) {
		scope = ` FROM job_opportunities j JOIN organization_memberships m ON m.organization_id=j.organization_id
        AND m.account_id=$1 AND m.account_type=$2 AND m.revoked_at IS NULL
        WHERE j.organization_id=active_organization_id() AND j.deleted_at IS NULL`
	} else if viewer.IsAdmin() && !middlewares.HasPermission(r.Context(), access.ViewStaffFeed) {
		http.NotFound(w, r)
		return
	}
	var f attachment
	var data []byte
	var jobID int64
	err := h.db.QueryRow(r.Context(), `SELECT pm.metadata,pm.content,pm.job_id FROM post_media pm
        WHERE pm.id=$3 AND EXISTS (SELECT 1`+scope+`
        AND j.id=pm.job_id AND j.organization_id=pm.organization_id)`, viewer.Id, viewer.Type, r.PathValue("id")).Scan(&f, &data, &jobID)
	if err != nil || (!f.Download && r.URL.Query().Has("download")) {
		http.NotFound(w, r)
		return
	}
	disposition := "inline"
	if f.Type == "application/pdf" || r.URL.Query().Has("download") {
		disposition = "attachment"
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": f.Name}))
	w.Header().Set("Content-Type", f.Type)
	if r.Method == "GET" {
		h.attachmentOpened(r, jobID)
	}
	w.Write(data)
}
