package clean

import (
	"bytes"
	"compress/lzw"
	"fmt"
	"strings"
)

// atkObjStm is an object stream body: first the numbers and offsets, then data.
func atkObjStm(first int, count int, offset func(i int) int, data string) string {
	var h strings.Builder
	for i := range count {
		fmt.Fprintf(&h, "%d %d ", first+i, offset(i))
	}
	return pdfFlateStream(fmt.Sprintf("/Type /ObjStm /N %d /First %d", count, h.Len()), []byte(h.String()+data))
}

// atkXRefStreamPDF writes a file whose objects are listed in a cross-reference
// stream, so members of object streams can be named. packed maps object numbers to
// {stream, index}.
func atkXRefStreamPDF(objs []string, packed map[int][2]int, total int) []byte {
	b := []byte("%PDF-1.7\n")
	rows := make([][3]int, total+1)
	for i, o := range objs {
		rows[i+1] = [3]int{1, len(b), 0}
		b = append(b, fmt.Sprintf("%d 0 obj\n%s\nendobj\n", i+1, o)...)
	}
	for n, p := range packed {
		rows[n] = [3]int{2, p[0], p[1]}
	}
	at := len(b)
	rows[total] = [3]int{1, at, 0}
	var x []byte
	for _, r := range rows {
		x = append(x, byte(r[0]), byte(r[1]>>24), byte(r[1]>>16), byte(r[1]>>8), byte(r[1]), byte(r[2]>>16), byte(r[2]>>8), byte(r[2]))
	}
	b = append(b, fmt.Sprintf("%d 0 obj\n%s\nendobj\n", total, pdfFlateStream(fmt.Sprintf("/Type /XRef /Size %d /W [1 4 3] /Root 1 0 R", total+1), x))...)
	return append(b, fmt.Sprintf("startxref\n%d\n%%%%EOF\n", at)...)
}

var atkPDFBase = []string{
	"<< /Type /Catalog /Pages 2 0 R >>",
	"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
}

// pdfSharedObjects: n members of an object stream that all start at the same array.
func pdfSharedObjects(n int) []byte {
	arr := "[" + strings.Repeat("0 ", 200000) + "]"
	var refs strings.Builder
	packed := map[int][2]int{}
	for i := range n {
		fmt.Fprintf(&refs, "/F%d %d 0 R ", i, 5+i)
		packed[5+i] = [2]int{4, i}
	}
	objs := append(atkPDFBase[:2:2], "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 9 9] /Resources << /ExtGState << "+refs.String()+">> >> >>",
		atkObjStm(5, n, func(int) int { return 0 }, arr))
	return atkXRefStreamPDF(objs, packed, 5+n)
}

// pdfProfileBombs: n colour spaces whose profile streams each inflate past the limit.
func pdfProfileBombs(n int) []byte {
	var cs strings.Builder
	for i := range n {
		fmt.Fprintf(&cs, "/C%d [/ICCBased %d 0 R] ", i, 5+i)
	}
	z := atkZlibZeros(65 << 20)
	icc := pdfStreamBody("/N 3 /Alternate /DeviceRGB /Filter /FlateDecode", z)
	extra := make([]string, n)
	for i := range extra {
		extra[i] = icc
	}
	return pdfMake(pdfPlan{res: "<< /ColorSpace << " + cs.String() + ">> >>", extra: extra})
}

// pdfContentStream is a page whose content stream has the given filters and data.
func pdfContentStream(filter string, data []byte) []byte {
	return pdfMake(pdfPlan{page: "/Contents 5 0 R", extra: []string{pdfStreamBody("/Filter "+filter, data)}})
}

// pdfFilterOnly gives the stream the filters through an ExtGState-free form, so it
// is the only stream of its kind on the page.
func pdfFormStream(filter string, data []byte) []byte {
	return pdfMake(pdfPlan{
		content: "/F Do\n", res: "<< /XObject << /F 5 0 R >> >>",
		extra: []string{pdfStreamBody("/Type /XObject /Subtype /Form /BBox [0 0 9 9] /Filter "+filter, data)},
	})
}

func pdfFlateBomb(n int) []byte { return pdfFormStream("/FlateDecode", atkZlibZeros(n<<20)) }

// pdfLZWBomb: n MiB of zeros packed with LZW.
func pdfLZWBomb(n int) []byte {
	var b bytes.Buffer
	w := lzw.NewWriter(&b, lzw.MSB, 8)
	for range n {
		_, _ = w.Write(make([]byte, 1<<20))
	}
	_ = w.Close()
	return bytes.Replace(pdfFormStream("/LZWDecode", b.Bytes()), []byte("/Filter"), []byte("/DecodeParms << /EarlyChange 0 >> /Filter"), 1)
}

// pdfChainedFlate: a stream packed with Flate n times.
func pdfChainedFlate(n int) []byte {
	d := atkZlibZeros(60 << 20)
	for range n - 1 {
		d = zlibBytes(d)
	}
	return pdfFormStream("["+strings.Repeat("/FlateDecode ", n)+"]", d)
}

// pdfRunLengthBomb: n MiB of run-length data behind Flate; each two bytes become 128.
func pdfRunLengthBomb(n int) []byte {
	return pdfFormStream("[/FlateDecode /RunLengthDecode]", zlibBytes(bytes.Repeat([]byte{129, 32}, n<<19)))
}

