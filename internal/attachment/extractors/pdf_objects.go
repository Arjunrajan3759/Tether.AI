package extractors

// A bounded, lazy PDF object reader. Only cross-reference metadata and selected
// page resources/streams are read. It never scans the whole file for text or
// resolves actions, URLs, embedded files or images.
import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"encoding/ascii85"
	"encoding/hex"
	"fmt"
	"io"
	"strconv"
	"strings"
)

const pdfStreamLimit = 2 << 20
const pdfInflatedLimit = 8 << 20
const pdfObjectLimit = 100000

type pdfName string
type pdfRef struct{ id, generation int }
type pdfDict map[string]any
type pdfLocation struct {
	offset           int64
	container, index int
}
type pdfObject struct {
	value          any
	offset, length int64
}
type pdfToken struct {
	value any
	word  string
}

type pdfParser struct {
	ctx    context.Context
	r      *bufio.Reader
	pos    int64
	used   int
	look   []pdfToken
	budget *pdfBudget
}

type pdfBudget struct {
	bytes  int64
	tokens int
}

func newPDFParser(ctx context.Context, r io.Reader) *pdfParser {
	return &pdfParser{ctx: ctx, r: bufio.NewReaderSize(r, 256)}
}
func (p *pdfParser) read() (byte, error) {
	if err := p.ctx.Err(); err != nil {
		return 0, err
	}
	if p.pos > pdfStreamLimit {
		return 0, fmt.Errorf("PDF object byte limit exceeded")
	}
	c, err := p.r.ReadByte()
	if err == nil {
		p.pos++
		if p.budget != nil {
			p.budget.bytes++
			if p.budget.bytes > 16<<20 {
				return 0, fmt.Errorf("PDF syntax byte limit exceeded")
			}
		}
	}
	return c, err
}
func (p *pdfParser) unread()   { _ = p.r.UnreadByte(); p.pos-- }
func pdfSpace(c byte) bool     { return c == 0 || c == 9 || c == 10 || c == 12 || c == 13 || c == 32 }
func pdfDelimiter(c byte) bool { return pdfSpace(c) || strings.ContainsRune("()<>[]{}/%", rune(c)) }

