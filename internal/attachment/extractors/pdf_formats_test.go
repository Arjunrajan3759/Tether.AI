package extractors

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
)

func encodeObjects(objects []string) []byte {
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n")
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
func streamObject(data string, dict string) string {
	return fmt.Sprintf("<< /Length %d %s >>\nstream\n%s\nendstream", len(data), dict, data)
}

func TestPDFUnicodeMappingsAndFormText(t *testing.T) {
	unicodeObjects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
		streamObject("BT /F1 12 Tf <0102030405060708> Tj ET", ""),
		"<< /Type /Font /Subtype /Type0 /ToUnicode 6 0 R >>",
		streamObject("3 beginbfchar <01> <4e16> <02> <754c> <03> <d83dde00> endbfchar 2 beginbfrange <04> <06> <0041> <07> <08> [<0044> <0045>] endbfrange", ""),
	}
	parts, err := extractFile(t, PDF{}, encodeObjects(unicodeObjects), options())
	if err != nil || !strings.Contains(joined(parts), "世界😀ABCDE") {
		t.Fatalf("Unicode=%q %v", joined(parts), err)
	}
	formObjects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /Resources << /Font << /F1 << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >> /XObject << /Fm 5 0 R /Img 6 0 R >> >> /Contents 4 0 R >>",
		streamObject("BT /F1 12 Tf (outer) Tj ET /Fm Do /Img Do", ""),
		streamObject("BT /F1 12 Tf (form text) Tj ET", "/Type /XObject /Subtype /Form"),
		streamObject("not an image", "/Type /XObject /Subtype /Image /Filter /DCTDecode"),
	}
	parts, err = extractFile(t, PDF{}, encodeObjects(formObjects), options())
	if err != nil || !strings.Contains(joined(parts), "outer") || !strings.Contains(joined(parts), "form text") || strings.Contains(joined(parts), "not an image") {
		t.Fatalf("form/image=%q %v", joined(parts), err)
	}
}

func xrefStreamFixture(compressedCatalog, predictor bool) []byte {
	objects := map[int]string{
		1: "<< /Type /Catalog /Pages 2 0 R >>",
		2: "<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		3: "<< /Type /Page /Parent 2 0 R /Contents 4 0 R >>",
		4: streamObject("BT (modern xref) Tj ET", ""),
	}
	if compressedCatalog {
		objects[6] = streamObject("1 0 "+objects[1], "/Type /ObjStm /N 1 /First 4")
		delete(objects, 1)
	}
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	offsets := map[int]int{}
	for _, id := range []int{1, 2, 3, 4, 6} {
		object, ok := objects[id]
		if !ok {
			continue
		}
		offsets[id] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", id, object)
	}
	xref := out.Len()
	offsets[5] = xref
	count := 6
	if compressedCatalog {
		count = 7
	}
	var entries bytes.Buffer
	for id := 0; id < count; id++ {
		var row [7]byte
		if id == 0 {
			binary.BigEndian.PutUint16(row[5:], 65535)
		} else if id == 1 && compressedCatalog {
			row[0] = 2
			binary.BigEndian.PutUint32(row[1:], 6)
		} else {
			row[0] = 1
			binary.BigEndian.PutUint32(row[1:], uint32(offsets[id]))
		}
		entries.Write(row[:])
	}
	data := entries.Bytes()
	filter := ""
	if predictor {
		var predicted bytes.Buffer
		previous := make([]byte, 7)
		for i := 0; i < len(data); i += 7 {
			predicted.WriteByte(2)
			for j := 0; j < 7; j++ {
				predicted.WriteByte(data[i+j] - previous[j])
			}
			copy(previous, data[i:i+7])
		}
		var compressed bytes.Buffer
		z := zlib.NewWriter(&compressed)
		_, _ = z.Write(predicted.Bytes())
		_ = z.Close()
		data = compressed.Bytes()
		filter = "/Filter /FlateDecode /DecodeParms << /Predictor 12 /Columns 7 >>"
	}
	fmt.Fprintf(&out, "5 0 obj\n%s\nendobj\nstartxref\n%d\n%%%%EOF\n", streamObject(string(data), fmt.Sprintf("/Type /XRef /Root 1 0 R /Size %d /W [1 4 2] %s", count, filter)), xref)
	return out.Bytes()
}

func TestPDFXrefStreamsCompressedObjectsAndPredictors(t *testing.T) {
	for _, catalog := range []bool{false, true} {
		for _, predictor := range []bool{false, true} {
			parts, err := extractFile(t, PDF{}, xrefStreamFixture(catalog, predictor), options())
			if err != nil || !strings.Contains(joined(parts), "modern xref") {
				t.Fatalf("objectStream=%v predictor=%v text=%q %v", catalog, predictor, joined(parts), err)
			}
		}
	}
}

func TestPDFRejectsDangerousMappingRanges(t *testing.T) {
	for _, data := range []string{"1 beginbfrange <00000000> <ffffffff> <0041> endbfrange", "1 beginbfchar <01> <" + strings.Repeat("0041", 1000) + "> endbfchar"} {
		if _, err := parseCMap(context.Background(), []byte(data)); err == nil {
			t.Fatal("unbounded Unicode mapping accepted")
		}
	}
}
