package extractors

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/tether-ai/tether/internal/attachment"
)

func options() attachment.ExtractOptions {
	return attachment.ExtractOptions{MaxFileBytes: 80 << 20, MaxTextBytes: 128 << 10, MaxPages: 50}
}
func extractFile(t *testing.T, e attachment.Extractor, data []byte, opts attachment.ExtractOptions) ([]attachment.ContentPart, error) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "input")
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	return e.Extract(context.Background(), file, opts)
}
func joined(parts []attachment.ContentPart) string {
	var out strings.Builder
	for _, p := range parts {
		out.WriteString(p.Text)
	}
	return out.String()
}

// M2.1: real files, Unicode, exact content, every supported text MIME and limits.
func TestM2TextFormatsAndLimits(t *testing.T) {
	for _, media := range []string{"text/plain", "text/markdown", "text/csv", "application/json"} {
		if !(Text{}).CanHandle(media, "") {
			t.Fatalf("missing text type %s", media)
		}
		parts, err := extractFile(t, Text{}, []byte("Résumé 世界\nsecond line\n"), options())
		if err != nil || joined(parts) != "Résumé 世界\nsecond line\n" {
			t.Fatalf("text=%q %v", joined(parts), err)
		}
	}
	opts := options()
	opts.MaxTextBytes = 256
	parts, err := extractFile(t, Text{}, []byte(strings.Repeat("界", 5000)), opts)
	if err != nil || len(joined(parts)) > 256 || !utf8.ValidString(joined(parts)) || !strings.Contains(joined(parts), "Truncated") {
		t.Fatalf("bounded text=%q %v", joined(parts), err)
	}
	for _, bad := range [][]byte{{'a', 0, 'b'}, {0xff, 0xfe, 0xfd}} {
		if _, err = extractFile(t, Text{}, bad, options()); err == nil {
			t.Fatal("invalid text accepted")
		}
	}
	opts.MaxFileBytes = 5
	if _, err = extractFile(t, Text{}, []byte("too large"), opts); err == nil {
		t.Fatal("file cap bypassed")
	}
}

