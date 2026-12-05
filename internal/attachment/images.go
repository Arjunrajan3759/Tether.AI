package attachment

import (
	"encoding/base64"
	"fmt"
	"strings"
)

const DefaultMaxImageBytes int64 = 8 << 20
const DefaultMaxImagePixels int64 = 16 << 20
const MaxNormalizedImageBytes = 512 << 10
const MaxThumbnailBytes = 64 << 10
const MaxImagesPerTurn = 8

func IsImage(mime string) bool {
	return mime == "image/png" || mime == "image/jpeg" || mime == "image/gif" || mime == "image/webp"
}

func validJPEGDataURL(url string, maxBytes int) bool {
	const prefix = "data:image/jpeg;base64,"
	if !strings.HasPrefix(url, prefix) {
		return false
	}
	data := strings.TrimPrefix(url, prefix)
	if len(data) > base64.StdEncoding.EncodedLen(maxBytes) {
		return false
	}
	decoded, err := base64.StdEncoding.DecodeString(data)
	return err == nil && len(decoded) >= 3 && len(decoded) <= maxBytes && decoded[0] == 0xff && decoded[1] == 0xd8 && decoded[2] == 0xff
}

// ImagePlan never encodes raw files. Only worker-produced, byte-capped JPEG
// parts from a fresh ready snapshot can be forwarded, after server vision gating.
// Returned source notices share the existing text prompt budget.
func ImagePlan(files []Attachment, capable bool) ([]Attachment, []ContentPart, error) {
	result := make([]Attachment, len(files))
	copy(result, files)
	images := []ContentPart{}
	for i, a := range files {
		if a.Status != "ready" || !IsImage(a.Mime) {
			continue
		}
		parts := append([]ContentPart(nil), a.Extracted...)
		for _, part := range a.Extracted {
			if part.Type != "image_url" {
				continue
			}
			text := "Image omitted: the selected model does not support vision."
			if capable {
				if len(images) >= MaxImagesPerTurn {
					return nil, nil, &Error{"image_limit_exceeded", "at most eight images may be sent in one turn"}
				}
				if !validJPEGDataURL(part.ImageURL, MaxNormalizedImageBytes) {
					return nil, nil, fmt.Errorf("invalid prepared image content")
				}
				images = append(images, part)
				text = "Image supplied for visual inspection."
			}
			parts = append(parts, ContentPart{Type: "text", Text: text})
		}
		result[i].Extracted = parts
	}
	return result, images, nil
}
