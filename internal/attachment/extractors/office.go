package extractors

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/tether-ai/tether/internal/attachment"
)

const officePrefix = "application/vnd.openxmlformats-officedocument."
const officeEntryBytes = 16 << 20
const officeTotalBytes = 64 << 20

type Office struct{}

func (Office) Name() string { return "office" }
func (Office) CanHandle(mime, _ string) bool {
	return mime == officePrefix+"wordprocessingml.document" || mime == officePrefix+"presentationml.presentation" || mime == officePrefix+"spreadsheetml.sheet"
}

type officeArchive struct {
	ctx   context.Context
	files map[string]*zip.File
	read  int64
}

// Preflight the central directory before archive/zip allocates its file index.
// ZIP64, split/encrypted archives, unsafe names and unsupported methods fail closed.
func officeZIP(ctx context.Context, r io.ReaderAt, size int64) (*officeArchive, error) {
	if size < 22 {
		return nil, fmt.Errorf("invalid Office ZIP")
	}
	tail := make([]byte, min(size, 65557))
	if _, err := r.ReadAt(tail, size-int64(len(tail))); err != nil {
		return nil, err
	}
	e := -1
	for i := len(tail) - 22; i >= 0; i-- {
		if bytes.Equal(tail[i:i+4], []byte{'P', 'K', 5, 6}) && i+22+int(binary.LittleEndian.Uint16(tail[i+20:i+22])) == len(tail) {
			e = i
			break
		}
	}
	if e < 0 {
		return nil, fmt.Errorf("invalid Office ZIP directory")
	}
	h := tail[e:]
	count := int(binary.LittleEndian.Uint16(h[10:12]))
	length, offset := int64(binary.LittleEndian.Uint32(h[12:16])), int64(binary.LittleEndian.Uint32(h[16:20]))
	if binary.LittleEndian.Uint32(h[4:8]) != 0 || int(binary.LittleEndian.Uint16(h[8:10])) != count || count < 1 || count > 4096 || length > 8<<20 || offset+length != size-int64(len(tail))+int64(e) {
		return nil, fmt.Errorf("Office ZIP directory limits exceeded")
	}
	pos, end, total := offset, offset+length, uint64(0)
	for n := 0; n < count; n++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var entry [46]byte
		if pos+46 > end {
			return nil, fmt.Errorf("invalid Office ZIP entry")
		}
		if _, err := r.ReadAt(entry[:], pos); err != nil {
			return nil, err
		}
		if string(entry[:4]) != "PK\x01\x02" {
			return nil, fmt.Errorf("invalid Office ZIP entry")
		}
		flags, method := binary.LittleEndian.Uint16(entry[8:10]), binary.LittleEndian.Uint16(entry[10:12])
		unpacked := uint64(binary.LittleEndian.Uint32(entry[24:28]))
		total += unpacked
		if flags&1 != 0 || (method != zip.Store && method != zip.Deflate) || unpacked > officeEntryBytes || total > officeTotalBytes || binary.LittleEndian.Uint16(entry[34:36]) != 0 {
			return nil, fmt.Errorf("Office archive decompression/encryption limits exceeded")
		}
		pos += 46 + int64(binary.LittleEndian.Uint16(entry[28:30])) + int64(binary.LittleEndian.Uint16(entry[30:32])) + int64(binary.LittleEndian.Uint16(entry[32:34]))
	}
	if pos != end {
		return nil, fmt.Errorf("invalid Office ZIP entry count")
	}
	z, err := zip.NewReader(r, size)
	if err != nil {
		return nil, fmt.Errorf("invalid Office ZIP: %w", err)
	}
	if len(z.File) != count {
		return nil, fmt.Errorf("invalid Office ZIP index")
	}
	a := &officeArchive{ctx: ctx, files: map[string]*zip.File{}}
	for _, f := range z.File {
		name := strings.TrimSuffix(f.Name, "/")
		if name == "" || strings.ContainsAny(name, "\\:\x00") || strings.HasPrefix(name, "/") || path.Clean(name) != name || name == ".." || strings.HasPrefix(name, "../") || a.files[name] != nil || f.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("unsafe or duplicate Office ZIP path")
		}
		a.files[name] = f
	}
	return a, nil
}

func (a *officeArchive) data(name string) ([]byte, error) {
	if err := a.ctx.Err(); err != nil {
		return nil, err
	}
	f := a.files[name]
	if f == nil {
		return nil, fmt.Errorf("Office package missing %s", name)
	}
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	limit := min(int64(officeEntryBytes), int64(officeTotalBytes)-a.read)
	b, err := io.ReadAll(io.LimitReader(checkedReader{a.ctx, r}, limit+1))
	a.read += int64(len(b))
	if err != nil {
		return nil, fmt.Errorf("invalid Office entry: %w", err)
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("Office decompression limit exceeded")
	}
	return b, nil
}