func (p *pdfParser) lex() (pdfToken, error) {
	p.used++
	if p.budget != nil {
		p.budget.tokens++
		if p.budget.tokens > 250000 {
			return pdfToken{}, fmt.Errorf("PDF total token limit exceeded")
		}
	}
	if p.used > pdfObjectLimit {
		return pdfToken{}, fmt.Errorf("PDF token limit exceeded")
	}
	var c byte
	var err error
	for {
		c, err = p.read()
		if err != nil {
			return pdfToken{}, err
		}
		if pdfSpace(c) {
			continue
		}
		if c == '%' {
			for {
				c, err = p.read()
				if err != nil {
					return pdfToken{}, err
				}
				if c == '\n' || c == '\r' {
					break
				}
			}
			continue
		}
		break
	}
	if c == '(' {
		var b bytes.Buffer
		depth := 1
		for depth > 0 {
			if b.Len() > 65536 {
				return pdfToken{}, fmt.Errorf("PDF string byte limit exceeded")
			}
			c, err = p.read()
			if err != nil {
				return pdfToken{}, fmt.Errorf("unterminated PDF string")
			}
			if c == '\\' {
				c, err = p.read()
				if err != nil {
					return pdfToken{}, err
				}
				switch c {
				case 'n':
					c = '\n'
				case 'r':
					c = '\r'
				case 't':
					c = '\t'
				case 'b':
					c = '\b'
				case 'f':
					c = '\f'
				case '\n':
					continue
				case '\r':
					next, e := p.read()
					if e == nil && next != '\n' {
						p.unread()
					}
					continue
				default:
					if c >= '0' && c <= '7' {
						v := int(c - '0')
						for j := 0; j < 2; j++ {
							next, e := p.read()
							if e != nil {
								break
							}
							if next < '0' || next > '7' {
								p.unread()
								break
							}
							v = v*8 + int(next-'0')
						}
						c = byte(v)
					}
				}
			} else if c == '(' {
				depth++
				if depth > 64 {
					return pdfToken{}, fmt.Errorf("PDF nesting limit exceeded")
				}
			} else if c == ')' {
				depth--
				if depth == 0 {
					break
				}
			}
			b.WriteByte(c)
		}
		return pdfToken{value: b.Bytes()}, nil
	}
	if c == '<' {
		next, e := p.read()
		if e != nil {
			return pdfToken{}, e
		}
		if next == '<' {
			return pdfToken{word: "<<"}, nil
		}
		p.unread()
		var b bytes.Buffer
		for {
			c, err = p.read()
			if err != nil {
				return pdfToken{}, fmt.Errorf("unterminated PDF hex string")
			}
			if c == '>' {
				break
			}
			if !pdfSpace(c) {
				b.WriteByte(c)
			}
			if b.Len() > 131072 {
				return pdfToken{}, fmt.Errorf("PDF string byte limit exceeded")
			}
		}
		if b.Len()%2 != 0 {
			b.WriteByte('0')
		}
		decoded, err := hex.DecodeString(b.String())
		return pdfToken{value: decoded}, err
	}
	if c == '>' {
		next, e := p.read()
		if e != nil || next != '>' {
			return pdfToken{}, fmt.Errorf("invalid PDF dictionary")
		}
		return pdfToken{word: ">>"}, nil
	}
	if c == '[' || c == ']' {
		return pdfToken{word: string(c)}, nil
	}
	name := c == '/'
	var b bytes.Buffer
	if !name {
		b.WriteByte(c)
	}
	for {
		c, err = p.read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return pdfToken{}, err
		}
		if pdfDelimiter(c) {
			p.unread()
			break
		}
		b.WriteByte(c)
		if b.Len() > 65536 {
			return pdfToken{}, fmt.Errorf("PDF token byte limit exceeded")
		}
	}
	word := b.String()
	if name {
		var decoded strings.Builder
		for i := 0; i < len(word); i++ {
			if word[i] == '#' && i+2 < len(word) {
				v, e := strconv.ParseUint(word[i+1:i+3], 16, 8)
				if e != nil {
					return pdfToken{}, e
				}
				decoded.WriteByte(byte(v))
				i += 2
			} else {
				decoded.WriteByte(word[i])
			}
		}
		return pdfToken{value: pdfName(decoded.String())}, nil
	}
	if number, e := strconv.ParseFloat(word, 64); e == nil {
		return pdfToken{value: number}, nil
	}
	return pdfToken{word: word}, nil
}

func (p *pdfParser) peek(n int) (pdfToken, error) {
	for len(p.look) <= n {
		token, err := p.lex()
		if err != nil {
			return pdfToken{}, err
		}
		p.look = append(p.look, token)
	}
	return p.look[n], nil
}
func (p *pdfParser) next() (pdfToken, error) {
	if len(p.look) > 0 {
		token := p.look[0]
		p.look = p.look[1:]
		return token, nil
	}
	return p.lex()
}
func (p *pdfParser) value(depth int) (any, error) {
	if depth > 64 {
		return nil, fmt.Errorf("PDF nesting limit exceeded")
	}
	token, err := p.next()
	if err != nil {
		return nil, err
	}
	switch token.word {
	case "<<":
		dict := pdfDict{}
		for {
			next, e := p.peek(0)
			if e != nil {
				return nil, e
			}
			if next.word == ">>" {
				_, _ = p.next()
				return dict, nil
			}
			key, e := p.next()
			if e != nil {
				return nil, e
			}
			name, ok := key.value.(pdfName)
			if !ok {
				return nil, fmt.Errorf("invalid PDF dictionary key")
			}
			value, e := p.value(depth + 1)
			if e != nil {
				return nil, e
			}
			dict[string(name)] = value
			if len(dict) > 4096 {
				return nil, fmt.Errorf("PDF dictionary limit exceeded")
			}
		}
	case "[":
		array := []any{}
		for {
			next, e := p.peek(0)
			if e != nil {
				return nil, e
			}
			if next.word == "]" {
				_, _ = p.next()
				return array, nil
			}
			value, e := p.value(depth + 1)
			if e != nil {
				return nil, e
			}
			array = append(array, value)
			if len(array) > pdfObjectLimit {
				return nil, fmt.Errorf("PDF array limit exceeded")
			}
		}
	case "null":
		return nil, nil
	case "true":
		return true, nil
	case "false":
		return false, nil
	case "":
		if number, ok := token.value.(float64); ok && number >= 0 && number <= pdfObjectLimit && number == float64(int(number)) {
			next, e := p.peek(0)
			if e == nil {
				if generation, ok := next.value.(float64); ok && generation >= 0 && generation <= 65535 {
					third, e := p.peek(1)
					if e == nil && third.word == "R" {
						_, _ = p.next()
						_, _ = p.next()
						return pdfRef{int(number), int(generation)}, nil
					}
				}
			}
		}
		return token.value, nil
	default:
		return nil, fmt.Errorf("unsupported PDF object token %q", token.word)
	}
}

