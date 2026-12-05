package extractors

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"

	"github.com/tether-ai/tether/internal/attachment"
)

func imageFixture(t *testing.T, format string) []byte {
	t.Helper()
	src := image.NewNRGBA(image.Rect(0, 0, 16, 12))
	for y := 0; y < 12; y++ {
		for x := 0; x < 16; x++ {
			src.SetNRGBA(x, y, color.NRGBA{R: 220, G: uint8(x * 8), B: 40, A: 255})
		}
	}
	var out bytes.Buffer
	var err error
	switch format {
	case "png":
		err = png.Encode(&out, src)
	case "jpeg":
		err = jpeg.Encode(&out, src, nil)
	case "gif":
		err = gif.Encode(&out, src, nil)
	case "webp":
		data, e := base64.StdEncoding.DecodeString("UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==")
		if e != nil {
			t.Fatal(e)
		}
		return data
	}
	if err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestM3ImageFormatsBecomeCappedJPEGAndThumbnail(t *testing.T) {
	for _, format := range []string{"png", "jpeg", "gif", "webp"} {
		t.Run(format, func(t *testing.T) {
			parts, err := extractFile(t, Image{}, imageFixture(t, format), options())
			if err != nil {
				t.Fatal(err)
			}
			if len(parts) != 1 || parts[0].Type != "image_url" {
				t.Fatalf("parts=%+v", parts)
			}
			for _, tc := range []struct {
				url       string
				cap, edge int
			}{{parts[0].ImageURL, attachment.MaxNormalizedImageBytes, 1536}, {parts[0].Meta["thumbnail"], attachment.MaxThumbnailBytes, 256}} {
				if !strings.HasPrefix(tc.url, "data:image/jpeg;base64,") {
					t.Fatal("uncontrolled image URL")
				}
				data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(tc.url, "data:image/jpeg;base64,"))
				if err != nil || len(data) > tc.cap {
					t.Fatalf("JPEG size=%d %v", len(data), err)
				}
				config, err := jpeg.DecodeConfig(bytes.NewReader(data))
				if err != nil || max(config.Width, config.Height) > tc.edge {
					t.Fatalf("prepared config=%+v %v", config, err)
				}
			}
		})
	}
}

func TestM3ImageDownscalingAndByteBounds(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 2560, 1024))
	state := uint32(1)
	for i := 0; i < len(src.Pix); i += 4 {
		for j := 0; j < 3; j++ {
			state = 1664525*state + 1013904223
			src.Pix[i+j] = byte(state >> 24)
		}
		src.Pix[i+3] = 255
	}
	var raw bytes.Buffer
	if err := png.Encode(&raw, src); err != nil {
		t.Fatal(err)
	}
	parts, err := extractFile(t, Image{}, raw.Bytes(), options())
	if err != nil {
		t.Fatal(err)
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(parts[0].ImageURL, "data:image/jpeg;base64,"))
	if err != nil || len(data) > attachment.MaxNormalizedImageBytes {
		t.Fatalf("normalized bytes=%d %v", len(data), err)
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width >= 2560 || config.Height >= 1024 {
		t.Fatalf("did not downscale: %+v %v", config, err)
	}
	opts := options()
	opts.MaxImageBytes = 64
	if _, err = extractFile(t, Image{}, imageFixture(t, "jpeg"), opts); err == nil || !strings.Contains(err.Error(), "encoded-byte") {
		t.Fatalf("image input byte cap bypassed: %v", err)
	}
}

func hugePNGHeader(width, height uint32) []byte {
	data := append([]byte(nil), []byte("\x89PNG\r\n\x1a\n")...)
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], 13)
	data = append(data, length[:]...)
	chunk := make([]byte, 17)
	copy(chunk, "IHDR")
	binary.BigEndian.PutUint32(chunk[4:8], width)
	binary.BigEndian.PutUint32(chunk[8:12], height)
	chunk[12] = 8
	chunk[13] = 2
	data = append(data, chunk...)
	binary.BigEndian.PutUint32(length[:], crc32.ChecksumIEEE(chunk))
	return append(data, length[:]...)
}

func TestM3ImagePixelCapsAndMalformedInputs(t *testing.T) {
	for _, raw := range [][]byte{hugePNGHeader(8193, 1), hugePNGHeader(8192, 8192)} {
		if _, err := extractFile(t, Image{}, raw, options()); err == nil || !strings.Contains(err.Error(), "dimension/pixel") {
			t.Fatalf("pixel cap bypassed: %v", err)
		}
	}
	for _, raw := range [][]byte{[]byte("\x89PNG\r\n\x1a\ninvalid"), []byte("GIF89a"), []byte("RIFF\x00\x00\x00\x00WEBP"), {255, 216, 255, 217}} {
		if _, err := extractFile(t, Image{}, raw, options()); err == nil {
			t.Fatal("malformed image accepted")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := resizeImage(ctx, image.NewRGBA(image.Rect(0, 0, 8, 8)), 4, 4); !errors.Is(err, context.Canceled) {
		t.Fatalf("resize ignored cancellation: %v", err)
	}
}

func TestTransparentPixelsAreCompositedWhite(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	out, err := resizeImage(context.Background(), src, 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	r, g, b, a := out.At(0, 0).RGBA()
	if r != 65535 || g != 65535 || b != 65535 || a != 65535 {
		t.Fatalf("transparent composite=%v", out.At(0, 0))
	}
}

func TestGIFFirstFrameMayOccupyPartOfCanvas(t *testing.T) {
	frame := image.NewPaletted(image.Rect(2, 3, 6, 7), color.Palette{color.RGBA{R: 255, A: 255}})
	var raw bytes.Buffer
	if err := gif.EncodeAll(&raw, &gif.GIF{Image: []*image.Paletted{frame}, Delay: []int{0}, Config: image.Config{Width: 10, Height: 12, ColorModel: frame.Palette}}); err != nil {
		t.Fatal(err)
	}
	parts, err := extractFile(t, Image{}, raw.Bytes(), options())
	if err != nil {
		t.Fatal(err)
	}
	if parts[0].Meta["width"] != "10" || parts[0].Meta["height"] != "12" {
		t.Fatalf("GIF canvas=%v", parts[0].Meta)
	}
}

func FuzzBoundedImage(f *testing.F) {
	f.Add([]byte("RIFF\x00\x00\x00\x00WEBP"))
	f.Add(hugePNGHeader(100000, 100000))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 65536 {
			return
		}
		if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
			_ = checkWebP(context.Background(), data, 1024)
		}
	})
}
