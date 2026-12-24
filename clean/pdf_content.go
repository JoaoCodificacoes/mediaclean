package clean

import (
	"bytes"
	"context"
	"fmt"
)

// pdfContentStats counts what the content rewriter removed and kept.
type pdfContentStats struct {
	comments    int // comments removed
	propLists   int // inline marked-content property lists kept (with at least one kept key)
	droppedKeys int // keys removed from inline property lists
}

// pdfStripContent rewrites page content data. Every comment is removed, and
// every inline dictionary (the property list of BDC or DP) keeps only the keys
// the props schema lists. Other tokens keep their bytes exactly, so the drawing
// operators and their operands are the same; only the white space between
// tokens changes. Inline image data (between ID and EI) is copied as it is, and
// an inline JPEG is refused.
func pdfStripContent(ctx context.Context, data []byte) ([]byte, pdfContentStats, error) {
	var out bytes.Buffer
	var st pdfContentStats
	lx := &pdfLexer{b: data}
	prevKind := byte(0)
	emit := func(tok []byte) {
		if out.Len() > 0 {
			out.WriteByte(' ')
		}
		out.Write(tok)
	}
	for n := 1; ; n++ {
		if n&4095 == 0 && ctx.Err() != nil {
			return nil, st, ctx.Err()
		}
		start, kind, end, ok := nextContentToken(data, &lx.p, &st.comments)
		if !ok {
			break
		}
		tok := data[start:end]
		if kind == 'D' {
			// An inline dictionary: parse it and keep only the listed keys.
			lx2 := &pdfLexer{b: data, p: end}
			d, err := lx2.dict(0, maxPDFDepth, func() error { return nil })
			if err != nil {
				return nil, st, fmt.Errorf("%w: malformed inline dictionary in content", ErrMalformed)
			}
			lx.p = lx2.p
			kept := filterPropList(d, &st)
			var buf bytes.Buffer
			if err := pdfWriteValue(&buf, nil, kept); err != nil {
				return nil, st, err
			}
			emit(buf.Bytes())
			prevKind = 'E'
			continue
		}
		emit(tok)
		prevKind = kind
		if kind == 'o' && string(tok) == "BI" {
			// Copy the operands up to ID, then the image data raw up to EI.
			for {
				s2, k2, e2, ok2 := nextContentToken(data, &lx.p, &st.comments)
				if !ok2 {
					return out.Bytes(), st, nil
				}
				t2 := data[s2:e2]
				if string(t2) == "/DCT" || string(t2) == "/DCTDecode" {
					// An inline JPEG keeps its EXIF block in the data, which is not cleaned.
					return nil, st, fmt.Errorf("%w: inline JPEG images cannot be cleaned in this version", ErrUnsupported)
				}
				emit(t2)
				prevKind = k2
				if k2 == 'o' && string(t2) == "ID" {
					break
				}
			}
			if lx.p < len(data) && pdfWhite(data[lx.p]) {
				lx.p++
			}
			dataStart := lx.p
			ei := findInlineEI(data, dataStart)
			if ei < 0 {
				out.WriteByte(' ')
				out.Write(data[dataStart:])
				return out.Bytes(), st, nil
			}
			out.WriteByte(' ')
			out.Write(data[dataStart:ei])
			lx.p = ei
			prevKind = 'o'
		}
	}
	_ = prevKind
	return out.Bytes(), st, nil
}

// filterPropList keeps the listed keys of an inline property list and counts the
// rest. Values of the kept keys are checked by type.
func filterPropList(d *pdfDict, st *pdfContentStats) *pdfDict {
	out := newPDFDict()
	kept := false
	for i, k := range d.keys {
		rule, listed := pdfSchemaRule("props", k)
		v := d.vals[i]
		if _, isRef := v.(pdfRef); isRef || !listed || !pdfTypeOK(rule, v) {
			st.droppedKeys++
			continue
		}
		out.set(k, v)
		kept = true
	}
	if kept {
		st.propLists++
	}
	return out
}

// nextContentToken reads the next token from data at *pos, skipping white
// space. Comments are skipped and counted. It returns the token's start and
// end, its kind and whether a token was found. The kinds are: 'o' operator or
// number, 's' string or name, 'D' dictionary open, 'E' dictionary close,
// 'a' array or procedure delimiter.
func nextContentToken(data []byte, pos *int, comments *int) (int, byte, int, bool) {
	p := *pos
	for p < len(data) {
		c := data[p]
		switch {
		case pdfWhite(c):
			p++
		case c == '%':
			*comments++
			for p < len(data) && data[p] != '\n' && data[p] != '\r' {
				p++
			}
		default:
			goto token
		}
	}
	*pos = p
	return 0, 0, 0, false
token:
	start := p
	c := data[p]
	var kind byte
	switch {
	case c == '(':
		p = skipLiteral(data, p)
		kind = 's'
	case c == '<' && p+1 < len(data) && data[p+1] == '<':
		p += 2
		kind = 'D'
	case c == '<':
		for p < len(data) && data[p] != '>' {
			p++
		}
		if p < len(data) {
			p++
		}
		kind = 's'
	case c == '>' && p+1 < len(data) && data[p+1] == '>':
		p += 2
		kind = 'E'
	case c == '[' || c == ']' || c == '{' || c == '}':
		p++
		kind = 'a'
	case c == '/':
		p++
		for p < len(data) && !pdfWhite(data[p]) && !pdfDelim(data[p]) {
			p++
		}
		kind = 's'
	default:
		// A single delimiter that is not one of the above is a token of its own.
		if pdfDelim(c) {
			p++
		} else {
			for p < len(data) && !pdfWhite(data[p]) && !pdfDelim(data[p]) {
				p++
			}
		}
		kind = 'o'
	}
	*pos = p
	return start, kind, p, true
}

// skipLiteral returns the position after the literal string starting at p.
func skipLiteral(data []byte, p int) int {
	depth := 0
	for p < len(data) {
		switch data[p] {
		case '\\':
			p += 2
			continue
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return p + 1
			}
		}
		p++
	}
	return len(data)
}

// findInlineEI returns the position of the EI keyword that ends inline image
// data starting at from: EI preceded by white space and followed by white
// space, a delimiter or the end. It returns -1 when there is none.
func findInlineEI(data []byte, from int) int {
	for i := from; i+1 < len(data); i++ {
		if data[i] != 'E' || data[i+1] != 'I' {
			continue
		}
		if i > from && !pdfWhite(data[i-1]) {
			continue
		}
		if i+2 < len(data) && !pdfWhite(data[i+2]) && !pdfDelim(data[i+2]) {
			continue
		}
		return i
	}
	return -1
}

// pdfContentCheck is used by tests to confirm that a rewrite kept the token
// sequence. It returns an error when the two streams tokenise differently.
func pdfContentCheck(a, b []byte) error {
	ta := contentTokens(a)
	tb := contentTokens(b)
	if len(ta) != len(tb) {
		return fmt.Errorf("token count %d != %d", len(ta), len(tb))
	}
	for i := range ta {
		if !bytes.Equal(ta[i], tb[i]) {
			return fmt.Errorf("token %d differs", i)
		}
	}
	return nil
}

// contentTokens returns the non-comment tokens of data.
func contentTokens(data []byte) [][]byte {
	var out [][]byte
	pos, n := 0, 0
	for {
		s, _, e, ok := nextContentToken(data, &pos, &n)
		if !ok {
			return out
		}
		out = append(out, data[s:e])
	}
}
