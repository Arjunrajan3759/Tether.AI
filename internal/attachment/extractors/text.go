package extractors

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/tether-ai/tether/internal/attachment"
)

type Text struct{}

func (Text) Name() string { return "text" }
func (Text) CanHandle(mime, _ string) bool {
	return mime == "text/plain" || mime == "text/markdown" || mime == "text/csv" || mime == "application/json"
}

type checkedReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r checkedReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

func openBounded(ctx context.Context, file string, opts attachment.ExtractOptions) (*os.File, int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	if opts.MaxFileBytes <= 0 || opts.MaxTextBytes < 256 || opts.MaxTextBytes > 1<<20 || opts.MaxPages <= 0 || opts.MaxPages > 1000 {
		return nil, 0, fmt.Errorf("invalid extraction limits")
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, 0, fmt.Errorf("attachment file unavailable")
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > opts.MaxFileBytes {
		f.Close()
		return nil, 0, fmt.Errorf("attachment exceeds file limits")
	}
	return f, info.Size(), nil
}

func (Text) Extract(ctx context.Context, file string, opts attachment.ExtractOptions) ([]attachment.ContentPart, error) {
	f, size, err := openBounded(ctx, file, opts)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	// Only the usable prefix is read. A large text attachment never becomes an
	// equally large heap allocation merely to discard its tail.
	data, err := io.ReadAll(io.LimitReader(checkedReader{ctx, f}, int64(opts.MaxTextBytes)+4))
	if err != nil {
		return nil, err
	}
	partialRead := size > int64(len(data))
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	if partialRead {
		for i := 0; i < 3 && !utf8.Valid(data); i++ {
			data = data[:len(data)-1]
		}
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return nil, fmt.Errorf("text attachment must contain UTF-8 text")
	}
	text := string(data)
	if size > int64(opts.MaxTextBytes) {
		text = limitText(text, opts.MaxTextBytes, "\n[Truncated: extracted text byte limit reached.]")
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	return []attachment.ContentPart{{Type: "text", Text: text}}, nil
}

func limitText(text string, limit int, notice string) string {
	if len(text) <= limit && notice == "" {
		return text
	}
	remaining := max(0, limit-len(notice))
	if len(text) > remaining {
		text = text[:remaining]
		for !utf8.ValidString(text) && len(text) > 0 {
			text = text[:len(text)-1]
		}
	}
	return strings.TrimRight(text, "\x00") + notice
}
