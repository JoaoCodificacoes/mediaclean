package clean

import (
	"bytes"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// decodeUTF16Text converts a text file that starts with a UTF-16 byte order mark
// (little or big endian) to UTF-8, so that the format detectors and cleaners only
// read UTF-8. converted reports whether the bytes were changed. Data that is not
// UTF-16 text (an odd length, an unpaired surrogate) is returned unchanged, and the
// detectors then refuse it as they would any other unknown bytes. An XML
// declaration that names UTF-16 is rewritten to UTF-8.
func decodeUTF16Text(data []byte) (out []byte, converted bool) {
	var big bool
	switch {
	case bytes.HasPrefix(data, []byte{0xFF, 0xFE}):
		big = false
	case bytes.HasPrefix(data, []byte{0xFE, 0xFF}):
		big = true
	default:
		return data, false
	}
	body := data[2:]
	if len(body)%2 != 0 {
		return data, false
	}
	units := make([]uint16, len(body)/2)
	for i := range units {
		if big {
			units[i] = uint16(body[2*i])<<8 | uint16(body[2*i+1])
		} else {
			units[i] = uint16(body[2*i+1])<<8 | uint16(body[2*i])
		}
	}
	text := make([]byte, 0, len(body))
	for i := 0; i < len(units); i++ {
		u := units[i]
		switch {
		case u >= 0xDC00 && u <= 0xDFFF:
			return data, false
		case u >= 0xD800 && u <= 0xDBFF:
			if i+1 >= len(units) || units[i+1] < 0xDC00 || units[i+1] > 0xDFFF {
				return data, false
			}
			text = utf8.AppendRune(text, utf16.DecodeRune(rune(u), rune(units[i+1])))
			i++
		default:
			text = utf8.AppendRune(text, rune(u))
		}
	}
	return rewriteXMLEncodingDecl(text), true
}

// rewriteXMLEncodingDecl sets the encoding name of an XML declaration at the start
// of s to UTF-8. A document without a declaration, or whose declaration names no
// encoding, is returned unchanged.
func rewriteXMLEncodingDecl(s []byte) []byte {
	if !bytes.HasPrefix(s, []byte("<?xml")) {
		return s
	}
	end := bytes.Index(s[:min(len(s), 256)], []byte("?>"))
	if end < 0 {
		return s
	}
	decl := string(s[:end])
	if pseudoAttr(decl, "encoding") == "" {
		return s
	}
	k := strings.Index(strings.ToLower(decl), "encoding")
	eq := strings.IndexByte(decl[k:], '=')
	if eq < 0 {
		return s
	}
	p := k + eq + 1
	for p < len(decl) && (decl[p] == ' ' || decl[p] == '\t' || decl[p] == '\r' || decl[p] == '\n') {
		p++
	}
	if p >= len(decl) || (decl[p] != '"' && decl[p] != '\'') {
		return s
	}
	q := decl[p]
	closing := strings.IndexByte(decl[p+1:], q)
	if closing < 0 {
		return s
	}
	var b bytes.Buffer
	b.WriteString(decl[:p])
	b.WriteString(`"UTF-8"`)
	b.Write(s[p+1+closing+1:])
	return b.Bytes()
}