func pdfRunLengthTwice(n int) []byte {
	return pdfFormStream("[/FlateDecode /RunLengthDecode /RunLengthDecode]", zlibBytes(bytes.Repeat([]byte{129, 129}, n<<19)))
}

func pdfASCII85Bomb(n int) []byte {
	return pdfFormStream("[/FlateDecode /ASCII85Decode]", zlibBytes(append(bytes.Repeat([]byte{'z'}, n<<20), "~>"...)))
}

// pdfLengthChain: n streams whose /Length is the next stream.
func pdfLengthChain(n int) []byte {
	extra := make([]string, n)
	for i := range extra {
		extra[i] = fmt.Sprintf("<< /Length %d 0 R >>\nstream\nx\nendstream", 6+i)
	}
	extra[n-1] = "1"
	return pdfMake(pdfPlan{content: "/F Do\n", res: "<< /XObject << /F 5 0 R >> >>", extra: extra})
}

// pdfOpenStrings: n objects that each hold a string which never ends.
func pdfOpenStrings(n int) []byte {
	var b strings.Builder
	b.WriteString("%PDF-1.4\n")
	for i := range n {
		fmt.Fprintf(&b, "%d 0 obj (", i+1)
	}
	return []byte(b.String())
}

// pdfManyValues: an object stream with n empty dictionaries in one array.
func pdfManyValues(n int) []byte {
	arr := "[" + strings.Repeat("<<>>", n) + "]"
	objs := append(atkPDFBase[:2:2], "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 9 9] /Resources << /ExtGState 5 0 R >> >>",
		atkObjStm(5, 1, func(int) int { return 0 }, arr))
	return atkXRefStreamPDF(objs, map[int][2]int{5: {4, 0}}, 6)
}

func pdfDeepArrays(n int) []byte {
	return pdfMake(pdfPlan{catalog: "/X " + strings.Repeat("[", n)})
}

// pdfPageCycle: a page tree node that is its own child.
func pdfPageCycle(int) []byte {
	return bytes.Replace(pdfMake(pdfPlan{}), []byte("/Kids [3 0 R]"), []byte("/Kids [2 0 R]"), 1)
}

// pdfPrevLoop: a cross-reference table whose /Prev is itself.
func pdfPrevLoop(int) []byte {
	b := pdfMake(pdfPlan{trailer: "/Prev 0000000000"})
	at := bytes.LastIndex(b, []byte("xref\n0"))
	return bytes.Replace(b, []byte("/Prev 0000000000"), fmt.Appendf(nil, "/Prev %010d", at), 1)
}

func pdfHugeSize(int) []byte {
	b := pdfMake(pdfPlan{})
	at := bytes.LastIndex(b, []byte("/Size "))
	return append(append(append([]byte(nil), b[:at]...), "/Size 2147483647 "...), bytes.TrimLeft(b[at+6:], "0123456789")...)
}

// pdfManyPages: n pages that share one resource dictionary and one content stream.
func pdfManyForms(n int) []byte {
	var res strings.Builder
	extra := make([]string, n)
	for i := range n {
		fmt.Fprintf(&res, "/F%d %d 0 R ", i, 5+i)
		extra[i] = pdfStreamBody("/Type /XObject /Subtype /Form /BBox [0 0 9 9]", []byte("0 0 1 1 re f"))
	}
	return pdfMake(pdfPlan{res: "<< /XObject << " + res.String() + ">> >>", extra: extra})
}

// pdfSharedJPX: n images of kinds the cleaner does not decode.
func pdfJBIG2(int) []byte {
	return pdfMake(pdfPlan{content: "/I Do\n", res: "<< /XObject << /I 5 0 R >> >>",
		extra: []string{pdfStreamBody("/Type /XObject /Subtype /Image /Width 2147483647 /Height 2147483647 /ColorSpace /DeviceGray /BitsPerComponent 1 /Filter /JBIG2Decode", bytes.Repeat([]byte{0xFF}, 64))}})
}

func pdfAttacks() []attack {
	return []attack{
		{name: "pdf-shared-objects", n: 2000, build: pdfSharedObjects},
		{name: "pdf-profile-bombs", n: 200, build: pdfProfileBombs},
		{name: "pdf-flate-bomb", n: 256, build: pdfFlateBomb, refuse: ErrLimit},
		{name: "pdf-lzw-bomb", n: 256, build: pdfLZWBomb, refuse: ErrLimit},
		{name: "pdf-chained-flate", n: 8, build: pdfChainedFlate},
		{name: "pdf-run-length", n: 60, build: pdfRunLengthBomb, refuse: ErrLimit},
		{name: "pdf-run-length-twice", n: 60, build: pdfRunLengthTwice, refuse: ErrLimit},
		{name: "pdf-ascii85", n: 60, build: pdfASCII85Bomb, refuse: ErrLimit},
		{name: "pdf-length-chain", n: 45000, build: pdfLengthChain},
		{name: "pdf-open-strings", n: 60000, build: pdfOpenStrings},
		{name: "pdf-many-values", n: 8 << 20, build: pdfManyValues},
		{name: "pdf-deep-arrays", n: 1 << 20, build: pdfDeepArrays},
		{name: "pdf-page-cycle", build: pdfPageCycle},
		{name: "pdf-prev-loop", build: pdfPrevLoop},
		{name: "pdf-huge-size", build: pdfHugeSize},
		{name: "pdf-many-forms", n: 40000, build: pdfManyForms},
		{name: "pdf-jbig2", build: pdfJBIG2},
	}
}
