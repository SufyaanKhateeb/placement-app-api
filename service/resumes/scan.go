package resumes

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"net"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var unavailable = errors.New("PDF scanning unavailable. Try later or upload plain text")
var invalid = errors.New("choose a valid plain text or PDF resume")

func unsafe(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)
}

func scan(ctx context.Context, name string, data []byte) (string, error) {
	if name == "" || utf8.RuneCountInString(name) > 100 || strings.ContainsAny(name, "/\\") || strings.IndexFunc(name, unsafe) != -1 || len(data) == 0 || len(data) > 2<<20 {
		return "", invalid
	}
	lower := strings.ToLower(name)
	if strings.HasSuffix(lower, ".txt") || strings.HasSuffix(lower, ".md") {
		// Only passive text. No Markdown interpretation, HTML rendering or embedded assets.
		if len(data) > 128<<10 || !utf8.Valid(data) || len(bytes.TrimSpace(data)) == 0 || bytes.HasPrefix(data, []byte("%PDF-")) ||
			bytes.IndexFunc(data, func(r rune) bool { return unsafe(r) && r != '\n' && r != '\r' && r != '\t' }) != -1 {
			return "", invalid
		}
		return "text", nil
	}
	if !strings.HasSuffix(lower, ".pdf") || !bytes.HasPrefix(data, []byte("%PDF-")) || !bytes.HasSuffix(bytes.TrimSpace(data), []byte("%%EOF")) {
		return "", invalid
	}
	for _, marker := range []string{"/Encrypt", "/JavaScript", "/JS", "/Launch", "/OpenAction", "/EmbeddedFile", "/RichMedia", "/XFA"} {
		if bytes.Contains(data, []byte(marker)) {
			return "", invalid
		}
	}
	// Fail closed on missing scanner, timeout, malformed reply or infection.
	path := os.Getenv("RESUME_CLAMD_SOCKET")
	if path == "" {
		return "", unavailable
	}
	deadline := time.Now().Add(8 * time.Second)
	dialer := net.Dialer{Deadline: deadline}
	conn, err := dialer.DialContext(ctx, "unix", path)
	if err != nil {
		return "", unavailable
	}
	defer conn.Close()
	if conn.SetDeadline(deadline) != nil {
		return "", unavailable
	}
	stream := bytes.NewBufferString("zINSTREAM\x00")
	stream.Write(binary.BigEndian.AppendUint32(nil, uint32(len(data))))
	stream.Write(data)
	stream.Write(make([]byte, 4))
	if _, err := stream.WriteTo(conn); err != nil {
		return "", unavailable
	}
	reply, err := bufio.NewReader(conn).ReadSlice(0)
	if err != nil {
		return "", unavailable
	}
	if string(reply) != "stream: OK\x00" {
		return "", errors.New("file did not pass the security scan")
	}
	return "pdf", nil
}
