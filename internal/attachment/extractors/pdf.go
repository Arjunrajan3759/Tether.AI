package extractors

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/tether-ai/tether/internal/attachment"
)

type PDF struct{}

func (PDF) Name() string                  { return "pdf" }
func (PDF) CanHandle(mime, _ string) bool { return mime == "application/pdf" }
func (PDF) Extract(ctx context.Context, file string, opts attachment.ExtractOptions) ([]attachment.ContentPart, error) {
	f, size, err := openBounded(ctx, file, opts)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return extractPDF(ctx, f, size, opts)
}

type pdfPage struct {
	dict      pdfDict
	resources any
}

func extractPDF(ctx context.Context, r io.ReaderAt, size int64, opts attachment.ExtractOptions) (parts []attachment.ContentPart, err error) {
	defer func() {
		if recover() != nil {
			parts = nil
			err = fmt.Errorf("malformed PDF")
		}
		if ctx.Err() != nil {
			parts = nil
			err = ctx.Err()
		}
	}()
	if size > opts.MaxFileBytes || opts.MaxPages <= 0 || opts.MaxPages > 1000 || opts.MaxTextBytes < 256 || opts.MaxTextBytes > 1<<20 {
		return nil, fmt.Errorf("invalid PDF extraction limits")
	}
	d, root, err := readPDF(ctx, r, size)
	if err != nil {
		return nil, err
	}
	catalog, err := d.resolve(root)
	if err != nil {
		return nil, err
	}
	catalogDict, ok := catalog.(pdfDict)
	if !ok {
		return nil, fmt.Errorf("invalid PDF catalog")
	}
	pages := []pdfPage{}
	visited := map[pdfRef]bool{}
	nodes := 0
	pageLimited := false
	var walk func(any, any, int) error
	walk = func(value, resources any, depth int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(pages) >= opts.MaxPages {
			pageLimited = true
			return nil
		}
		nodes++
		if depth > 64 || nodes > 4096 {
			return fmt.Errorf("PDF page-tree limit exceeded")
		}
		if ref, ok := value.(pdfRef); ok {
			if visited[ref] {
				return fmt.Errorf("cyclic PDF page tree")
			}
			visited[ref] = true
		}
		resolved, err := d.resolve(value)
		if err != nil {
			return err
		}
		dict, ok := resolved.(pdfDict)
		if !ok {
			return fmt.Errorf("invalid PDF page tree")
		}
		if dict["Resources"] != nil {
			resources = dict["Resources"]
		}
		if dict["Type"] == pdfName("Page") {
			pages = append(pages, pdfPage{dict, resources})
			return nil
		}
		if dict["Type"] != pdfName("Pages") {
			return fmt.Errorf("invalid PDF page type")
		}
		children, err := d.resolve(dict["Kids"])
		if err != nil {
			return err
		}
		kids, ok := children.([]any)
		if !ok {
			return fmt.Errorf("invalid PDF page children")
		}
		for _, child := range kids {
			if len(pages) >= opts.MaxPages {
				pageLimited = true
				break
			}
			if err = walk(child, resources, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if err = walk(catalogDict["Pages"], nil, 0); err != nil {
		return nil, err
	}
	remaining := opts.MaxTextBytes
	// Reserve a small fixed notice budget, so every emitted byte, including
	// page/byte truncation notices, is included in the per-file limit.
	noticeReserve := 128
	remaining -= noticeReserve
	truncated := false
	for pageIndex, page := range pages {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		text, limited, e := d.pageText(page, remaining)
		if e != nil {
			return nil, e
		}
		remaining -= len(text)
		parts = append(parts, attachment.ContentPart{Type: "text", Text: text, Meta: map[string]string{"page": strconv.Itoa(pageIndex + 1)}})
		if limited {
			truncated = true
			break
		}
	}
	notices := []string{}
	if pageLimited {
		notices = append(notices, fmt.Sprintf("[Truncated: only the first %d PDF pages were extracted.]", opts.MaxPages))
	}
	if truncated {
		notices = append(notices, "[Truncated: extracted text byte limit reached.]")
	}
	if len(notices) > 0 {
		parts = append(parts, attachment.ContentPart{Type: "text", Text: strings.Join(notices, "\n"), Meta: map[string]string{"notice": "true"}})
	}
	hasText := false
	for _, part := range parts {
		if part.Meta["notice"] != "true" && strings.TrimSpace(part.Text) != "" {
			hasText = true
		}
	}
	if !hasText {
		return nil, fmt.Errorf("PDF contains no extractable text; OCR is not available")
	}
	return parts, nil
}

func (d *pdfDocument) pageText(page pdfPage, limit int) (string, bool, error) {
	fonts := map[string]map[string]string{}
	resourceValue, err := d.resolve(page.resources)
	if err != nil {
		return "", false, err
	}
	if resources, ok := resourceValue.(pdfDict); ok {
		fontValue, e := d.resolve(resources["Font"])
		if e != nil {
			return "", false, e
		}
		if fontDict, ok := fontValue.(pdfDict); ok {
			if len(fontDict) > 256 {
				return "", false, fmt.Errorf("PDF font limit exceeded")
			}
			for name, value := range fontDict {
				if err := d.ctx.Err(); err != nil {
					return "", false, err
				}
				resolved, e := d.resolve(value)
				if e != nil {
					return "", false, e
				}
				font, ok := resolved.(pdfDict)
				if !ok {
					continue
				}
				if reference, ok := font["ToUnicode"].(pdfRef); ok {
					object, e := d.get(reference)
					if e != nil {
						return "", false, e
					}
					data, e := d.stream(object)
					if e != nil {
						return "", false, e
					}
					mapping, e := parseCMap(d.ctx, data)
					if e != nil {
						return "", false, e
					}
					fonts[name] = mapping
				} else if font["Subtype"] == pdfName("Type0") {
					return "", false, fmt.Errorf("PDF composite font has no supported Unicode mapping")
				}
			}
		}
	}
	content := page.dict["Contents"]
	contents := []any{content}
	if array, ok := content.([]any); ok {
		contents = array
	} else if ref, ok := content.(pdfRef); ok {
		object, e := d.get(ref)
		if e != nil {
			return "", false, e
		}
		if array, ok := object.value.([]any); ok {
			contents = array
		}
	}
	var output strings.Builder
	for _, reference := range contents {
		if reference == nil {
			continue
		}
		ref, ok := reference.(pdfRef)
		if !ok {
			return "", false, fmt.Errorf("invalid PDF page content reference")
		}
		object, e := d.get(ref)
		if e != nil {
			return "", false, e
		}
		data, e := d.stream(object)
		if e != nil {
			return "", false, e
		}
		p := d.parser(bytes.NewReader(data))
		operands := []any{}
		fontName := ""
		inText := false
		appendText := func(text string) bool {
			if len(text) > limit-output.Len() {
				budget := max(0, limit-output.Len())
				text = text[:budget]
				for !utf8.ValidString(text) && len(text) > 0 {
					text = text[:len(text)-1]
				}
				output.WriteString(text)
				return false
			}
			output.WriteString(text)
			return true
		}
		for {
			token, e := p.peek(0)
			if e == io.EOF {
				break
			}
			if e != nil {
				return "", false, e
			}
			if token.word == "" || token.word == "[" || token.word == "<<" {
				value, e := p.value(0)
				if e != nil {
					return "", false, e
				}
				operands = append(operands, value)
				if len(operands) > 4096 {
					return "", false, fmt.Errorf("PDF content operand limit exceeded")
				}
				continue
			}
			_, _ = p.next()
			last := func() any {
				if len(operands) == 0 {
					return nil
				}
				return operands[len(operands)-1]
			}
			switch token.word {
			case "BT":
				inText = true
			case "ET":
				inText = false
				if output.Len() > 0 && !appendText("\n") {
					return output.String(), true, nil
				}
			case "Tf":
				if len(operands) >= 2 {
					if name, ok := operands[len(operands)-2].(pdfName); ok {
						fontName = string(name)
					}
				}
			case "Tj", "'", "\"":
				if inText {
					if token.word != "Tj" && !appendText("\n") {
						return output.String(), true, nil
					}
					if text, ok := last().([]byte); ok {
						if !appendText(decodePDFText(d.ctx, text, fonts[fontName], max(0, limit-output.Len())+4)) {
							return output.String(), true, nil
						}
					}
				}
			case "TJ":
				if inText {
					if array, ok := last().([]any); ok {
						for _, item := range array {
							if text, ok := item.([]byte); ok {
								if !appendText(decodePDFText(d.ctx, text, fonts[fontName], max(0, limit-output.Len())+4)) {
									return output.String(), true, nil
								}
							} else if n, ok := item.(float64); ok && n < -100 {
								if !appendText(" ") {
									return output.String(), true, nil
								}
							}
						}
					}
				}
			case "T*", "Td", "TD":
				if inText && output.Len() > 0 {
					if !appendText("\n") {
						return output.String(), true, nil
					}
				}
			case "Do":
				// Image data is deliberately not resolved or decoded in text-only M2.
				// Form XObjects may contain text; handle them with the same limits.
				if name, ok := last().(pdfName); ok {
					if resources, ok := resourceValue.(pdfDict); ok {
						x, e := d.resolve(resources["XObject"])
						if e != nil {
							return "", false, e
						}
						if objects, ok := x.(pdfDict); ok {
							value, e := d.resolve(objects[string(name)])
							if e != nil {
								return "", false, e
							}
							if object, ok := value.(pdfDict); ok && object["Subtype"] == pdfName("Form") {
								if d.formDepth >= 16 {
									return "", false, fmt.Errorf("PDF form depth limit exceeded")
								}
								d.formDepth++
								res := object["Resources"]
								if res == nil {
									res = page.resources
								}
								text, limited, e := d.pageText(pdfPage{dict: pdfDict{"Contents": objects[string(name)]}, resources: res}, max(0, limit-output.Len()))
								d.formDepth--
								if e != nil {
									return "", false, e
								}
								if !appendText(text) || limited {
									return output.String(), true, nil
								}
							}
						}
					}
				}
			case "BI":
				return "", false, fmt.Errorf("PDF inline image content is not supported")
			}
			operands = operands[:0]
		}
	}
	return output.String(), false, nil
}

func parseCMap(ctx context.Context, data []byte) (map[string]string, error) {
	p := newPDFParser(ctx, bytes.NewReader(data))
	mapping := map[string]string{}
	previous := int64(-1)
	for {
		token, err := p.next()
		if err == io.EOF {
			return mapping, nil
		}
		if err != nil {
			return nil, err
		}
		if token.word != "beginbfchar" && token.word != "beginbfrange" {
			previous = number(token.value)
			continue
		}
		if previous < 0 || previous > 65536 {
			return nil, fmt.Errorf("PDF Unicode mapping limit exceeded")
		}
		for i := int64(0); i < previous; i++ {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			from, err := p.value(0)
			if err != nil {
				return nil, err
			}
			source, ok := from.([]byte)
			if !ok || len(source) == 0 || len(source) > 4 {
				return nil, fmt.Errorf("invalid PDF Unicode source")
			}
			if token.word == "beginbfchar" {
				value, err := p.value(0)
				if err != nil {
					return nil, err
				}
				target, ok := value.([]byte)
				if !ok || len(target) > 128 {
					return nil, fmt.Errorf("invalid PDF Unicode target")
				}
				mapping[string(source)] = utf16Text(ctx, target)
			} else {
				end, err := p.value(0)
				if err != nil {
					return nil, err
				}
				last, ok := end.([]byte)
				if !ok || len(last) != len(source) {
					return nil, fmt.Errorf("invalid PDF Unicode range")
				}
				toNumber := func(b []byte) uint32 {
					var n uint32
					for _, c := range b {
						n = n<<8 | uint32(c)
					}
					return n
				}
				firstN, lastN := toNumber(source), toNumber(last)
				if lastN < firstN || lastN-firstN > 65535 || len(mapping)+int(lastN-firstN+1) > 65536 {
					return nil, fmt.Errorf("PDF Unicode range limit exceeded")
				}
				dest, err := p.value(0)
				if err != nil {
					return nil, err
				}
				for n := firstN; n <= lastN; n++ {
					if err := ctx.Err(); err != nil {
						return nil, err
					}
					key := append([]byte(nil), source...)
					v := n
					for z := len(key) - 1; z >= 0; z-- {
						key[z] = byte(v)
						v >>= 8
					}
					var target []byte
					switch value := dest.(type) {
					case []any:
						if int(n-firstN) >= len(value) {
							return nil, fmt.Errorf("short PDF Unicode range")
						}
						target, _ = value[n-firstN].([]byte)
					case []byte:
						target = append([]byte(nil), value...)
						carry := n - firstN
						for z := len(target) - 1; z >= 0 && carry > 0; z-- {
							sum := uint32(target[z]) + carry
							target[z] = byte(sum)
							carry = sum >> 8
						}
					default:
						return nil, fmt.Errorf("invalid PDF Unicode range target")
					}
					if len(target) > 128 {
						return nil, fmt.Errorf("PDF Unicode target byte limit exceeded")
					}
					mapping[string(key)] = utf16Text(ctx, target)
					if n == lastN {
						break
					}
				}
			}
			if len(mapping) > 65536 {
				return nil, fmt.Errorf("PDF Unicode mapping limit exceeded")
			}
		}
		previous = -1
	}
}

func utf16Text(ctx context.Context, b []byte) string {
	if len(b)%2 != 0 {
		return "�"
	}
	words := make([]uint16, 0, len(b)/2)
	for i := 0; i < len(b); i += 2 {
		if ctx.Err() != nil {
			return ""
		}
		words = append(words, binary.BigEndian.Uint16(b[i:i+2]))
	}
	return string(utf16.Decode(words))
}
func decodePDFText(ctx context.Context, b []byte, mapping map[string]string, budget int) string {
	if len(b) >= 2 && b[0] == 0xfe && b[1] == 0xff {
		return utf16Text(ctx, b[2:])
	}
	if mapping != nil {
		var out strings.Builder
		for len(b) > 0 {
			if ctx.Err() != nil {
				return ""
			}
			if out.Len() > budget {
				break
			}
			matched := false
			for size := min(4, len(b)); size > 0; size-- {
				if text, ok := mapping[string(b[:size])]; ok {
					out.WriteString(text)
					b = b[size:]
					matched = true
					break
				}
			}
			if !matched {
				out.WriteRune('�')
				b = b[1:]
			}
		}
		return out.String()
	}
	const win1252 = "€�‚ƒ„…†‡ˆ‰Š‹Œ�Ž��‘’“”•–—˜™š›œ�žŸ"
	lookup := []rune(win1252)
	var out strings.Builder
	for _, c := range b {
		if ctx.Err() != nil {
			return ""
		}
		if out.Len() > budget {
			break
		}
		if c >= 128 && c < 160 {
			out.WriteRune(lookup[int(c)-128])
		} else {
			out.WriteRune(rune(c))
		}
	}
	return out.String()
}
