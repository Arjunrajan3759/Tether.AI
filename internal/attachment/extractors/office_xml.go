package extractors

import (
	"encoding/xml"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

var errOfficeLimit = errors.New("Office extraction limit reached")

// A bounded builder stops XML traversal as soon as the usable output is full.
type officeText struct {
	strings.Builder
	limit int
}

func (b *officeText) put(s string) error {
	if len(s) > b.limit-b.Len() {
		b.WriteString(limitText(s, b.limit-b.Len(), ""))
		return errOfficeLimit
	}
	b.WriteString(s)
	return nil
}

func (a *officeArchive) word(name string, o *officeOutput) error {
	o.pages = 1
	b := officeText{limit: o.remaining}
	inText, root := false, false
	err := a.xml(name, func(t xml.Token) error {
		switch e := t.(type) {
		case xml.StartElement:
			if !root {
				if e.Name.Local != "document" {
					return fmt.Errorf("invalid DOCX document")
				}
				root = true
			}
			switch e.Name.Local {
			case "t":
				inText = true
			case "tab":
				return b.put("\t")
			case "br", "lastRenderedPageBreak":
				if e.Name.Local == "lastRenderedPageBreak" || attr(e, "type") == "page" {
					o.add(b.String())
					b = officeText{limit: o.remaining}
					if o.pages >= o.maxPages || o.remaining == 0 {
						return errOfficeLimit
					}
					o.pages++
				} else {
					return b.put("\n")
				}
			}
		case xml.EndElement:
			if e.Name.Local == "t" {
				inText = false
			}
			if e.Name.Local == "p" {
				return b.put("\n")
			}
			if e.Name.Local == "tc" {
				return b.put("\t")
			}
		case xml.CharData:
			if inText {
				return b.put(string(e))
			}
		}
		return nil
	})
	o.add(b.String())
	if errors.Is(err, errOfficeLimit) {
		o.limited = true
		return nil
	}
	return err
}

func (a *officeArchive) drawingText(name string, limit int) (string, error) {
	b := officeText{limit: limit}
	inText, root := false, false
	err := a.xml(name, func(t xml.Token) error {
		switch e := t.(type) {
		case xml.StartElement:
			if !root {
				if e.Name.Local != "sld" {
					return fmt.Errorf("invalid PPTX slide")
				}
				root = true
			}
			if e.Name.Local == "t" {
				inText = true
			}
			if e.Name.Local == "br" {
				return b.put("\n")
			}
		case xml.EndElement:
			if e.Name.Local == "t" {
				inText = false
			}
			if e.Name.Local == "p" {
				return b.put("\n")
			}
		case xml.CharData:
			if inText {
				return b.put(string(e))
			}
		}
		return nil
	})
	return b.String(), err
}

func (a *officeArchive) slides(main string, o *officeOutput) error {
	rels, err := a.relationships(main)
	if err != nil {
		return err
	}
	ids := []string{}
	root := false
	err = a.xml(main, func(t xml.Token) error {
		if e, ok := t.(xml.StartElement); ok {
			if !root {
				if e.Name.Local != "presentation" {
					return fmt.Errorf("invalid PPTX presentation")
				}
				root = true
			}
			if e.Name.Local == "sldId" {
				id := ""
				for _, v := range e.Attr {
					if v.Name.Local == "id" && v.Name.Space != "" {
						id = v.Value
					}
				}
				if id == "" {
					return fmt.Errorf("missing PPTX slide relationship")
				}
				ids = append(ids, id)
				if len(ids) > o.maxPages {
					return errOfficeLimit
				}
			}
		}
		return nil
	})
	if errors.Is(err, errOfficeLimit) {
		o.limited = true
		ids = ids[:o.maxPages]
	} else if err != nil {
		return err
	}
	for _, id := range ids {
		if o.remaining <= 0 {
			o.limited = true
			break
		}
		target := rels[id]
		if !strings.HasPrefix(target, "ppt/slides/") || !strings.HasSuffix(target, ".xml") {
			return fmt.Errorf("invalid PPTX slide target")
		}
		text, err := a.drawingText(target, o.remaining)
		o.pages++
		o.add(text)
		if errors.Is(err, errOfficeLimit) {
			o.limited = true
			break
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (a *officeArchive) sharedStrings() ([]string, error) {
	if a.files["xl/sharedStrings.xml"] == nil {
		return nil, nil
	}
	result := []string{}
	b := officeText{limit: 8 << 20}
	total := 0
	inText, inItem := false, false
	err := a.xml("xl/sharedStrings.xml", func(t xml.Token) error {
		switch e := t.(type) {
		case xml.StartElement:
			if e.Name.Local == "si" {
				if inItem {
					return fmt.Errorf("invalid shared string")
				}
				inItem = true
				b = officeText{limit: (8 << 20) - total}
			}
			if e.Name.Local == "t" && inItem {
				inText = true
			}
		case xml.EndElement:
			if e.Name.Local == "t" {
				inText = false
			}
			if e.Name.Local == "si" {
				result = append(result, b.String())
				total += b.Len()
				inItem = false
				if len(result) > 100000 {
					return fmt.Errorf("Office shared string count exceeded")
				}
			}
		case xml.CharData:
			if inText {
				return b.put(string(e))
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("Office shared strings: %w", err)
	}
	return result, nil
}

func (a *officeArchive) sheet(name string, shared []string, limit int) (string, error) {
	b := officeText{limit: limit}
	value := officeText{limit: limit}
	cellType, ref := "", ""
	capture, cell, root := false, false, false
	err := a.xml(name, func(t xml.Token) error {
		switch e := t.(type) {
		case xml.StartElement:
			if !root {
				if e.Name.Local != "worksheet" {
					return fmt.Errorf("invalid XLSX worksheet")
				}
				root = true
			}
			if e.Name.Local == "c" {
				if cell {
					return fmt.Errorf("nested XLSX cell")
				}
				cell = true
				cellType, ref = attr(e, "t"), attr(e, "r")
				value = officeText{limit: limit}
			}
			if cell && (e.Name.Local == "v" || e.Name.Local == "t") {
				capture = true
			}
		case xml.EndElement:
			if e.Name.Local == "v" || e.Name.Local == "t" {
				capture = false
			}
			if e.Name.Local == "c" {
				text := value.String()
				if cellType == "s" {
					n, err := strconv.Atoi(text)
					if err != nil || n < 0 || n >= len(shared) {
						return fmt.Errorf("invalid XLSX shared string index")
					}
					text = shared[n]
				}
				if text != "" {
					if err := b.put(ref + "=" + text + "\t"); err != nil {
						return err
					}
				}
				cell = false
			}
			if e.Name.Local == "row" {
				return b.put("\n")
			}
		case xml.CharData:
			if capture {
				if err := value.put(string(e)); err != nil {
					if cellType == "s" {
						return fmt.Errorf("invalid XLSX shared string index")
					}
					_ = b.put(ref + "=" + value.String())
					return err
				}
			}
		}
		return nil
	})
	return b.String(), err
}

func (a *officeArchive) workbook(main string, o *officeOutput) error {
	rels, err := a.relationships(main)
	if err != nil {
		return err
	}
	type sheetRef struct{ id, name string }
	sheets := []sheetRef{}
	root := false
	err = a.xml(main, func(t xml.Token) error {
		if e, ok := t.(xml.StartElement); ok {
			if !root {
				if e.Name.Local != "workbook" {
					return fmt.Errorf("invalid XLSX workbook")
				}
				root = true
			}
			if e.Name.Local == "sheet" {
				sheets = append(sheets, sheetRef{attr(e, "id"), attr(e, "name")})
				if len(sheets) > o.maxPages {
					return errOfficeLimit
				}
			}
		}
		return nil
	})
	if errors.Is(err, errOfficeLimit) {
		o.limited = true
		sheets = sheets[:o.maxPages]
	} else if err != nil {
		return err
	}
	shared, err := a.sharedStrings()
	if err != nil {
		return err
	}
	for _, s := range sheets {
		if o.remaining <= 0 {
			o.limited = true
			break
		}
		target := rels[s.id]
		if !strings.HasPrefix(target, "xl/worksheets/") || !strings.HasSuffix(target, ".xml") {
			return fmt.Errorf("invalid XLSX sheet target")
		}
		o.pages++
		header := "[Sheet: " + s.name + "]\n"
		if len(header) >= o.remaining {
			o.limited = true
			break
		}
		text, err := a.sheet(target, shared, o.remaining-len(header))
		if strings.TrimSpace(text) != "" {
			o.add(header + text)
		}
		if errors.Is(err, errOfficeLimit) {
			o.limited = true
			break
		}
		if err != nil {
			return err
		}
	}
	return nil
}