func number(v any) int64 {
	n, ok := v.(float64)
	if !ok || n < 0 || n > 1<<50 || n != float64(int64(n)) {
		return -1
	}
	return int64(n)
}

type pdfDocument struct {
	ctx             context.Context
	r               io.ReaderAt
	size            int64
	xref            map[int]pdfLocation
	cache           map[int]pdfObject
	resolving       map[int]bool
	reads, inflated int64
	formDepth       int
	syntax          pdfBudget
}

func (d *pdfDocument) parser(r io.Reader) *pdfParser {
	p := newPDFParser(d.ctx, r)
	p.budget = &d.syntax
	return p
}

func (d *pdfDocument) section(offset, length int64) (io.Reader, error) {
	if err := d.ctx.Err(); err != nil {
		return nil, err
	}
	if offset < 0 || length < 0 || offset > d.size || length > d.size-offset {
		return nil, fmt.Errorf("invalid PDF object offset")
	}
	return checkedReader{d.ctx, io.NewSectionReader(d.r, offset, length)}, nil
}

func (d *pdfDocument) objectAt(offset int64) (pdfObject, error) {
	r, err := d.section(offset, d.size-offset)
	if err != nil {
		return pdfObject{}, err
	}
	p := d.parser(r)
	id, e1 := p.next()
	gen, e2 := p.next()
	kind, e3 := p.next()
	if e1 != nil || e2 != nil || e3 != nil || number(id.value) < 0 || number(gen.value) < 0 || kind.word != "obj" {
		return pdfObject{}, fmt.Errorf("invalid PDF object header")
	}
	value, err := p.value(0)
	if err != nil {
		return pdfObject{}, err
	}
	object := pdfObject{value: value}
	next, err := p.next()
	if err != nil {
		return object, err
	}
	if next.word == "stream" {
		c, err := p.read()
		if err != nil {
			return object, err
		}
		if c == '\r' {
			c, err = p.read()
			if err == nil && c != '\n' {
				p.unread()
			}
		} else if c != '\n' {
			return object, fmt.Errorf("invalid PDF stream delimiter")
		}
		dict, ok := value.(pdfDict)
		if !ok {
			return object, fmt.Errorf("invalid PDF stream dictionary")
		}
		length, err := d.resolve(dict["Length"])
		if err != nil {
			return object, err
		}
		object.offset = offset + p.pos
		object.length = number(length)
		if object.length < 0 || object.offset > d.size || object.length > d.size-object.offset {
			return object, fmt.Errorf("invalid PDF stream length")
		}
	} else if next.word != "endobj" {
		return object, fmt.Errorf("invalid PDF object terminator")
	}
	return object, nil
}

