package jobs

import "testing"

func TestInvalidMedia(t *testing.T) {
	pdf := []byte("%PDF-1.4\n%%EOF")
	for _, file := range []attachment{
		{Name: "missing.pdf", Type: "application/pdf", Download: true},
		{Name: "hidden.pdf", Type: "application/pdf", Data: pdf},
		{Name: "../file.pdf", Type: "application/pdf", Download: true, Data: pdf},
		{Name: "fake.png", Type: "image/png", Data: pdf, Alt: "Image"},
		{Name: "active.svg", Type: "image/svg+xml", Data: []byte("<svg/>")},
		{Name: "invalid.pdf", Type: "application/pdf", Data: pdf, Download: true, ID: "12345678901234567890123456789012"},
	} {
		if validateAttachments([]attachment{file}) == nil {
			t.Errorf("accepted %s", file.Name)
		}
	}
}