// XML tokenization is bounded even for deeply nested or entity-heavy documents.
func (a *officeArchive) xml(name string, visit func(xml.Token) error) error {
	b, err := a.data(name)
	if err != nil {
		return err
	}
	d := xml.NewDecoder(checkedReader{a.ctx, bytes.NewReader(b)})
	depth, tokens, roots := 0, 0, 0
	for {
		if err = a.ctx.Err(); err != nil {
			return err
		}
		t, err := d.Token()
		if err == io.EOF {
			if depth != 0 || roots != 1 {
				return fmt.Errorf("invalid Office XML")
			}
			return nil
		}
		if err != nil {
			return fmt.Errorf("invalid Office XML: %w", err)
		}
		tokens++
		if tokens > 500000 {
			return fmt.Errorf("Office XML token limit exceeded")
		}
		switch v := t.(type) {
		case xml.StartElement:
			if depth == 0 {
				roots++
				if roots > 1 {
					return fmt.Errorf("multiple Office XML roots")
				}
			}
			depth++
		case xml.EndElement:
			depth--
		case xml.CharData:
			if depth == 0 && strings.TrimSpace(string(v)) != "" {
				return fmt.Errorf("text outside Office XML root")
			}
		case xml.Directive:
			return fmt.Errorf("Office XML directives are unsupported")
		}
		if depth > 128 || depth < 0 {
			return fmt.Errorf("Office XML depth limit exceeded")
		}
		if err = visit(t); err != nil {
			return err
		}
	}
}

func attr(e xml.StartElement, name string) string {
	for _, a := range e.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

func (a *officeArchive) relationships(owner string) (map[string]string, error) {
	name := path.Join(path.Dir(owner), "_rels", path.Base(owner)+".rels")
	if owner == "" {
		name = "_rels/.rels"
	}
	result := map[string]string{}
	err := a.xml(name, func(t xml.Token) error {
		e, ok := t.(xml.StartElement)
		if !ok || e.Name.Local != "Relationship" {
			return nil
		}
		id, target := attr(e, "Id"), attr(e, "Target")
		if id == "" || result[id] != "" {
			return fmt.Errorf("invalid Office relationship")
		}
		if attr(e, "TargetMode") == "External" {
			result[id] = "external:"
			return nil
		}
		if strings.ContainsAny(target, "\\:#?\x00") {
			return fmt.Errorf("unsafe Office relationship")
		}
		if strings.HasPrefix(target, "/") {
			target = strings.TrimPrefix(target, "/")
		} else {
			target = path.Join(path.Dir(owner), target)
		}
		if target == ".." || strings.HasPrefix(target, "../") {
			return fmt.Errorf("unsafe Office relationship")
		}
		result[id] = target
		return nil
	})
	return result, err
}

type officeOutput struct {
	parts                      []attachment.ContentPart
	remaining, pages, maxPages int
	limited                    bool
}

func (o *officeOutput) add(text string) {
	if o.remaining <= 0 {
		o.limited = true
		return
	}
	if len(text) > o.remaining {
		text = limitText(text, o.remaining, "")
		o.limited = true
	}
	o.parts = append(o.parts, attachment.ContentPart{Type: "text", Text: text, Meta: map[string]string{"page": strconv.Itoa(o.pages)}})
	o.remaining -= len(text)
}

func (Office) Extract(ctx context.Context, file string, opts attachment.ExtractOptions) ([]attachment.ContentPart, error) {
	f, size, err := openBounded(ctx, file, opts)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	a, err := officeZIP(ctx, f, size)
	if err != nil {
		return nil, err
	}
	main, content := "", ""
	switch strings.ToLower(filepath.Ext(file)) {
	case ".docx":
		main = "word/document.xml"
		content = officePrefix + "wordprocessingml.document.main+xml"
	case ".pptx":
		main = "ppt/presentation.xml"
		content = officePrefix + "presentationml.presentation.main+xml"
	case ".xlsx":
		main = "xl/workbook.xml"
		content = officePrefix + "spreadsheetml.sheet.main+xml"
	default:
		return nil, fmt.Errorf("unsupported Office extension")
	}
	found := false
	if err = a.xml("[Content_Types].xml", func(t xml.Token) error {
		if e, ok := t.(xml.StartElement); ok && e.Name.Local == "Override" && attr(e, "PartName") == "/"+main && attr(e, "ContentType") == content {
			found = true
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("Office content type does not match extension")
	}
	rels, err := a.relationships("")
	if err != nil {
		return nil, err
	}
	found = false
	for _, target := range rels {
		if target == main {
			found = true
		}
	}
	if !found {
		return nil, fmt.Errorf("Office main document relationship missing")
	}
	o := &officeOutput{remaining: opts.MaxTextBytes - 128, maxPages: opts.MaxPages}
	switch main {
	case "word/document.xml":
		err = a.word(main, o)
	case "ppt/presentation.xml":
		err = a.slides(main, o)
	case "xl/workbook.xml":
		err = a.workbook(main, o)
	}
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if o.limited {
		o.parts = append(o.parts, attachment.ContentPart{Type: "text", Text: "[Truncated: Office page/unit or extracted text byte limit reached.]", Meta: map[string]string{"notice": "true"}})
	}
	hasText := false
	for _, p := range o.parts {
		if p.Meta["notice"] != "true" && strings.TrimSpace(p.Text) != "" {
			hasText = true
		}
	}
	if !hasText {
		return nil, fmt.Errorf("Office document contains no extractable text")
	}
	return o.parts, nil
}
