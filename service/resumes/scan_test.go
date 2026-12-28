package resumes

import (
	"context"
	"errors"
	"testing"
)

func TestResumeScan(t *testing.T) {
	t.Setenv("RESUME_CLAMD_SOCKET", "")
	ctx := context.Background()
	if typ, err := scan(ctx, "CV.md", []byte("# Profile\nProjects")); typ != "text" || err != nil {
		t.Fatal(err)
	}
	for _, file := range []struct{ name, content string }{{"cv.pdf", "hello"}, {"cv.txt", "x\x00"}, {"cv.txt", "\xff"}, {"../cv.md", "x"}, {"cv.pdf", "%PDF-1.6 /JS %%EOF"}} {
		if _, err := scan(ctx, file.name, []byte(file.content)); err == nil {
			t.Fatal(file.name)
		}
	}
	if _, err := scan(ctx, "cv.pdf", []byte("%PDF-1.4\n%%EOF")); !errors.Is(err, unavailable) {
		t.Fatal(err)
	}
}
