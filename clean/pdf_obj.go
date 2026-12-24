package clean

import (
	"bytes"
	"fmt"
	"slices"
	"strconv"
)

// This file holds the PDF object model and the lexer (ISO 32000-2, clause 7.2
// and 7.3). Everything here works on byte slices of the input; a stream's
// data is a view into the input, never a copy, until it is rewritten.

// pdfObj is one PDF object. The concrete types are pdfNull, pdfBool, pdfInt,
// pdfReal, pdfString, pdfName, pdfArray, pdfRef, *pdfDict and *pdfStream.
type pdfObj interface{}

// pdfNull is the null object. A null value in a dictionary means the key is absent.
type pdfNull struct{}

// pdfBool is a boolean object.
type pdfBool bool

// pdfInt is an integer object.
type pdfInt int64

// pdfReal is a real number kept as the text it was written with, so the output
// keeps the exact value.
type pdfReal string

// pdfString is a string object holding its decoded bytes.
type pdfString []byte

// pdfName is a name object without the leading slash and with #xx escapes decoded.
type pdfName string

// pdfArray is an array object.
type pdfArray []pdfObj

// pdfRef is an indirect reference. The generation number is not kept: the
// writer renumbers every object, so references are rewritten by number.
type pdfRef struct {
	num int
}

// pdfDict is a dictionary. Keys keep their source order, so the output is
// deterministic and a second clean of the output produces the same bytes.
type pdfDict struct {
	keys []pdfName
	vals []pdfObj // the value of each key
	// index finds a key in a dictionary of more than pdfDictLinear keys. Most have a few
	// keys, and a file can hold millions of dictionaries: a map for each takes gigabytes.
	index map[pdfName]int
}

// pdfDictLinear is the number of keys up to which a dictionary is searched in order.
const pdfDictLinear = 16

// pdfStream is a stream: its dictionary and the encoded bytes between the
// stream keyword and endstream (the Length entry is resolved, not trusted).
type pdfStream struct {
	dict *pdfDict
	raw  []byte
}

func newPDFDict() *pdfDict { return &pdfDict{} }

// find returns the position of key k, or -1.
func (d *pdfDict) find(k pdfName) int {
	if d.index != nil {
		if i, ok := d.index[k]; ok {
			return i
		}
		return -1
	}
	return slices.Index(d.keys, k)
}

// get returns the value of key and whether it is present.
func (d *pdfDict) get(k pdfName) (pdfObj, bool) {
	if d == nil {
		return nil, false
	}
	if i := d.find(k); i >= 0 {
		return d.vals[i], true
	}
	return nil, false
}

// set stores v under k, keeping the key's position when it already exists.
func (d *pdfDict) set(k pdfName, v pdfObj) {
	if i := d.find(k); i >= 0 {
		d.vals[i] = v
		return
	}
	d.keys = append(d.keys, k)
	d.vals = append(d.vals, v)
	if d.index != nil {
		d.index[k] = len(d.keys) - 1
	} else if len(d.keys) > pdfDictLinear {
		d.reindex()
	}
}

// reindex builds index from the keys.
func (d *pdfDict) reindex() {
	d.index = make(map[pdfName]int, len(d.keys))
	for i, k := range d.keys {
		d.index[k] = i
	}
}

// del removes key k.
func (d *pdfDict) del(k pdfName) {
	i := d.find(k)
	if i < 0 {
		return
	}
	d.keys = slices.Delete(d.keys, i, i+1)
	d.vals = slices.Delete(d.vals, i, i+1)
	if d.index != nil {
		d.reindex()
	}
}

// name returns the name value of key, or "" when the key is missing or not a name.
func (d *pdfDict) name(k pdfName) pdfName {
	v, _ := d.get(k)
	n, _ := v.(pdfName)
	return n
}

// int returns the integer value of key and whether it is an integer.
func (d *pdfDict) int(k pdfName) (int64, bool) {
	v, _ := d.get(k)
	n, ok := v.(pdfInt)
	return int64(n), ok
}

// dictOf returns the dictionary behind v (a direct dictionary or a stream's
// dictionary), or nil.
func dictOf(v pdfObj) *pdfDict {
	switch t := v.(type) {
	case *pdfDict:
		return t
	case *pdfStream:
		return t.dict
	}
	return nil
}

// pdfLexer reads PDF tokens from b starting at p.
type pdfLexer struct {
	b []byte
	p int
}

// errPDFSyntax is returned when the bytes at the current position are not valid PDF syntax.
var errPDFSyntax = fmt.Errorf("%w: PDF syntax error", ErrMalformed)

