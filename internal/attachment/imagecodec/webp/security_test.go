package webp

import (
	"bytes"
	"compress/bzip2"
	"io"
	"os"
	"runtime"
	"strings"
	"testing"
)

// The crafted fixture is from x/image v0.48.0 (see ../PROVENANCE.md and
// ../LICENSE). It exercises the upstream GO-2026-6222 allocation fix.
func TestUnusedHuffmanGroupsStayBounded(t *testing.T) {
	file, err := os.Open("testdata/large-huffman-index.lossless.webp.bz2")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(bzip2.NewReader(file), 2<<20))
	if err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err = Decode(bytes.NewReader(data))
	runtime.ReadMemStats(&after)
	if err == nil || !strings.Contains(err.Error(), "too many Huffman trees") {
		t.Fatalf("unsafe VP8L allocation accepted: %v", err)
	}
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 16<<20 {
		t.Fatalf("unused groups allocated %d bytes", allocated)
	}
}
