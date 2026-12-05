package attachment

import (
	"bytes"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// Validation is intentionally limited to upload admission. No document parser,
// decompressor, image decoder, transcription or inference runs in M1.
var mediaTypes = map[string]string{
	".txt": "text/plain", ".md": "text/markdown", ".csv": "text/csv",
	".json": "application/json", ".log": "text/plain", ".pdf": "application/pdf",
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".png":  "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
	".webp": "image/webp", ".gif": "image/gif",
}

func validate(filename, declared string, prefix []byte) (string, error) {
	ext := strings.ToLower(filepath.Ext(filename))
	want, allowed := mediaTypes[ext]
	bad := &Error{"unsupported_media_type", "file extension, MIME type and content must match an allowed format"}
	if !allowed {
		return "", bad
	}
	got, _, err := mime.ParseMediaType(declared)
	if err != nil {
		return "", bad
	}
	sniff := http.DetectContentType(prefix)
	sniff, _, _ = mime.ParseMediaType(sniff)
	isText := ext == ".txt" || ext == ".md" || ext == ".csv" || ext == ".json" || ext == ".log"
	if isText {
		if got != want && got != "text/plain" {
			return "", bad
		}
		// A UTF-8 sequence can straddle the 512-byte sniff boundary.
		check := prefix
		if len(check) == 512 {
			for i := 0; i < 3 && !utf8.Valid(check) && len(check) > 0; i++ {
				check = check[:len(check)-1]
			}
		}
		if !utf8.Valid(check) || bytes.IndexByte(prefix, 0) >= 0 || (len(prefix) > 0 && sniff != "text/plain") {
			return "", bad
		}
		return want, nil
	}
	if got != want {
		return "", bad
	}
	if ext == ".docx" || ext == ".pptx" || ext == ".xlsx" {
		if !bytes.HasPrefix(prefix, []byte{'P', 'K', 3, 4}) {
			return "", bad
		}
	} else if sniff != want {
		return "", bad
	}
	return want, nil
}

func safeFilename(name string) string {
	// Use only the final component on both Windows and Unix, then a bounded
	// ASCII filename. User-controlled directory components never reach disk.
	name = strings.ReplaceAll(name, "\\", "/")
	name = name[strings.LastIndex(name, "/")+1:]
	var out strings.Builder
	for _, c := range name {
		if out.Len() >= 120 {
			break
		}
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_' {
			out.WriteRune(c)
		} else {
			out.WriteByte('_')
		}
	}
	if out.Len() == 0 {
		return "file"
	}
	return strings.TrimRight(strings.ReplaceAll(out.String(), "..", "_"), ".")
}
