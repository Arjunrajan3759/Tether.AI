package extractors

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"math"
	"strconv"

	"github.com/tether-ai/tether/internal/attachment"
	_ "github.com/tether-ai/tether/internal/attachment/imagecodec/webp"
)

type Image struct{}

func (Image) Name() string                  { return "image" }
func (Image) CanHandle(mime, _ string) bool { return attachment.IsImage(mime) }

func (Image) Extract(ctx context.Context, file string, opts attachment.ExtractOptions) (parts []attachment.ContentPart, err error) {
	defer func() {
		if recover() != nil {
			parts = nil
			err = fmt.Errorf("malformed image")
		}
		if ctx.Err() != nil {
			parts = nil
			err = ctx.Err()
		}
	}()
	byteCap, pixelCap := opts.MaxImageBytes, opts.MaxImagePixels
	if byteCap == 0 {
		byteCap = attachment.DefaultMaxImageBytes
	}
	if pixelCap == 0 {
		pixelCap = attachment.DefaultMaxImagePixels
	}
	if byteCap < 1 || byteCap > attachment.DefaultMaxImageBytes || pixelCap < 1 || pixelCap > attachment.DefaultMaxImagePixels {
		return nil, fmt.Errorf("invalid image limits")
	}
	f, size, err := openBounded(ctx, file, opts)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if size > byteCap {
		return nil, fmt.Errorf("image encoded-byte limit exceeded")
	}
	raw, err := io.ReadAll(io.LimitReader(checkedReader{ctx, f}, byteCap+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > byteCap {
		return nil, fmt.Errorf("image encoded-byte limit exceeded")
	}
	if len(raw) >= 12 && string(raw[:4]) == "RIFF" && string(raw[8:12]) == "WEBP" {
		if err = checkWebP(ctx, raw, pixelCap); err != nil {
			return nil, err
		}
	}
	config, format, err := image.DecodeConfig(checkedReader{ctx, bytes.NewReader(raw)})
	if err != nil {
		return nil, fmt.Errorf("invalid image header")
	}
	if format != "png" && format != "jpeg" && format != "gif" && format != "webp" {
		return nil, fmt.Errorf("unsupported image format")
	}
	if err = checkImageSize(config.Width, config.Height, pixelCap); err != nil {
		return nil, err
	}
	decoded, _, err := image.Decode(checkedReader{ctx, bytes.NewReader(raw)})
	if err != nil {
		return nil, fmt.Errorf("invalid or unsupported image data")
	}
	canvas := image.Rect(0, 0, config.Width, config.Height)
	if format == "gif" && decoded.Bounds().In(canvas) {
		decoded = firstGIFCanvas{Image: decoded, canvas: canvas}
	}
	if decoded.Bounds().Dx() != config.Width || decoded.Bounds().Dy() != config.Height {
		return nil, fmt.Errorf("image dimensions do not match the validated header")
	}
	prepared, width, height, err := boundedJPEG(ctx, decoded, 1536, attachment.MaxNormalizedImageBytes, 80)
	if err != nil {
		return nil, err
	}
	thumb, _, _, err := boundedJPEG(ctx, decoded, 256, attachment.MaxThumbnailBytes, 70)
	if err != nil {
		return nil, err
	}
	url := func(b []byte) string { return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(b) }
	return []attachment.ContentPart{{Type: "image_url", ImageURL: url(prepared), Meta: map[string]string{
		"mime": "image/jpeg", "width": strconv.Itoa(width), "height": strconv.Itoa(height),
		"source_width": strconv.Itoa(config.Width), "source_height": strconv.Itoa(config.Height), "thumbnail": url(thumb),
	}}}, nil
}

type firstGIFCanvas struct {
	image.Image
	canvas image.Rectangle
}

func (m firstGIFCanvas) Bounds() image.Rectangle { return m.canvas }

func checkImageSize(width, height int, pixels int64) error {
	if width < 1 || height < 1 || width > 8192 || height > 8192 || int64(width)*int64(height) > pixels {
		return fmt.Errorf("image dimension/pixel limit exceeded")
	}
	return nil
}

// Inspect every WebP canvas/frame header before invoking a pixel decoder. This
// also rejects animation and mismatched canvas/frame dimensions, rather than
// trusting an extended container header that can differ from its VP8 payload.
func checkWebP(ctx context.Context, raw []byte, pixels int64) error {
	if len(raw) < 12 || int64(binary.LittleEndian.Uint32(raw[4:8]))+8 != int64(len(raw)) {
		return fmt.Errorf("invalid WebP container size")
	}
	canvasW, canvasH, frames, chunks := 0, 0, 0, 0
	for pos := 12; pos < len(raw); {
		if err := ctx.Err(); err != nil {
			return err
		}
		chunks++
		if chunks > 128 || pos+8 > len(raw) {
			return fmt.Errorf("WebP chunk limit or boundary exceeded")
		}
		length := int64(binary.LittleEndian.Uint32(raw[pos+4 : pos+8]))
		end := int64(pos) + 8 + length
		if end > int64(len(raw)) {
			return fmt.Errorf("truncated WebP chunk")
		}
		kind := string(raw[pos : pos+4])
		data := raw[pos+8 : int(end)]
		switch kind {
		case "VP8X":
			if len(data) != 10 || canvasW != 0 || data[0]&2 != 0 {
				return fmt.Errorf("animated or invalid WebP image is not supported")
			}
			canvasW = 1 + int(data[4]) + (int(data[5]) << 8) + (int(data[6]) << 16)
			canvasH = 1 + int(data[7]) + (int(data[8]) << 8) + (int(data[9]) << 16)
			if err := checkImageSize(canvasW, canvasH, pixels); err != nil {
				return err
			}
		case "VP8 ", "VP8L":
			frames++
			if frames > 1 {
				return fmt.Errorf("multiple WebP frames are not supported")
			}
			var header [12]byte
			copy(header[:], "RIFF")
			binary.LittleEndian.PutUint32(header[4:8], uint32(length+12))
			copy(header[8:], "WEBP")
			frame, _, err := image.DecodeConfig(checkedReader{ctx, io.MultiReader(bytes.NewReader(header[:]), bytes.NewReader(raw[pos:int(end)]))})
			if err != nil {
				return fmt.Errorf("invalid WebP frame header")
			}
			if err = checkImageSize(frame.Width, frame.Height, pixels); err != nil {
				return err
			}
			if canvasW != 0 && (canvasW != frame.Width || canvasH != frame.Height) {
				return fmt.Errorf("WebP canvas/frame dimensions mismatch")
			}
		case "ANIM", "ANMF":
			return fmt.Errorf("animated WebP is not supported")
		}
		pos = int(end + length%2)
		if pos > len(raw) {
			return fmt.Errorf("invalid WebP padding")
		}
	}
	if frames != 1 {
		return fmt.Errorf("WebP frame is missing")
	}
	return nil
}

var errImageOutputLimit = errors.New("image output byte limit exceeded")

type imageWriter struct {
	ctx    context.Context
	buffer bytes.Buffer
	limit  int
}

func (w *imageWriter) Bytes() []byte { return w.buffer.Bytes() }
func (w *imageWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	if len(p) > w.limit-w.buffer.Len() {
		return 0, errImageOutputLimit
	}
	return w.buffer.Write(p)
}

func boundedJPEG(ctx context.Context, src image.Image, edge, limit, quality int) ([]byte, int, int, error) {
	for edge >= 1 {
		if err := ctx.Err(); err != nil {
			return nil, 0, 0, err
		}
		bounds := src.Bounds()
		width, height := bounds.Dx(), bounds.Dy()
		if max(width, height) > edge {
			ratio := float64(edge) / float64(max(width, height))
			width = max(1, int(float64(width)*ratio))
			height = max(1, int(float64(height)*ratio))
		}
		resized, err := resizeImage(ctx, src, width, height)
		if err != nil {
			return nil, 0, 0, err
		}
		out := &imageWriter{ctx: ctx, limit: limit}
		err = jpeg.Encode(out, resized, &jpeg.Options{Quality: quality})
		if err == nil {
			return out.Bytes(), width, height, nil
		}
		if !errors.Is(err, errImageOutputLimit) {
			return nil, 0, 0, err
		}
		edge /= 2
	}
	return nil, 0, 0, errImageOutputLimit
}

// Bilinear resampling checks cancellation per row and during wide rows. Alpha
// is composited onto white; source metadata and additional GIF frames are dropped.
func resizeImage(ctx context.Context, src image.Image, width, height int) (*image.RGBA, error) {
	out := image.NewRGBA(image.Rect(0, 0, width, height))
	bounds := src.Bounds()
	for y := 0; y < height; y++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		fy := (float64(y)+.5)*float64(bounds.Dy())/float64(height) - .5
		fy = max(0, fy)
		y0 := int(math.Floor(fy))
		y1 := min(y0+1, bounds.Dy()-1)
		wy := fy - float64(y0)
		for x := 0; x < width; x++ {
			if x%256 == 0 {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
			}
			fx := (float64(x)+.5)*float64(bounds.Dx())/float64(width) - .5
			fx = max(0, fx)
			x0 := int(math.Floor(fx))
			x1 := min(x0+1, bounds.Dx()-1)
			wx := fx - float64(x0)
			coordinates := [4][2]int{{x0, y0}, {x1, y0}, {x0, y1}, {x1, y1}}
			weights := [4]float64{(1 - wx) * (1 - wy), wx * (1 - wy), (1 - wx) * wy, wx * wy}
			var red, green, blue float64
			for i, point := range coordinates {
				r, g, b, a := src.At(bounds.Min.X+point[0], bounds.Min.Y+point[1]).RGBA()
				red += float64(r+65535-a) * weights[i]
				green += float64(g+65535-a) * weights[i]
				blue += float64(b+65535-a) * weights[i]
			}
			offset := out.PixOffset(x, y)
			out.Pix[offset] = uint8(min(255, math.Round(red/257)))
			out.Pix[offset+1] = uint8(min(255, math.Round(green/257)))
			out.Pix[offset+2] = uint8(min(255, math.Round(blue/257)))
			out.Pix[offset+3] = 255
		}
	}
	return out, nil
}
