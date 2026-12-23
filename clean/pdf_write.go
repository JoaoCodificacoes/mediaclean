package clean

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
)

// pdfWrite serialises the cleaned objects as a new file. Objects are numbered
// 1..N in the order the cleaner reached them, with the catalogue first. The
// file has one classic cross-reference table and a trailer whose /ID is a hash
// of the object bytes, so the same content always gives the same file.
func pdfWrite(c *pdfCleaner) ([]byte, string, error) {
	var body bytes.Buffer
	body.WriteString("%PDF-" + c.f.version + "\n%\xe2\xe3\xcf\xd3\n")
	offsets := make([]int, len(c.order))
	for i, num := range c.order {
		obj, ok := c.out[num]
		if !ok {
			return nil, "", fmt.Errorf("%w: object %d was not cleaned", ErrMalformed, num)
		}
		offsets[i] = body.Len()
		body.WriteString(strconv.Itoa(i+1) + " 0 obj\n")
		if err := pdfWriteValue(&body, c, obj); err != nil {
			return nil, "", err
		}
		body.WriteString("\nendobj\n")
	}
	sum := sha256.Sum256(body.Bytes())
	id := hex.EncodeToString(sum[:16])
	xref := body.Len()
	body.WriteString(fmt.Sprintf("xref\n0 %d\n", len(c.order)+1))
	body.WriteString("0000000000 65535 f \n")
	for _, off := range offsets {
		body.WriteString(fmt.Sprintf("%010d 00000 n \n", off))
	}
	body.WriteString(fmt.Sprintf("trailer\n<< /Size %d /Root 1 0 R /ID [<%s><%s>] >>\n", len(c.order)+1, id, id))
	body.WriteString(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", xref))
	return body.Bytes(), id, nil
}

// mustHex returns the bytes of a hexadecimal string of even length.
func mustHex(s string) string {
	b, err := hex.DecodeString(s)
	if err != nil {
		return ""
	}
	return string(b)
}

// pdfWriteValue writes one object. References are written with their new numbers.
func pdfWriteValue(buf *bytes.Buffer, c *pdfCleaner, v pdfObj) error {
	switch t := v.(type) {
	case pdfNull:
		buf.WriteString("null")
	case pdfBool:
		if t {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case pdfInt:
		buf.WriteString(strconv.FormatInt(int64(t), 10))
	case pdfReal:
		if isPDFNumber([]byte(t)) {
			buf.WriteString(string(t))
		} else {
			buf.WriteString("0")
		}
	case pdfString:
		buf.WriteByte('<')
		buf.WriteString(hex.EncodeToString(t))
		buf.WriteByte('>')
	case pdfName:
		pdfWriteName(buf, string(t))
	case pdfArray:
		buf.WriteByte('[')
		for i, e := range t {
			if i > 0 {
				buf.WriteByte(' ')
			}
			if err := pdfWriteValue(buf, c, e); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case pdfRef:
		n, ok := c.newNum[t.num]
		if !ok {
			return fmt.Errorf("%w: reference to an object that was not kept", ErrMalformed)
		}
		buf.WriteString(strconv.Itoa(n) + " 0 R")
	case *pdfDict:
		return pdfWriteDict(buf, c, t)
	case *pdfStream:
		if err := pdfWriteDict(buf, c, t.dict); err != nil {
			return err
		}
		buf.WriteString("\nstream\n")
		buf.Write(t.raw)
		buf.WriteString("\nendstream")
	default:
		return fmt.Errorf("%w: unknown object type", ErrMalformed)
	}
	return nil
}

func pdfWriteDict(buf *bytes.Buffer, c *pdfCleaner, d *pdfDict) error {
	buf.WriteString("<<")
	for _, k := range d.keys {
		buf.WriteByte(' ')
		pdfWriteName(buf, string(k))
		buf.WriteByte(' ')
		if err := pdfWriteValue(buf, c, d.vals[k]); err != nil {
			return err
		}
	}
	buf.WriteString(" >>")
	return nil
}

// pdfWriteName writes a name, escaping every byte that is not a regular character.
func pdfWriteName(buf *bytes.Buffer, n string) {
	buf.WriteByte('/')
	for i := 0; i < len(n); i++ {
		ch := n[i]
		if ch < '!' || ch > '~' || pdfDelim(ch) || ch == '#' {
			fmt.Fprintf(buf, "#%02X", ch)
			continue
		}
		buf.WriteByte(ch)
	}
}
