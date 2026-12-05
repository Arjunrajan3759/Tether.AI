package extractors

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/tether-ai/tether/internal/attachment"
)

func officeFixture(kind string) map[string]string {
	main, typ := "word/document.xml", "wordprocessingml.document"
	if kind == "pptx" {
		main, typ = "ppt/presentation.xml", "presentationml.presentation"
	}
	if kind == "xlsx" {
		main, typ = "xl/workbook.xml", "spreadsheetml.sheet"
	}
	files := map[string]string{
		"[Content_Types].xml": `<Types><Override PartName="/` + main + `" ContentType="` + officePrefix + typ + `.main+xml"/></Types>`,
		"_rels/.rels":         `<Relationships><Relationship Id="main" Target="` + main + `"/></Relationships>`,
	}
	switch kind {
	case "docx":
		files[main] = `<w:document xmlns:w="word"><w:body><w:p><w:r><w:t>Hello 世界 &amp; office</w:t><w:tab/><w:t>table</w:t></w:r></w:p><w:tbl><w:tr><w:tc><w:p><w:r><w:t>Cell text</w:t></w:r></w:p></w:tc></w:tr></w:tbl></w:body></w:document>`
	case "pptx":
		files[main] = `<p:presentation xmlns:p="ppt" xmlns:r="relationships"><p:sldIdLst><p:sldId id="1" r:id="second"/><p:sldId id="2" r:id="first"/></p:sldIdLst></p:presentation>`
		files["ppt/_rels/presentation.xml.rels"] = `<Relationships><Relationship Id="first" Target="slides/slide1.xml"/><Relationship Id="second" Target="slides/slide2.xml"/></Relationships>`
		files["ppt/slides/slide1.xml"] = `<p:sld xmlns:p="ppt" xmlns:a="drawing"><a:p><a:r><a:t>Second displayed slide</a:t></a:r></a:p></p:sld>`
		files["ppt/slides/slide2.xml"] = `<p:sld xmlns:p="ppt" xmlns:a="drawing"><a:p><a:r><a:t>First displayed slide 世界</a:t></a:r></a:p></p:sld>`
	case "xlsx":
		files[main] = `<workbook xmlns:r="relationships"><sheets><sheet name="Budget" sheetId="1" r:id="sheet1"/></sheets></workbook>`
		files["xl/_rels/workbook.xml.rels"] = `<Relationships><Relationship Id="sheet1" Target="worksheets/sheet1.xml"/></Relationships>`
		files["xl/sharedStrings.xml"] = `<sst><si><r><t>Revenue </t></r><r><t>世界</t></r></si></sst>`
		files["xl/worksheets/sheet1.xml"] = `<worksheet><sheetData><row><c r="A1" t="s"><v>0</v></c><c r="B1"><f>1+2</f><v>3</v></c><c r="C1" t="inlineStr"><is><t>Inline &amp; text</t></is></c></row></sheetData></worksheet>`
	}
	return files
}

func officeZIPBytes(t testing.TB, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	names := []string{}
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte(files[name])); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func extractOffice(t testing.TB, kind string, raw []byte, opts attachment.ExtractOptions) ([]attachment.ContentPart, error) {
	t.Helper()
	name := filepath.Join(t.TempDir(), "sample."+kind)
	if err := os.WriteFile(name, raw, 0600); err != nil {
		t.Fatal(err)
	}
	return (Office{}).Extract(context.Background(), name, opts)
}
func officeJoined(parts []attachment.ContentPart) string {
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(p.Text)
	}
	return b.String()
}

func TestM4OfficeFormatsAndProvenance(t *testing.T) {
	for _, kind := range []string{"docx", "pptx", "xlsx"} {
		t.Run(kind, func(t *testing.T) {
			parts, err := extractOffice(t, kind, officeZIPBytes(t, officeFixture(kind)), options())
			if err != nil {
				t.Fatal(err)
			}
			text := officeJoined(parts)
			if !strings.Contains(text, "世界") || !utf8.ValidString(text) {
				t.Fatalf("missing Unicode text: %q", text)
			}
			if kind == "docx" && !strings.Contains(text, "Cell text") {
				t.Fatal(text)
			}
			if kind == "pptx" && (!strings.HasPrefix(text, "First displayed") || parts[1].Meta["page"] != "2") {
				t.Fatalf("slide order/provenance: %+v", parts)
			}
			if kind == "xlsx" && (!strings.Contains(text, "[Sheet: Budget]") || !strings.Contains(text, "A1=Revenue 世界") || !strings.Contains(text, "B1=3") || strings.Contains(text, "1+2")) {
				t.Fatal(text)
			}
			block := attachment.Prompt([]attachment.Attachment{{Filename: "sample." + kind, Status: "ready", Extracted: parts}}, 4096)
			if !strings.Contains(block, "[Attachment: sample."+kind) || !strings.Contains(block, "page 1") {
				t.Fatal(block)
			}
		})
	}
}

