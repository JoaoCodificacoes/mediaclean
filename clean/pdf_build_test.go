package clean

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
)

// These helpers write small PDF files by hand for the tests. The expected
// results come from the PDF rules and from standard tools, never from this
// package's parser: the canary checks below search the bytes directly.

// pdfCanary is planted in every place the tests put hidden data.
const pdfCanary = "CANARY7731"

// pdfPlan describes a generated file. The base is a one-page document with
// catalogue 1, pages 2, page 3 and content stream 4. Extra objects start at 5.
type pdfPlan struct {
	catalog string   // extra entries for the catalogue dictionary
	page    string   // extra entries for the page dictionary
	res     string   // the page's /Resources dictionary (default empty)
	trailer string   // extra entries for the trailer dictionary
	extra   []string // bodies of objects 5, 6, ... (use pdfStreamBody for streams)
	content string   // extra text appended to the page content stream
	body    string   // raw text placed between objects (a comment in the file body)
	prefix  []byte   // bytes before the %PDF header
	suffix  []byte   // bytes after %%EOF
}

// pdfStreamBody returns an object body for a stream with dictionary entries dict.
func pdfStreamBody(dict string, data []byte) string {
	return fmt.Sprintf("<< %s /Length %d >>\nstream\n%s\nendstream", dict, len(data), data)
}

// pdfMake builds a complete file from a plan, with a classic xref table.
func pdfMake(p pdfPlan) []byte {
	content := "BT /F1 12 Tf 10 10 Td (Hello) Tj ET\n" + p.content
	res := p.res
	if res == "" {
		res = "<< >>"
	}
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R " + p.catalog + " >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources " + res + " " + p.page + " >>",
		pdfStreamBody("", []byte(content)),
	}
	objs = append(objs, p.extra...)
	return pdfWriteClassic(p.prefix, "1.7", objs, p.trailer, p.body, p.suffix)
}

// pdfWriteClassic writes objects 1..n with a classic xref table and a trailer
// with /Root 1 0 R.
func pdfWriteClassic(prefix []byte, version string, objs []string, trailer, body string, suffix []byte) []byte {
	var b bytes.Buffer
	b.Write(prefix)
	b.WriteString("%PDF-" + version + "\n%\xe2\xe3\xcf\xd3\n")
	b.WriteString(body)
	offs := make([]int, len(objs))
	for i, o := range objs {
		offs[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R %s >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, trailer, xref)
	b.Write(suffix)
	return b.Bytes()
}

// pdfFlateStream returns a Flate-compressed stream body.
func pdfFlateStream(dict string, data []byte) string {
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	_, _ = zw.Write(data)
	_ = zw.Close()
	return pdfStreamBody(dict+" /Filter /FlateDecode", buf.Bytes())
}

// pdfHasCanary reports whether the canary is in data as text, as a hex
// string, or inside any Flate-compressed stream of data. It is the test's
// oracle for leaks: it does not use this package's parser.
func pdfHasCanary(data []byte) bool {
	needles := [][]byte{
		[]byte(pdfCanary),
		[]byte(hex.EncodeToString([]byte(pdfCanary))),
		[]byte(strings.ToUpper(hex.EncodeToString([]byte(pdfCanary)))),
	}
	check := func(b []byte) bool {
		for _, n := range needles {
			if bytes.Contains(b, n) {
				return true
			}
		}
		return false
	}
	if check(data) {
		return true
	}
	// Inflate every stream that starts with a zlib or raw deflate header.
	for i := 0; ; {
		j := bytes.Index(data[i:], []byte("stream"))
		if j < 0 {
			break
		}
		start := i + j + len("stream")
		i = start
		if start < len(data) && data[start] == '\r' {
			start++
		}
		if start < len(data) && data[start] == '\n' {
			start++
		}
		out := inflateAny(data[start:])
		if check(out) {
			return true
		}
	}
	return false
}

// inflateAny inflates zlib data, or raw deflate data when there is no zlib
// header, up to 4 MiB. It returns what it could read.
func inflateAny(b []byte) []byte {
	var src io.Reader
	if zr, err := zlib.NewReader(bytes.NewReader(b)); err == nil {
		src = zr
	} else {
		src = flate.NewReader(bytes.NewReader(b))
	}
	out, _ := io.ReadAll(io.LimitReader(src, 1<<22))
	return out
}