func pdfWhite(c byte) bool {
	return c == 0 || c == 9 || c == 10 || c == 12 || c == 13 || c == 32
}

func pdfDelim(c byte) bool {
	switch c {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return false
}

// skip moves past white space and comments.
func (l *pdfLexer) skip() {
	for l.p < len(l.b) {
		c := l.b[l.p]
		switch {
		case pdfWhite(c):
			l.p++
		case c == '%':
			for l.p < len(l.b) && l.b[l.p] != '\n' && l.b[l.p] != '\r' {
				l.p++
			}
		default:
			return
		}
	}
}

// regular returns the run of regular characters at the current position.
func (l *pdfLexer) regular() []byte {
	start := l.p
	for l.p < len(l.b) && !pdfWhite(l.b[l.p]) && !pdfDelim(l.b[l.p]) {
		l.p++
	}
	return l.b[start:l.p]
}

// keyword reads the next regular token without consuming it, and returns
// it as a string ("" at end of input or on a delimiter).
func (l *pdfLexer) peekKeyword() string {
	save := l.p
	l.skip()
	tok := l.regular()
	l.p = save
	return string(tok)
}

// value parses one object. depth counts array and dictionary nesting and is
// bounded by maxDepth; entries counts parsed elements through tick.
func (l *pdfLexer) value(depth, maxDepth int, tick func() error) (pdfObj, error) {
	if depth > maxDepth {
		return nil, fmt.Errorf("%w: nesting deeper than %d", ErrLimit, maxDepth)
	}
	if err := tick(); err != nil {
		return nil, err
	}
	l.skip()
	if l.p >= len(l.b) {
		return nil, errPDFSyntax
	}
	c := l.b[l.p]
	switch {
	case c == '<' && l.p+1 < len(l.b) && l.b[l.p+1] == '<':
		l.p += 2
		return l.dict(depth, maxDepth, tick)
	case c == '[':
		l.p++
		return l.array(depth, maxDepth, tick)
	case c == '(':
		l.p++
		return l.literalString()
	case c == '<':
		l.p++
		return l.hexString()
	case c == '/':
		l.p++
		return pdfName(decodeNameEscapes(l.regular())), nil
	case c == ')' || c == '>' || c == ']' || c == '{' || c == '}':
		return nil, errPDFSyntax
	}
	tok := l.regular()
	if len(tok) == 0 {
		return nil, errPDFSyntax
	}
	switch string(tok) {
	case "true":
		return pdfBool(true), nil
	case "false":
		return pdfBool(false), nil
	case "null":
		return pdfNull{}, nil
	}
	if isPDFNumber(tok) {
		if isPDFInteger(tok) {
			if n, err := strconv.ParseInt(pdfIntText(tok), 10, 64); err == nil {
				// "N G R" is a reference: look ahead for the generation and R.
				if n >= 0 && n < 1<<31 {
					if ref, ok := l.tryRef(); ok {
						return ref, nil
					}
				}
				return pdfInt(n), nil
			}
		}
		return pdfReal(tok), nil
	}
	return nil, errPDFSyntax
}

// tryRef is called after an integer. It checks for " G R" and returns the
// reference when it is there; otherwise the position is left unchanged.
func (l *pdfLexer) tryRef() (pdfObj, bool) {
	save := l.p
	l.skip()
	g := l.regular()
	if len(g) == 0 || !isPDFInteger(g) {
		l.p = save
		return nil, false
	}
	l.skip()
	r := l.regular()
	if string(r) != "R" {
		l.p = save
		return nil, false
	}
	// The integer before was already consumed by value; recover it from save.
	num := l.lastInt(save)
	return pdfRef{num: num}, true
}

// lastInt parses the integer that ends just before position end.
func (l *pdfLexer) lastInt(end int) int {
	// Walk back to the start of the integer token.
	start := end
	for start > 0 && pdfWhite(l.b[start-1]) {
		start--
	}
	for start > 0 && !pdfWhite(l.b[start-1]) && !pdfDelim(l.b[start-1]) {
		start--
	}
	n, err := strconv.Atoi(string(l.b[start:end]))
	if err != nil {
		return -1
	}
	return n
}

func (l *pdfLexer) dict(depth, maxDepth int, tick func() error) (*pdfDict, error) {
	d := newPDFDict()
	for {
		l.skip()
		if l.p >= len(l.b) {
			return nil, errPDFSyntax
		}
		if l.b[l.p] == '>' && l.p+1 < len(l.b) && l.b[l.p+1] == '>' {
			l.p += 2
			return d, nil
		}
		if l.b[l.p] != '/' {
			return nil, errPDFSyntax
		}
		l.p++
		key := pdfName(decodeNameEscapes(l.regular()))
		if err := tick(); err != nil {
			return nil, err
		}
		l.skip()
		if l.p < len(l.b) && l.b[l.p] == '>' {
			// A key with no value is malformed; treat the key as absent.
			continue
		}
		v, err := l.value(depth+1, maxDepth, tick)
		if err != nil {
			return nil, err
		}
		if _, isNull := v.(pdfNull); isNull {
			continue
		}
		d.set(key, v)
	}
}

func (l *pdfLexer) array(depth, maxDepth int, tick func() error) (pdfArray, error) {
	arr := pdfArray{}
	for {
		l.skip()
		if l.p >= len(l.b) {
			return nil, errPDFSyntax
		}
		if l.b[l.p] == ']' {
			l.p++
			return arr, nil
		}
		v, err := l.value(depth+1, maxDepth, tick)
		if err != nil {
			return nil, err
		}
		arr = append(arr, v)
	}
}

// literalString reads a (...) string after its opening parenthesis.
func (l *pdfLexer) literalString() (pdfString, error) {
	var out []byte
	depth := 1
	for l.p < len(l.b) {
		c := l.b[l.p]
		l.p++
		switch c {
		case '(':
			depth++
			out = append(out, c)
		case ')':
			depth--
			if depth == 0 {
				return pdfString(out), nil
			}
			out = append(out, c)
		case '\\':
			if l.p >= len(l.b) {
				return nil, errPDFSyntax
			}
			e := l.b[l.p]
			l.p++
			switch e {
			case 'n':
				out = append(out, '\n')
			case 'r':
				out = append(out, '\r')
			case 't':
				out = append(out, '\t')
			case 'b':
				out = append(out, '\b')
			case 'f':
				out = append(out, '\f')
			case '\r':
				if l.p < len(l.b) && l.b[l.p] == '\n' {
					l.p++
				}
			case '\n':
			case '0', '1', '2', '3', '4', '5', '6', '7':
				v := int(e - '0')
				for k := 0; k < 2 && l.p < len(l.b) && l.b[l.p] >= '0' && l.b[l.p] <= '7'; k++ {
					v = v*8 + int(l.b[l.p]-'0')
					l.p++
				}
				out = append(out, byte(v))
			default:
				out = append(out, e)
			}
		default:
			out = append(out, c)
		}
	}
	return nil, errPDFSyntax
}

// hexString reads a <...> string after its opening angle bracket.
func (l *pdfLexer) hexString() (pdfString, error) {
	var out []byte
	hi, have := byte(0), false
	for l.p < len(l.b) {
		c := l.b[l.p]
		l.p++
		if c == '>' {
			if have {
				out = append(out, hi<<4)
			}
			return pdfString(out), nil
		}
		if pdfWhite(c) {
			continue
		}
		v, ok := hexVal(c)
		if !ok {
			return nil, errPDFSyntax
		}
		if have {
			out = append(out, hi<<4|v)
			have = false
		} else {
			hi, have = v, true
		}
	}
	return nil, errPDFSyntax
}

func hexVal(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

// decodeNameEscapes turns #xx escapes in a name into bytes.
func decodeNameEscapes(b []byte) string {
	if bytes.IndexByte(b, '#') < 0 {
		return string(b)
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		if b[i] == '#' && i+2 < len(b) {
			hi, ok1 := hexVal(b[i+1])
			lo, ok2 := hexVal(b[i+2])
			if ok1 && ok2 {
				out = append(out, hi<<4|lo)
				i += 2
				continue
			}
		}
		out = append(out, b[i])
	}
	return string(out)
}

// isPDFInteger reports whether tok is an optionally signed run of digits.
func isPDFInteger(tok []byte) bool {
	s := tok
	if len(s) > 0 && (s[0] == '+' || s[0] == '-') {
		s = s[1:]
	}
	if len(s) == 0 {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// pdfIntText strips a leading plus sign, which strconv does not accept as
// part of a decimal integer in every Go version.
func pdfIntText(tok []byte) string {
	if len(tok) > 0 && tok[0] == '+' {
		return string(tok[1:])
	}
	return string(tok)
}

// isPDFNumber reports whether tok is an integer or a real: an optional sign,
// digits and at most one point, with at least one digit.
func isPDFNumber(tok []byte) bool {
	i := 0
	if i < len(tok) && (tok[i] == '+' || tok[i] == '-') {
		i++
	}
	digits, points := 0, 0
	for ; i < len(tok); i++ {
		switch c := tok[i]; {
		case c >= '0' && c <= '9':
			digits++
		case c == '.':
			points++
		default:
			return false
		}
	}
	return digits > 0 && points <= 1
}