func TestM4OfficeTextAndPageLimits(t *testing.T) {
	for _, kind := range []string{"docx", "pptx", "xlsx"} {
		t.Run(kind, func(t *testing.T) {
			files := officeFixture(kind)
			key := "word/document.xml"
			needle := "Hello 世界 &amp; office"
			if kind == "pptx" {
				key = "ppt/slides/slide2.xml"
				needle = "First displayed slide 世界"
			}
			if kind == "xlsx" {
				key = "xl/sharedStrings.xml"
				needle = "Revenue "
			}
			files[key] = strings.Replace(files[key], needle, strings.Repeat("界", 4000), 1)
			opts := options()
			opts.MaxTextBytes = 256
			parts, err := extractOffice(t, kind, officeZIPBytes(t, files), opts)
			if err != nil {
				t.Fatal(err)
			}
			text := officeJoined(parts)
			if len(text) > 256 || !utf8.ValidString(text) || !strings.Contains(text, "[Truncated:") {
				t.Fatalf("unbounded/silent text: %d %q", len(text), text)
			}
		})
	}
	for _, kind := range []string{"docx", "pptx", "xlsx"} {
		t.Run(kind+"-units", func(t *testing.T) {
			files := officeFixture(kind)
			switch kind {
			case "docx":
				files["word/document.xml"] = `<document><p><t>first page</t><br type="page"/><t>must not appear</t></p></document>`
			case "pptx":
				files["ppt/slides/slide1.xml"] = "intentionally malformed later slide"
			case "xlsx":
				files["xl/workbook.xml"] = `<workbook xmlns:r="r"><sheets><sheet name="Budget" r:id="sheet1"/><sheet name="not opened" r:id="missing"/></sheets></workbook>`
			}
			opts := options()
			opts.MaxPages = 1
			parts, err := extractOffice(t, kind, officeZIPBytes(t, files), opts)
			if err != nil {
				t.Fatal(err)
			}
			text := officeJoined(parts)
			if !strings.Contains(text, "[Truncated:") || strings.Contains(text, "must not appear") || strings.Contains(text, "Second displayed") {
				t.Fatal(text)
			}
		})
	}
}

func TestM4MalformedOfficeAndArchiveGuards(t *testing.T) {
	cases := map[string][]byte{"not-zip": []byte("PK\x03\x04garbage")}
	for _, variant := range []string{"bad-xml", "wrong-kind", "missing-main", "unsafe-path", "external-slide", "entity", "deep-xml", "bad-shared-index", "empty"} {
		kind := "docx"
		if variant == "external-slide" {
			kind = "pptx"
		}
		if variant == "bad-shared-index" {
			kind = "xlsx"
		}
		files := officeFixture(kind)
		switch variant {
		case "bad-xml":
			files["word/document.xml"] = "<document><p>"
		case "wrong-kind":
			files["[Content_Types].xml"] = "<Types/>"
		case "missing-main":
			delete(files, "word/document.xml")
		case "unsafe-path":
			files["../escape"] = "secret"
		case "external-slide":
			files["ppt/_rels/presentation.xml.rels"] = `<Relationships><Relationship Id="second" Target="http://127.0.0.1/secret" TargetMode="External"/></Relationships>`
		case "entity":
			files["word/document.xml"] = `<!DOCTYPE document [<!ENTITY x SYSTEM "file:///secret">]><document><t>&x;</t></document>`
		case "deep-xml":
			files["word/document.xml"] = "<document>" + strings.Repeat("<p>", 130) + strings.Repeat("</p>", 130) + "</document>"
		case "bad-shared-index":
			files["xl/worksheets/sheet1.xml"] = `<worksheet><row><c t="s"><v>999</v></c></row></worksheet>`
		case "empty":
			files["word/document.xml"] = "<document/>"
		}
		t.Run(variant, func(t *testing.T) {
			if _, err := extractOffice(t, kind, officeZIPBytes(t, files), options()); err == nil {
				t.Fatal("malformed Office accepted")
			}
		})
	}
	files := officeFixture("docx")
	raw := officeZIPBytes(t, files)
	// Central directory lies about the expansion size: reject before opening data.
	oversized := append([]byte(nil), raw...)
	at := bytes.Index(oversized, []byte("PK\x01\x02"))
	binary.LittleEndian.PutUint32(oversized[at+24:at+28], officeEntryBytes+1)
	cases["oversized-entry"] = oversized
	corrupt := append([]byte(nil), raw...)
	corrupt[at+16] ^= 255 // Change the central CRC for a consumed XML entry.
	cases["corrupt-data"] = corrupt
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := extractOffice(t, "docx", raw, options()); err == nil {
				t.Fatal("bad ZIP accepted")
			}
		})
	}
	files["word/document.xml"] = strings.Repeat("x", officeEntryBytes+1)
	if _, err := extractOffice(t, "docx", officeZIPBytes(t, files), options()); err == nil {
		t.Fatal("compressed bomb accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := officeZIP(ctx, bytes.NewReader(raw), int64(len(raw))); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel ignored: %v", err)
	}
	a, err := officeZIP(context.Background(), bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	a.ctx = ctx
	if err = a.xml("word/document.xml", func(_ xml.Token) error { cancel(); return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("XML cancellation ignored: %v", err)
	}
}