// pdfFixture writes a real classic-xref PDF. Unselected pages contain invalid
// text syntax as an additional proof that their contents are never parsed.
func pdfFixture(pages int, content func(int) string, compressed bool) []byte {
	objects := []string{"<< /Type /Catalog /Pages 2 0 R >>", ""}
	var kids strings.Builder
	for i := 1; i <= pages; i++ {
		pageID := len(objects) + 1
		fmt.Fprintf(&kids, "%d 0 R ", pageID)
		objects = append(objects, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /Resources << /Font << /F1 << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >> >> /Contents %d 0 R >>", pageID+1))
		stream := []byte(content(i))
		filter := ""
		if compressed {
			var z bytes.Buffer
			writer := zlib.NewWriter(&z)
			_, _ = writer.Write(stream)
			_ = writer.Close()
			stream = z.Bytes()
			filter = " /Filter /FlateDecode"
		}
		objects = append(objects, fmt.Sprintf("<< /Length %d%s >>\nstream\n%s\nendstream", len(stream), filter, stream))
	}
	objects[1] = fmt.Sprintf("<< /Type /Pages /Count %d /Kids [%s] >>", pages, kids.String())
	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n")
	offsets := []int{0}
	for i, object := range objects {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, offset := range offsets[1:] {
		fmt.Fprintf(&out, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xref)
	return out.Bytes()
}

func TestM2PDFTextAndFlate(t *testing.T) {
	for _, compressed := range []bool{false, true} {
		data := pdfFixture(2, func(i int) string {
			return fmt.Sprintf("BT /F1 12 Tf 40 700 Td (Page %d: Hello \\(world\\)) Tj [(one) -150 (two)] TJ ET", i)
		}, compressed)
		parts, err := extractFile(t, PDF{}, data, options())
		if err != nil || len(parts) != 2 || !strings.Contains(joined(parts), "Page 1: Hello (world)one two") || parts[1].Meta["page"] != "2" {
			t.Fatalf("PDF=%+v %v", parts, err)
		}
	}
}

type measuredReaderAt struct {
	reader *bytes.Reader
	read   int64
	cancel context.CancelFunc
	calls  int
}

func (r *measuredReaderAt) ReadAt(p []byte, off int64) (int, error) {
	n, err := r.reader.ReadAt(p, off)
	r.read += int64(n)
	r.calls++
	if r.cancel != nil && r.calls == 3 {
		r.cancel()
	}
	return n, err
}

// M2.2: a 1000-page input stays on disk/ReaderAt; page 51's broken contents
// cannot affect extraction. Bound I/O explicitly instead of relying on timing.
func TestM2PDFPageLimitIsLazy(t *testing.T) {
	data := pdfFixture(1000, func(i int) string {
		if i > 50 {
			return "(" + strings.Repeat("x", 8192)
		}
		return fmt.Sprintf("BT /F1 12 Tf (PAGE-%d) Tj ET", i)
	}, false)
	r := &measuredReaderAt{reader: bytes.NewReader(data)}
	parts, err := extractPDF(context.Background(), r, int64(len(data)), options())
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) != 51 || parts[49].Meta["page"] != "50" || !strings.Contains(parts[50].Text, "first 50 PDF pages") || strings.Contains(joined(parts), "PAGE-51") {
		t.Fatalf("page cap=%+v", parts)
	}
	if r.read > 1<<20 || r.read >= int64(len(data))/2 {
		t.Fatalf("read entire PDF: %d of %d bytes", r.read, len(data))
	}
}

func TestPDFByteAndDecompressionLimits(t *testing.T) {
	opts := options()
	opts.MaxTextBytes = 256
	data := pdfFixture(1, func(int) string { return "BT /F1 12 Tf (" + strings.Repeat("a", 5000) + ") Tj ET" }, true)
	parts, err := extractFile(t, PDF{}, data, opts)
	if err != nil || len(joined(parts)) > 256 || !strings.Contains(joined(parts), "text byte limit") {
		t.Fatalf("PDF text cap=%q %v", joined(parts), err)
	}
	bomb := pdfFixture(1, func(int) string { return strings.Repeat(" ", pdfStreamLimit+1024) }, true)
	if _, err = extractFile(t, PDF{}, bomb, options()); err == nil || !strings.Contains(err.Error(), "decompression") {
		t.Fatalf("compressed bomb accepted: %v", err)
	}
	cyclic := bytes.Replace(pdfFixture(1, func(int) string { return "BT (x) Tj ET" }, false), []byte("/Kids [3 0 R "), []byte("/Kids [2 0 R "), 1)
	if _, err = extractFile(t, PDF{}, cyclic, options()); err == nil {
		t.Fatal("cyclic page tree accepted")
	}
}

// M2.4: cancellation in the middle of actual PDF I/O stops synchronously. No
// detached parser goroutine is left running after this function returns.
func TestM2ExtractionCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	data := pdfFixture(100, func(int) string { return "BT (cancel me) Tj ET" }, false)
	r := &measuredReaderAt{reader: bytes.NewReader(data), cancel: cancel}
	if _, err := extractPDF(ctx, r, int64(len(data)), options()); !errors.Is(err, context.Canceled) {
		t.Fatalf("PDF did not cancel: %v", err)
	}
	if r.calls > 4 {
		t.Fatalf("PDF continued reading after cancel: %d", r.calls)
	}
	file := filepath.Join(t.TempDir(), "text.txt")
	if err := os.WriteFile(file, []byte("text"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := (Text{}).Extract(ctx, file, options()); !errors.Is(err, context.Canceled) {
		t.Fatalf("text did not cancel: %v", err)
	}
}

func TestPDFMalformedReturnsErrors(t *testing.T) {
	for _, data := range [][]byte{[]byte("%PDF-1.4\nnot a document"), []byte("%PDF-1.4\nstartxref\n999999\n%%EOF"), pdfFixture(1, func(int) string { return "BT (unterminated" }, false)} {
		if _, err := extractFile(t, PDF{}, data, options()); err == nil {
			t.Fatal("malformed PDF accepted")
		}
	}
}

func FuzzBoundedPDF(f *testing.F) {
	f.Add(pdfFixture(1, func(int) string { return "BT (hello) Tj ET" }, false))
	f.Add([]byte("%PDF-1.7\nstartxref\n0\n%%EOF"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 65536 {
			t.Skip()
		}
		opts := options()
		opts.MaxFileBytes = 65536
		opts.MaxPages = 2
		opts.MaxTextBytes = 256
		parts, _ := extractPDF(context.Background(), bytes.NewReader(data), int64(len(data)), opts)
		if len(joined(parts)) > opts.MaxTextBytes {
			t.Fatal("PDF output exceeded cap")
		}
	})
}