func (d *pdfDocument) get(ref pdfRef) (pdfObject, error) {
	if err := d.ctx.Err(); err != nil {
		return pdfObject{}, err
	}
	if object, ok := d.cache[ref.id]; ok {
		return object, nil
	}
	if d.resolving[ref.id] || len(d.resolving) > 64 {
		return pdfObject{}, fmt.Errorf("cyclic PDF object reference")
	}
	location, ok := d.xref[ref.id]
	if !ok {
		return pdfObject{}, fmt.Errorf("missing PDF object")
	}
	d.resolving[ref.id] = true
	defer delete(d.resolving, ref.id)
	var object pdfObject
	var err error
	if location.container == 0 {
		object, err = d.objectAt(location.offset)
	} else {
		container, e := d.get(pdfRef{id: location.container})
		if e != nil {
			return object, e
		}
		dict, ok := container.value.(pdfDict)
		if !ok {
			return object, fmt.Errorf("invalid PDF object stream")
		}
		count, first := number(dict["N"]), number(dict["First"])
		if count < 0 || count > 4096 || first < 0 || first > pdfStreamLimit || int64(location.index) >= count {
			return object, fmt.Errorf("PDF object stream limit exceeded")
		}
		data, e := d.stream(container)
		if e != nil {
			return object, e
		}
		if first > int64(len(data)) {
			return object, fmt.Errorf("invalid PDF object stream offset")
		}
		p := d.parser(bytes.NewReader(data[:first]))
		target := int64(-1)
		for i := int64(0); i < count; i++ {
			a, e := p.next()
			if e != nil {
				return object, e
			}
			b, e := p.next()
			if e != nil {
				return object, e
			}
			if i == int64(location.index) && number(a.value) == int64(ref.id) {
				target = number(b.value)
			}
		}
		if target < 0 || first+target >= int64(len(data)) {
			return object, fmt.Errorf("invalid PDF compressed object offset")
		}
		object.value, err = d.parser(bytes.NewReader(data[first+target:])).value(0)
	}
	if err == nil && len(d.cache) < 2048 {
		d.cache[ref.id] = object
	}
	return object, err
}

func (d *pdfDocument) resolve(v any) (any, error) {
	for depth := 0; depth < 64; depth++ {
		ref, ok := v.(pdfRef)
		if !ok {
			return v, nil
		}
		object, err := d.get(ref)
		if err != nil {
			return nil, err
		}
		v = object.value
	}
	return nil, fmt.Errorf("PDF reference depth limit exceeded")
}

func (d *pdfDocument) stream(object pdfObject) ([]byte, error) {
	if object.length > pdfStreamLimit {
		return nil, fmt.Errorf("PDF stream byte limit exceeded")
	}
	if object.length <= 0 {
		return nil, nil
	}
	r, err := d.section(object.offset, object.length)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	dict, ok := object.value.(pdfDict)
	if !ok {
		return nil, fmt.Errorf("invalid PDF stream")
	}
	filters, err := d.resolve(dict["Filter"])
	if err != nil {
		return nil, err
	}
	list := []any{}
	if filters != nil {
		if array, ok := filters.([]any); ok {
			list = array
		} else {
			list = []any{filters}
		}
	}
	if len(list) > 3 {
		return nil, fmt.Errorf("PDF filter chain limit exceeded")
	}
	for _, filter := range list {
		var decoder io.Reader
		var closeDecoder io.Closer
		switch filter {
		case pdfName("FlateDecode"), pdfName("Fl"):
			z, e := zlib.NewReader(bytes.NewReader(data))
			if e != nil {
				return nil, e
			}
			decoder = z
			closeDecoder = z
		case pdfName("ASCII85Decode"), pdfName("A85"):
			data = bytes.TrimSpace(data)
			data = bytes.TrimSuffix(data, []byte("~>"))
			decoder = ascii85.NewDecoder(bytes.NewReader(data))
		case pdfName("ASCIIHexDecode"), pdfName("AHx"):
			data = bytes.TrimSuffix(bytes.TrimSpace(data), []byte(">"))
			clean := bytes.Map(func(r rune) rune {
				if pdfSpace(byte(r)) {
					return -1
				}
				return r
			}, data)
			if len(clean)%2 != 0 {
				clean = append(clean, '0')
			}
			decoder = hex.NewDecoder(bytes.NewReader(clean))
		default:
			return nil, fmt.Errorf("unsupported PDF stream filter")
		}
		data, err = io.ReadAll(io.LimitReader(checkedReader{d.ctx, decoder}, pdfStreamLimit+1))
		if closeDecoder != nil {
			_ = closeDecoder.Close()
		}
		if err != nil {
			return nil, err
		}
		if len(data) > pdfStreamLimit {
			return nil, fmt.Errorf("PDF decompression byte limit exceeded")
		}
		d.inflated += int64(len(data))
		if d.inflated > pdfInflatedLimit {
			return nil, fmt.Errorf("PDF total decompression limit exceeded")
		}
	}
	params, err := d.resolve(dict["DecodeParms"])
	if err != nil {
		return nil, err
	}
	if array, ok := params.([]any); ok {
		if len(array) != 1 {
			return nil, fmt.Errorf("unsupported PDF decode parameters")
		}
		params = array[0]
	}
	if params, ok := params.(pdfDict); ok && number(params["Predictor"]) > 1 {
		predictor := number(params["Predictor"])
		columns := number(params["Columns"])
		if columns < 0 {
			columns = 1
		}
		colors := number(params["Colors"])
		if colors < 0 {
			colors = 1
		}
		bits := number(params["BitsPerComponent"])
		if bits < 0 {
			bits = 8
		}
		if predictor < 10 || predictor > 15 || bits != 8 || columns < 1 || columns > 65536 || colors < 1 || colors > 4 {
			return nil, fmt.Errorf("unsupported PDF stream predictor")
		}
		width := int(columns * colors)
		bpp := int(colors)
		if len(data)%(width+1) != 0 {
			return nil, fmt.Errorf("invalid PDF predictor rows")
		}
		out := make([]byte, 0, len(data))
		previous := make([]byte, width)
		for offset := 0; offset < len(data); offset += width + 1 {
			if err := d.ctx.Err(); err != nil {
				return nil, err
			}
			row := append([]byte(nil), data[offset+1:offset+width+1]...)
			filter := data[offset]
			for i := range row {
				left, up, corner := byte(0), previous[i], byte(0)
				if i >= bpp {
					left = row[i-bpp]
					corner = previous[i-bpp]
				}
				switch filter {
				case 0:
				case 1:
					row[i] += left
				case 2:
					row[i] += up
				case 3:
					row[i] += byte((int(left) + int(up)) / 2)
				case 4:
					row[i] += paeth(left, up, corner)
				default:
					return nil, fmt.Errorf("invalid PDF predictor")
				}
			}
			out = append(out, row...)
			previous = row
		}
		data = out
	}
	d.reads += int64(len(data))
	if d.reads > pdfInflatedLimit {
		return nil, fmt.Errorf("PDF content byte limit exceeded")
	}
	return data, nil
}

func paeth(a, b, c byte) byte {
	p := int(a) + int(b) - int(c)
	abs := func(n int) int {
		if n < 0 {
			return -n
		}
		return n
	}
	pa, pb, pc := abs(p-int(a)), abs(p-int(b)), abs(p-int(c))
	if pa <= pb && pa <= pc {
		return a
	}
	if pb <= pc {
		return b
	}
	return c
}

func readPDF(ctx context.Context, r io.ReaderAt, size int64) (*pdfDocument, any, error) {
	d := &pdfDocument{ctx: ctx, r: r, size: size, xref: map[int]pdfLocation{}, cache: map[int]pdfObject{}, resolving: map[int]bool{}}
	if size < 20 {
		return nil, nil, fmt.Errorf("invalid PDF file")
	}
	tailLength := min(size, int64(4096))
	tail := make([]byte, tailLength)
	if _, err := r.ReadAt(tail, size-tailLength); err != nil {
		return nil, nil, err
	}
	index := bytes.LastIndex(tail, []byte("startxref"))
	if index < 0 {
		return nil, nil, fmt.Errorf("missing PDF cross-reference table")
	}
	fields := bytes.Fields(tail[index+9:])
	if len(fields) == 0 {
		return nil, nil, fmt.Errorf("invalid PDF cross-reference offset")
	}
	offset, err := strconv.ParseInt(string(fields[0]), 10, 64)
	if err != nil {
		return nil, nil, err
	}
	visited := map[int64]bool{}
	var root any
	for revision := 0; revision < 32; revision++ {
		if visited[offset] {
			return nil, nil, fmt.Errorf("cyclic PDF cross-reference")
		}
		visited[offset] = true
		source, err := d.section(offset, size-offset)
		if err != nil {
			return nil, nil, err
		}
		p := d.parser(source)
		token, err := p.next()
		if err != nil {
			return nil, nil, err
		}
		var trailer pdfDict
		if token.word == "xref" {
			for {
				token, err = p.next()
				if err != nil {
					return nil, nil, err
				}
				if token.word == "trailer" {
					value, e := p.value(0)
					if e != nil {
						return nil, nil, e
					}
					trailer, _ = value.(pdfDict)
					break
				}
				first := number(token.value)
				countToken, e := p.next()
				if e != nil {
					return nil, nil, e
				}
				count := number(countToken.value)
				if first < 0 || count < 0 || first+count > pdfObjectLimit {
					return nil, nil, fmt.Errorf("PDF cross-reference object limit exceeded")
				}
				for i := int64(0); i < count; i++ {
					off, e := p.next()
					if e != nil {
						return nil, nil, e
					}
					_, e = p.next()
					if e != nil {
						return nil, nil, e
					}
					used, e := p.next()
					if e != nil {
						return nil, nil, e
					}
					id := int(first + i)
					if _, exists := d.xref[id]; !exists && used.word == "f" {
						d.xref[id] = pdfLocation{offset: -1}
					}
					if _, exists := d.xref[id]; !exists && used.word == "n" {
						position := number(off.value)
						if position < 0 || position >= size {
							return nil, nil, fmt.Errorf("invalid PDF object position")
						}
						d.xref[id] = pdfLocation{offset: position}
					}
				}
			}
		} else {
			object, e := d.objectAt(offset)
			if e != nil {
				return nil, nil, e
			}
			trailer, _ = object.value.(pdfDict)
			if trailer == nil || trailer["Type"] != pdfName("XRef") {
				return nil, nil, fmt.Errorf("invalid PDF cross-reference stream")
			}
			data, e := d.stream(object)
			if e != nil {
				return nil, nil, e
			}
			widths, ok := trailer["W"].([]any)
			if !ok || len(widths) != 3 {
				return nil, nil, fmt.Errorf("invalid PDF cross-reference widths")
			}
			w := [3]int{}
			stride := 0
			for i, v := range widths {
				width := number(v)
				if width < 0 || width > 8 {
					return nil, nil, fmt.Errorf("invalid PDF cross-reference width")
				}
				w[i] = int(width)
				stride += w[i]
			}
			if stride == 0 {
				return nil, nil, fmt.Errorf("empty PDF cross-reference stream")
			}
			indexes, ok := trailer["Index"].([]any)
			if !ok {
				indexes = []any{float64(0), trailer["Size"]}
			}
			if len(indexes)%2 != 0 {
				return nil, nil, fmt.Errorf("invalid PDF cross-reference index")
			}
			position := 0
			for j := 0; j < len(indexes); j += 2 {
				first, count := number(indexes[j]), number(indexes[j+1])
				if first < 0 || count < 0 || first+count > pdfObjectLimit {
					return nil, nil, fmt.Errorf("PDF object limit exceeded")
				}
				for i := int64(0); i < count; i++ {
					if err := ctx.Err(); err != nil {
						return nil, nil, err
					}
					if position+stride > len(data) {
						return nil, nil, fmt.Errorf("short PDF cross-reference stream")
					}
					values := [3]uint64{}
					for k, width := range w {
						for z := 0; z < width; z++ {
							values[k] = values[k]<<8 | uint64(data[position])
							position++
						}
					}
					if w[0] == 0 {
						values[0] = 1
					}
					id := int(first + i)
					if _, exists := d.xref[id]; exists {
						continue
					}
					switch values[0] {
					case 0:
						d.xref[id] = pdfLocation{offset: -1}
					case 1:
						if values[1] >= uint64(size) {
							return nil, nil, fmt.Errorf("invalid PDF object offset")
						}
						d.xref[id] = pdfLocation{offset: int64(values[1])}
					case 2:
						if values[1] > pdfObjectLimit || values[2] > 4096 {
							return nil, nil, fmt.Errorf("PDF compressed object limit exceeded")
						}
						d.xref[id] = pdfLocation{container: int(values[1]), index: int(values[2])}
					default:
						return nil, nil, fmt.Errorf("invalid PDF cross-reference entry")
					}
				}
			}
		}
		if trailer == nil {
			return nil, nil, fmt.Errorf("invalid PDF trailer")
		}
		if trailer["Encrypt"] != nil {
			return nil, nil, fmt.Errorf("encrypted PDFs are not supported")
		}
		if trailer["XRefStm"] != nil {
			return nil, nil, fmt.Errorf("hybrid cross-reference PDFs are not supported")
		}
		if root == nil {
			root = trailer["Root"]
		}
		previous := number(trailer["Prev"])
		if previous < 0 {
			if root == nil {
				return nil, nil, fmt.Errorf("missing PDF document root")
			}
			return d, root, nil
		}
		offset = previous
	}
	return nil, nil, fmt.Errorf("PDF revision limit exceeded")
}
