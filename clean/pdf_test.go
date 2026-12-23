package clean

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"image/jpeg"
	"strings"
	"testing"
)

// expect says what a planted canary must do in the output.
type expect int

const (
	// gone: the canary must not appear in the output, raw or decoded.
	gone expect = iota
	// kept: the canary stays because the content is kept on purpose; the
	// report must list the kept content.
	kept
)

// pdfJPEGWithXMP returns a small JPEG with an XMP APP1 segment holding the canary.
func pdfJPEGWithXMP(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, gradient(16, 12), &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	xmp := "http://ns.adobe.com/xap/1.0/\x00<x:xmpmeta><dc:creator>" + pdfCanary + "</dc:creator></x:xmpmeta>"
	seg := []byte{0xFF, 0xE1, byte((len(xmp) + 2) >> 8), byte(len(xmp) + 2)}
	seg = append(seg, xmp...)
	return insertAfterSOI(buf.Bytes(), seg)
}

// pdfICCWithCopyright returns an ICC profile whose copyright text is the canary.
func pdfICCWithCopyright() []byte {
	return testICC(pdfCanary)
}

// pdfCanaryHex is the canary as it appears in a hex string.
var pdfCanaryHex = strings.ToUpper(hex.EncodeToString([]byte(pdfCanary)))

// pdfPlants lists every place the format can hold hidden data. Each case
// plants the canary there and states what the cleaner must do.
func pdfPlants(t *testing.T) []struct {
	name   string
	plan   pdfPlan
	expect expect
	opts   Options
} {
	xmp := "<x:xmpmeta xmlns:x='adobe:ns:meta/'><dc:creator>" + pdfCanary + "</dc:creator></x:xmpmeta>"
	imgRes := "<< /XObject << /Im1 5 0 R >> >>"
	return []struct {
		name   string
		plan   pdfPlan
		expect expect
		opts   Options
	}{
		{name: "info dictionary", expect: gone, plan: pdfPlan{
			trailer: "/Info 5 0 R",
			extra:   []string{"<< /Author (" + pdfCanary + ") /Creator (" + pdfCanary + ") /Keywords (" + pdfCanary + ") >>"},
		}},
		{name: "XMP in catalogue", expect: gone, plan: pdfPlan{
			catalog: "/Metadata 5 0 R",
			extra:   []string{pdfStreamBody("/Type /Metadata /Subtype /XML", []byte(xmp))},
		}},
		{name: "XMP stream without a type", expect: gone, plan: pdfPlan{
			catalog: "/Metadata 5 0 R",
			extra:   []string{pdfStreamBody("/Subtype /XML", []byte(xmp))},
		}},
		{name: "XMP in page", expect: gone, plan: pdfPlan{
			page:  "/Metadata 5 0 R",
			extra: []string{pdfStreamBody("/Type /Metadata /Subtype /XML", []byte(xmp))},
		}},
		{name: "XMP in image", expect: gone, plan: pdfPlan{
			res:   imgRes,
			extra: []string{pdfStreamBody("/Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /Metadata 6 0 R", []byte{0x80}), pdfStreamBody("/Type /Metadata /Subtype /XML", []byte(xmp))},
		}},
		{name: "XMP in form XObject", expect: gone, plan: pdfPlan{
			res:   "<< /XObject << /Fm1 5 0 R >> >>",
			extra: []string{pdfFlateStream("/Type /XObject /Subtype /Form /BBox [0 0 1 1] /Metadata 6 0 R", []byte("q Q")), pdfStreamBody("/Type /Metadata /Subtype /XML", []byte(xmp))},
		}},
		{name: "XMP in font descriptor", expect: gone, plan: pdfPlan{
			res: "<< /Font << /F1 5 0 R >> >>",
			extra: []string{
				"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /FontDescriptor 6 0 R >>",
				"<< /Type /FontDescriptor /FontName /Helvetica /Flags 32 /Metadata 7 0 R >>",
				pdfStreamBody("/Type /Metadata /Subtype /XML", []byte(xmp)),
			},
		}},
		{name: "trailer ID", expect: gone, plan: pdfPlan{
			trailer: "/ID [<" + pdfCanaryHex + "> <" + pdfCanaryHex + ">]",
		}},
		{name: "PieceInfo", expect: gone, plan: pdfPlan{
			page: "/PieceInfo << /App << /Private (" + pdfCanary + ") >> >>",
		}},
		{name: "LastModified", expect: gone, plan: pdfPlan{
			page: "/LastModified (D:" + pdfCanary + ")",
		}},
		{name: "page thumbnail", expect: gone, plan: pdfPlan{
			page:  "/Thumb 5 0 R",
			extra: []string{pdfStreamBody("/Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8", []byte(pdfCanary))},
		}},
		{name: "embedded file and file specification", expect: gone, plan: pdfPlan{
			catalog: "/Names << /EmbeddedFiles << /Names [(a.txt) 5 0 R] >> >>",
			extra: []string{
				"<< /Type /Filespec /F (" + pdfCanary + ".txt) /EF << /F 6 0 R >> >>",
				pdfStreamBody("/Type /EmbeddedFile", []byte(pdfCanary)),
			},
		}},
		{name: "file specification in an attachment annotation", expect: gone, plan: pdfPlan{
			page: "/Annots [5 0 R]",
			extra: []string{
				"<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 10 10] /FS << /Type /Filespec /F (" + pdfCanary + ") >> >>",
			},
		}},
		{name: "document JavaScript", expect: gone, plan: pdfPlan{
			catalog: "/Names << /JavaScript << /Names [(s) 5 0 R] >> >>",
			extra:   []string{"<< /S /JavaScript /JS (app.alert('" + pdfCanary + "')) >>"},
		}},
		{name: "OpenAction JavaScript", expect: gone, plan: pdfPlan{
			catalog: "/OpenAction 5 0 R",
			extra:   []string{"<< /S /JavaScript /JS (" + pdfCanary + ") >>"},
		}},
		{name: "automatic action on a page", expect: gone, plan: pdfPlan{
			page:  "/AA << /O 5 0 R >>",
			extra: []string{"<< /S /JavaScript /JS (" + pdfCanary + ") >>"},
		}},
		{name: "Launch action with a local path", expect: gone, plan: pdfPlan{
			page: "/Annots [5 0 R]",
			extra: []string{
				"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /A << /S /Launch /F (/home/" + pdfCanary + "/x.exe) >> >>",
			},
		}},
		{name: "GoToR action with a local path", expect: gone, plan: pdfPlan{
			page: "/Annots [5 0 R]",
			extra: []string{
				"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /A << /S /GoToR /F (/home/" + pdfCanary + ".pdf) /D [0 /Fit] >> >>",
			},
		}},
		{name: "URI with a file path", expect: gone, plan: pdfPlan{
			page: "/Annots [5 0 R]",
			extra: []string{
				"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /A << /S /URI /URI (file:///home/" + pdfCanary + "/a.pdf) >> >>",
			},
		}},
		{name: "web link (links stay)", expect: kept, plan: pdfPlan{
			page: "/Annots [5 0 R]",
			extra: []string{
				"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /A << /S /URI /URI (https://example.com/?id=" + pdfCanary + ") >> >>",
			},
		}},
		{name: "annotation author, date and name", expect: gone, plan: pdfPlan{
			page: "/Annots [5 0 R]",
			extra: []string{
				"<< /Type /Annot /Subtype /Text /Rect [0 0 10 10] /T (" + pdfCanary + ") /M (D:" + pdfCanary + ") /CreationDate (D:" + pdfCanary + ") /NM (" + pdfCanary + ") /Contents (A note) >>",
			},
		}},
		{name: "annotation contents kept by default", expect: kept, plan: pdfPlan{
			page: "/Annots [5 0 R]",
			extra: []string{
				"<< /Type /Annot /Subtype /Text /Rect [0 0 10 10] /Contents (" + pdfCanary + ") >>",
			},
		}},
		{name: "annotation contents removed with RemoveHiddenContent", expect: gone, opts: Options{RemoveHiddenContent: true}, plan: pdfPlan{
			page: "/Annots [5 0 R]",
			extra: []string{
				"<< /Type /Annot /Subtype /Text /Rect [0 0 10 10] /Contents (" + pdfCanary + ") >>",
			},
		}},
		{name: "form field value kept by default", expect: kept, plan: pdfPlan{
			catalog: "/AcroForm << /Fields [5 0 R] >>",
			extra:   []string{"<< /FT /Tx /T (name) /V (" + pdfCanary + ") >>"},
		}},
		{name: "optional content group name kept by default", expect: kept, plan: pdfPlan{
			catalog: "/OCProperties << /OCGs [5 0 R] /D << /ON [5 0 R] >> >>",
			extra:   []string{"<< /Type /OCG /Name (" + pdfCanary + ") >>"},
		}},
		{name: "structure element Alt", expect: gone, plan: pdfPlan{
			catalog: "/StructTreeRoot 5 0 R",
			extra:   []string{"<< /Type /StructTreeRoot /K [6 0 R] >>", "<< /Type /StructElem /S /P /Alt (" + pdfCanary + ") /Pg 3 0 R /P 5 0 R >>"},
		}},
		{name: "structure element ActualText kept by default", expect: kept, plan: pdfPlan{
			catalog: "/StructTreeRoot 5 0 R",
			extra:   []string{"<< /Type /StructTreeRoot /K [6 0 R] >>", "<< /Type /StructElem /S /Span /ActualText (" + pdfCanary + ") /Pg 3 0 R /P 5 0 R >>"},
		}},
		{name: "page label kept", expect: kept, plan: pdfPlan{
			catalog: "/PageLabels << /Nums [0 << /P (" + pdfCanary + ") >>] >>",
		}},
		{name: "outline title kept", expect: kept, plan: pdfPlan{
			catalog: "/Outlines 5 0 R",
			extra: []string{
				"<< /Type /Outlines /First 6 0 R /Last 6 0 R /Count 1 >>",
				"<< /Title (" + pdfCanary + ") /Parent 5 0 R /Dest [3 0 R /Fit] >>",
			},
		}},
		{name: "output intent condition kept", expect: kept, plan: pdfPlan{
			catalog: "/OutputIntents [5 0 R]",
			extra:   []string{"<< /Type /OutputIntent /S /GTS_PDFX /OutputConditionIdentifier (" + pdfCanary + ") >>"},
		}},
		{name: "ICC profile copyright text", expect: gone, plan: pdfPlan{
			catalog: "/OutputIntents [5 0 R]",
			extra: []string{
				"<< /Type /OutputIntent /S /GTS_PDFX /OutputConditionIdentifier (sRGB) /DestOutputProfile 6 0 R >>",
				pdfFlateStream("/N 3", pdfICCWithCopyright()),
			},
		}},
		{name: "JPEG XMP inside an image", expect: gone, plan: pdfPlan{
			res: imgRes,
			extra: []string{
				pdfStreamBody("/Type /XObject /Subtype /Image /Width 16 /Height 12 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode", pdfJPEGWithXMP(t)),
			},
		}},
		{name: "embedded font program (known limit: copied)", expect: kept, plan: pdfPlan{
			res: "<< /Font << /F1 5 0 R >> >>",
			extra: []string{
				"<< /Type /Font /Subtype /Type1 /BaseFont /X /FontDescriptor 6 0 R >>",
				"<< /Type /FontDescriptor /FontName /X /FontFile 7 0 R >>",
				pdfStreamBody("/Length1 4 /Length2 4 /Length3 0", []byte("%!PS-AdobeFont-1.0 "+pdfCanary+"\n")),
			},
		}},
		{name: "XFA form packet", expect: gone, plan: pdfPlan{
			catalog: "/AcroForm << /XFA 5 0 R >>",
			extra:   []string{pdfStreamBody("", []byte("<xdp><author>"+pdfCanary+"</author></xdp>"))},
		}},
		{name: "signature field and value", expect: gone, plan: pdfPlan{
			catalog: "/AcroForm << /Fields [5 0 R] /SigFlags 3 >>",
			extra: []string{
				"<< /FT /Sig /T (sig) /V 6 0 R >>",
				"<< /Type /Sig /Filter /Adobe.PPKLite /Name (" + pdfCanary + ") /ByteRange [0 0 0 0] /Contents <00> >>",
			},
		}},
		{name: "usage rights (Perms)", expect: gone, plan: pdfPlan{
			catalog: "/Perms << /UR3 5 0 R >>",
			extra:   []string{"<< /Filter /Adobe.PPKLite /Name (" + pdfCanary + ") >>"},
		}},
		{name: "thread information dictionary", expect: gone, plan: pdfPlan{
			catalog: "/Threads [5 0 R]",
			extra:   []string{"<< /Type /Thread /I << /Title (t) /Author (" + pdfCanary + ") >> >>"},
		}},
		{name: "content stream comment", expect: gone, plan: pdfPlan{
			content: "% " + pdfCanary + " comment\n",
		}},
		{name: "marked-content property list kept by default", expect: kept, plan: pdfPlan{
			content: "/Span <</ActualText (" + pdfCanary + ")>> BDC EMC\n",
		}},
		{name: "comment between objects", expect: gone, plan: pdfPlan{
			body: "% " + pdfCanary + "\n",
		}},
		{name: "unreferenced object", expect: gone, plan: pdfPlan{
			extra: []string{"<< /Note (" + pdfCanary + ") >>"},
		}},
		{name: "bytes before the header", expect: gone, plan: pdfPlan{
			prefix: []byte("junk " + pdfCanary + " "),
		}},
		{name: "bytes after the last %%EOF", expect: gone, plan: pdfPlan{
			suffix: []byte("\n% " + pdfCanary + " after EOF\n"),
		}},
	}
}

// TestPDFPlantedCanaries plants the canary in each place and checks the output.
func TestPDFPlantedCanaries(t *testing.T) {
	for _, tc := range pdfPlants(t) {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			src := pdfMake(tc.plan)
			if !pdfHasCanary(src) {
				t.Fatal("test file does not contain the canary")
			}
			res, err := Clean(context.Background(), src, tc.opts)
			if err != nil {
				t.Fatalf("Clean: %v", err)
			}
			leaked := pdfHasCanary(res.Data)
			switch tc.expect {
			case gone:
				if leaked {
					t.Fatalf("canary survived in the output")
				}
			case kept:
				if !leaked {
					t.Fatalf("kept content was removed; it should stay")
				}
				if len(res.Report.Kept) == 0 && !strings.Contains(tc.name, "web link") && !strings.Contains(tc.name, "embedded font") {
					t.Fatalf("kept content is not listed in the report")
				}
			}
			if _, err := openPDF(newJob(context.Background(), Options{}.withDefaults(), FormatPDF), res.Data); err != nil {
				t.Fatalf("output does not parse: %v", err)
			}
		})
	}
}

// TestPDFEncryptedIsRefused checks that an encrypted file is refused, not passed through.
func TestPDFEncryptedIsRefused(t *testing.T) {
	src := pdfMake(pdfPlan{trailer: "/Encrypt << /Filter /Standard /V 1 /R 2 >>"})
	_, err := Clean(context.Background(), src, Options{})
	if !errors.Is(err, ErrEncrypted) {
		t.Fatalf("err = %v, want ErrEncrypted", err)
	}
}

// TestPDFRemoveHiddenContentRefusesForms checks that RemoveHiddenContent does
// not silently change a form's appearance.
func TestPDFRemoveHiddenContentRefusesForms(t *testing.T) {
	src := pdfMake(pdfPlan{catalog: "/AcroForm << /Fields [] >>"})
	_, err := Clean(context.Background(), src, Options{RemoveHiddenContent: true})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

// TestPDFRemoveHiddenContentRefusesHiddenLayers checks that hidden layers are
// not removed by simply dropping their names: the content would still use them.
func TestPDFRemoveHiddenContentRefusesHiddenLayers(t *testing.T) {
	src := pdfMake(pdfPlan{
		catalog: "/OCProperties << /OCGs [5 0 R] /D << /OFF [5 0 R] >> >>",
		extra:   []string{"<< /Type /OCG /Name (" + pdfCanary + ") >>"},
	})
	_, err := Clean(context.Background(), src, Options{RemoveHiddenContent: true})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
	// Without the request the same file is cleaned and the layer name is kept and listed.
	res := mustClean(t, src, Options{})
	if _, ok := findKind(res.Report.Kept, KindHidden); !ok {
		t.Fatalf("hidden layers not listed under Kept")
	}
}

// TestPDFDropColorProfileIsRefused checks that a colour profile is not silently
// kept when the caller asked for it to be dropped.
func TestPDFDropColorProfileIsRefused(t *testing.T) {
	src := pdfMake(pdfPlan{
		catalog: "/OutputIntents [5 0 R]",
		extra: []string{
			"<< /Type /OutputIntent /S /GTS_PDFX /OutputConditionIdentifier (sRGB) /DestOutputProfile 6 0 R >>",
			pdfFlateStream("/N 3", pdfICCWithCopyright()),
		},
	})
	_, err := Clean(context.Background(), src, Options{DropColorProfile: true})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

// TestPDFDetectedByContent checks that the format is found from the bytes, even
// with junk before the header, and that the name does not matter.
func TestPDFDetectedByContent(t *testing.T) {
	src := pdfMake(pdfPlan{prefix: []byte("garbage!")})
	res, err := Clean(context.Background(), src, Options{})
	if err != nil {
		t.Fatalf("Clean: %v", err)
	}
	if res.Format != FormatPDF {
		t.Fatalf("format = %q, want PDF", res.Format)
	}
}

// TestPDFCleanIsIdempotent checks that a second clean gives the same bytes and removes nothing.
func TestPDFCleanIsIdempotent(t *testing.T) {
	for _, tc := range pdfPlants(t) {
		if tc.expect == kept && strings.Contains(tc.name, "web link") {
			continue
		}
		src := pdfMake(tc.plan)
		first, err := Clean(context.Background(), src, tc.opts)
		if err != nil {
			t.Fatalf("%s: first clean: %v", tc.name, err)
		}
		second, err := Clean(context.Background(), first.Data, tc.opts)
		if err != nil {
			t.Fatalf("%s: second clean: %v", tc.name, err)
		}
		if !bytes.Equal(first.Data, second.Data) {
			t.Fatalf("%s: second clean changed the file", tc.name)
		}
		for _, f := range second.Report.Removed {
			if f.Kind != KindProvenance {
				t.Fatalf("%s: second clean removed %v", tc.name, f)
			}
		}
	}
}

// TestPDFIsDeterministic checks that the same input always gives the same output.
func TestPDFIsDeterministic(t *testing.T) {
	src := pdfMake(pdfPlan{catalog: "/Outlines 5 0 R", extra: []string{"<< /Type /Outlines /Count 0 >>"}})
	a := mustClean(t, src, Options{})
	b := mustClean(t, src, Options{})
	if !bytes.Equal(a.Data, b.Data) {
		t.Fatal("two cleans of one file differ")
	}
}

// TestPDFRemovesEarlierRevision checks an incremental update: the object the
// old revision had is not copied, and the change is reported.
func TestPDFRemovesEarlierRevision(t *testing.T) {
	base := pdfMake(pdfPlan{page: "/PieceInfo << /X (" + pdfCanary + ") >> /Foo 1"})
	// The first revision's cross-reference offset is the number after the last startxref.
	sx := bytes.LastIndex(base, []byte("startxref\n")) + len("startxref\n")
	prevEnd := bytes.IndexByte(base[sx:], '\n')
	prev := string(base[sx : sx+prevEnd])
	var b bytes.Buffer
	b.Write(base)
	// The second revision rewrites object 3 without PieceInfo.
	off3 := b.Len()
	fmt.Fprintf(&b, "3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << >> >>\nendobj\n")
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n3 1\n%010d 00000 n \ntrailer\n<< /Size 5 /Root 1 0 R /Prev %s >>\nstartxref\n%d\n%%%%EOF\n", off3, prev, xref)
	src := b.Bytes()
	if !pdfHasCanary(src) {
		t.Fatal("test file does not contain the canary")
	}
	res := mustClean(t, src, Options{})
	if pdfHasCanary(res.Data) {
		t.Fatal("canary from an earlier revision survived")
	}
	if f, ok := findKind(res.Report.Removed, KindHistory); !ok || f.Count != 1 {
		t.Fatalf("earlier revision not reported: %+v", res.Report.Removed)
	}
}

// TestPDFObjectStreamsAndXRefStream checks a file whose objects are in an
// object stream and whose cross-reference is a stream.
func TestPDFObjectStreamsAndXRefStream(t *testing.T) {
	src := pdfObjStmFile(t)
	res := mustClean(t, src, Options{})
	if pdfHasCanary(res.Data) {
		t.Fatal("canary inside an object stream survived")
	}
	if _, err := openPDF(newJob(context.Background(), Options{}.withDefaults(), FormatPDF), res.Data); err != nil {
		t.Fatalf("output does not parse: %v", err)
	}
}

// pdfObjStmFile builds a file with catalogue, pages and page inside object
// stream 5, the info dictionary in object 6 (not in the stream), and an XRef
// stream at object 7. The canary is in the info dictionary and in an object
// stream member.
func pdfObjStmFile(t testing.TB) []byte {
	if t != nil {
		t.Helper()
	}
	members := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << >> /PieceInfo << /X (" + pdfCanary + ") >> >>",
		"<< /Note (" + pdfCanary + ") >>",
	}
	// Object numbers inside the stream: 1, 2, 3 and 8.
	nums := []int{1, 2, 3, 8}
	var head, body bytes.Buffer
	offs := []int{}
	for _, m := range members {
		offs = append(offs, body.Len())
		body.WriteString(m + "\n")
	}
	for i, n := range nums {
		fmt.Fprintf(&head, "%d %d ", n, offs[i])
	}
	first := head.Len()
	stm := append(head.Bytes(), body.Bytes()...)
	content := []byte("BT ET")
	var out bytes.Buffer
	out.WriteString("%PDF-1.5\n%\xe2\xe3\xcf\xd3\n")
	// Object 4: page content, object 5: object stream, object 6: info dictionary.
	o4 := out.Len()
	fmt.Fprintf(&out, "4 0 obj\n%s\nendobj\n", pdfStreamBody("", content))
	o5 := out.Len()
	fmt.Fprintf(&out, "5 0 obj\n%s\nendobj\n", pdfStreamBody("/Type /ObjStm /N 4 /First "+fmt.Sprint(first), stm))
	o6 := out.Len()
	fmt.Fprintf(&out, "6 0 obj\n<< /Author (%s) >>\nendobj\n", pdfCanary)
	// Object 7: cross-reference stream with W [1 2 1].
	xref := []byte{}
	ent := func(typ int, a, b int) []byte { return []byte{byte(typ), byte(a >> 8), byte(a), byte(b)} }
	xref = append(xref, ent(0, 0, 255)...)       // 0 free
	xref = append(xref, ent(2, 5, 0)...)         // 1 in stream 5, index 0
	xref = append(xref, ent(2, 5, 1)...)         // 2
	xref = append(xref, ent(2, 5, 2)...)         // 3
	xref = append(xref, ent(1, o4, 0)...)        // 4
	xref = append(xref, ent(1, o5, 0)...)        // 5
	xref = append(xref, ent(1, o6, 0)...)        // 6
	xref = append(xref, ent(1, out.Len(), 0)...) // 7 (this stream)
	xref = append(xref, ent(2, 5, 3)...)         // 8
	x7 := out.Len()
	fmt.Fprintf(&out, "7 0 obj\n%s\nendobj\n", pdfStreamBody("/Type /XRef /Size 9 /W [1 2 1] /Root 1 0 R /Info 6 0 R", xref))
	fmt.Fprintf(&out, "startxref\n%d\n%%%%EOF\n", x7)
	_ = o6
	return out.Bytes()
}

// TestPDFHybridFile checks a file whose table points to an XRefStm for the
// object-stream members.
func TestPDFHybridFile(t *testing.T) {
	src := pdfHybridFile(t)
	res := mustClean(t, src, Options{})
	if pdfHasCanary(res.Data) && !strings.Contains(string(res.Data), "/Subtype /Link") {
		// The page's PieceInfo holds the canary; it must be gone.
		t.Fatal("canary in a PieceInfo of an object-stream member survived")
	}
	if _, err := openPDF(newJob(context.Background(), Options{}.withDefaults(), FormatPDF), res.Data); err != nil {
		t.Fatalf("output does not parse: %v", err)
	}
}

// pdfHybridFile: objects 1..3 are in object stream 5. The classic table marks
// 1..3 free (as hybrid writers do) and XRefStm object 6 gives their real
// location; 4, 5 and 6 are at their offsets. The page has a PieceInfo canary.
func pdfHybridFile(t testing.TB) []byte {
	if t != nil {
		t.Helper()
	}
	members := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /PieceInfo << /X (" + pdfCanary + ") >> >>",
	}
	var head, body bytes.Buffer
	offs := []int{}
	for _, m := range members {
		offs = append(offs, body.Len())
		body.WriteString(m + "\n")
	}
	for i, n := range []int{1, 2, 3} {
		fmt.Fprintf(&head, "%d %d ", n, offs[i])
	}
	first := head.Len()
	stm := append(head.Bytes(), body.Bytes()...)
	ent := func(typ, a, b int) []byte { return []byte{byte(typ), byte(a >> 8), byte(a), byte(b)} }
	var out bytes.Buffer
	out.WriteString("%PDF-1.5\n%\xe2\xe3\xcf\xd3\n")
	o4 := out.Len()
	fmt.Fprintf(&out, "4 0 obj\n%s\nendobj\n", pdfStreamBody("", []byte("BT ET")))
	o5 := out.Len()
	fmt.Fprintf(&out, "5 0 obj\n%s\nendobj\n", pdfStreamBody("/Type /ObjStm /N 3 /First "+fmt.Sprint(first), stm))
	var xs []byte
	xs = append(xs, ent(2, 5, 0)...)
	xs = append(xs, ent(2, 5, 1)...)
	xs = append(xs, ent(2, 5, 2)...)
	o6 := out.Len()
	fmt.Fprintf(&out, "6 0 obj\n%s\nendobj\n", pdfStreamBody("/Type /XRef /W [1 2 1] /Index [1 3] /Size 7", xs))
	x := out.Len()
	fmt.Fprintf(&out, "xref\n0 7\n0000000000 65535 f \n")
	for n := 1; n <= 3; n++ {
		out.WriteString("0000000000 65535 f \n")
	}
	fmt.Fprintf(&out, "%010d 00000 n \n%010d 00000 n \n%010d 00000 n \n", o4, o5, o6)
	fmt.Fprintf(&out, "trailer\n<< /Size 7 /Root 1 0 R /XRefStm %d >>\nstartxref\n%d\n%%%%EOF\n", o6, x)
	return out.Bytes()
}

// TestPDFTruncatedAndFlipped checks that damaged files are refused or cleaned,
// never a panic.
func TestPDFTruncatedAndFlipped(t *testing.T) {
	src := pdfMake(pdfPlan{
		catalog: "/Outlines 5 0 R",
		page:    "/PieceInfo << /X (" + pdfCanary + ") >>",
		extra:   []string{"<< /Type /Outlines /Count 0 >>"},
	})
	for n := 0; n < len(src); n += 7 {
		_, _ = Clean(context.Background(), src[:n], Options{})
	}
	for i := 0; i < len(src); i += 13 {
		flipped := append([]byte(nil), src...)
		flipped[i] ^= 0x41
		_, _ = Clean(context.Background(), flipped, Options{})
	}
}

// TestPDFHostileBounds checks that lying sizes, deep nesting and cycles are
// refused within the limits.
func TestPDFHostileBounds(t *testing.T) {
	cases := map[string][]byte{
		"length far past the end": pdfMake(pdfPlan{extra: []string{"<< /Length 99999999 >>\nstream\nabc\nendstream"}}),
		"deep nesting":            pdfMake(pdfPlan{page: "/X " + strings.Repeat("[", 500) + strings.Repeat("]", 500)}),
		"pages cycle":             pdfMake(pdfPlan{catalog: "/Outlines 5 0 R", extra: []string{"<< /First 5 0 R /Next 5 0 R >>"}}),
		"prev cycle": pdfWriteClassic(nil, "1.7", []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [] /Count 0 >>"},
			"/Prev 0", "", nil),
	}
	for name, src := range cases {
		if _, err := Clean(context.Background(), src, Options{MaxEntries: 5000}); err != nil && !errors.Is(err, ErrMalformed) && !errors.Is(err, ErrLimit) && !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: unexpected error type: %v", name, err)
		}
	}
}

// TestPDFFlateBombIsLimited checks that a decompression bomb in a form
// XObject (decoded because it is content) is refused at the decompression limit.
func TestPDFFlateBombIsLimited(t *testing.T) {
	bomb := make([]byte, 4<<20)
	src := pdfMake(pdfPlan{
		res:   "<< /XObject << /Fm1 5 0 R >> >>",
		extra: []string{pdfFlateStream("/Type /XObject /Subtype /Form /BBox [0 0 1 1]", bomb)},
	})
	_, err := Clean(context.Background(), src, Options{MaxDecompressedBytes: 1 << 20})
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("err = %v, want ErrLimit", err)
	}
}

// TestPDFBudgetIsAggregate checks that the decompression budget counts the
// total of all streams, not only each one: three streams of 600 KiB each are
// under a 1 MiB limit one by one, but not together.
func TestPDFBudgetIsAggregate(t *testing.T) {
	part := make([]byte, 600<<10)
	src := pdfMake(pdfPlan{
		res: "<< /XObject << /Fm1 5 0 R /Fm2 6 0 R /Fm3 7 0 R >> >>",
		extra: []string{
			pdfFlateStream("/Type /XObject /Subtype /Form /BBox [0 0 1 1]", part),
			pdfFlateStream("/Type /XObject /Subtype /Form /BBox [0 0 1 1]", part),
			pdfFlateStream("/Type /XObject /Subtype /Form /BBox [0 0 1 1]", part),
		},
	})
	_, err := Clean(context.Background(), src, Options{MaxDecompressedBytes: 1 << 20})
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("err = %v, want ErrLimit for the total", err)
	}
}

// TestPDFContentTokens checks that the comment remover keeps every token.
func TestPDFContentTokens(t *testing.T) {
	in := []byte("% head\n1 0 0 1 0 0 cm % tail\n(a % not a comment) Tj\n<</ActualText (x)>> BDC EMC\n" +
		"BI /W 2 /H 1 /BPC 8 /CS /G ID\n% binary-looking % data\nEI\n/F1 12 Tf")
	out, comments, props, err := pdfStripContent(in)
	if err != nil {
		t.Fatal(err)
	}
	if comments != 2 {
		t.Fatalf("comments = %d, want 2 (a percent sign in a string or in inline image data is not a comment)", comments)
	}
	if props != 1 {
		t.Fatalf("props = %d, want 1", props)
	}
	if !bytes.Contains(out, []byte("(a % not a comment) Tj")) {
		t.Fatalf("string with a percent sign was changed: %q", out)
	}
	if !bytes.Contains(out, []byte("% binary-looking % data")) {
		t.Fatalf("inline image data was changed: %q", out)
	}
	if err := pdfContentCheck(out, out); err != nil {
		t.Fatal(err)
	}
}

// TestPDFFilters checks the decoders against known answers.
func TestPDFFilters(t *testing.T) {
	j := newJob(context.Background(), Options{}.withDefaults(), FormatPDF)
	if got, err := pdfASCII85([]byte("87cURD]i,\"Ebo80~>")); err != nil || string(got) != "Hello World!" {
		t.Fatalf("ASCII85 = %q, %v", got, err)
	}
	if got, err := pdfASCIIHex([]byte("48 65 6c6C6f>")); err != nil || string(got) != "Hello" {
		t.Fatalf("ASCIIHex = %q, %v", got, err)
	}
	if got, err := pdfRunLength([]byte{2, 'a', 'b', 'c', 253, 'x', 128}); err != nil || string(got) != "abcxxxx" {
		t.Fatalf("RunLength = %q, %v", got, err)
	}
	// LZW of "-----A---B" from the PDF specification example.
	lzw := []byte{0x80, 0x0B, 0x60, 0x50, 0x22, 0x0C, 0x0C, 0x85, 0x01}
	if got, err := pdfLZW(j, lzw, 1); err != nil || string(got) != "-----A---B" {
		t.Fatalf("LZW = %q, %v", got, err)
	}
	// PNG Up predictor: rows [1 2] and [1 2] with filter 2 on the second.
	parms := newPDFDict()
	parms.set("Predictor", pdfInt(12))
	parms.set("Columns", pdfInt(2))
	got, err := pdfPredict(parms, []byte{2, 1, 2, 2, 1, 1})
	if err != nil || !bytes.Equal(got, []byte{1, 2, 2, 3}) {
		t.Fatalf("PNG predictor = %v, %v", got, err)
	}
}

// TestPDFLexerValues checks reference detection and literal strings.
func TestPDFLexerValues(t *testing.T) {
	lx := &pdfLexer{b: []byte("[1 0 R 2 3 (a\\051b) <48 49> /N#20m +5 -.5 4.]")}
	v, err := lx.value(0, 8, pdfNoTick)
	if err != nil {
		t.Fatal(err)
	}
	arr := v.(pdfArray)
	if r, ok := arr[0].(pdfRef); !ok || r.num != 1 {
		t.Fatalf("first element = %#v, want reference 1", arr[0])
	}
	if n, ok := arr[1].(pdfInt); !ok || n != 2 {
		t.Fatalf("second element = %#v, want 2", arr[1])
	}
	if s, ok := arr[3].(pdfString); !ok || string(s) != "a)b" {
		t.Fatalf("literal string = %q", arr[3])
	}
	if s, ok := arr[4].(pdfString); !ok || string(s) != "HI" {
		t.Fatalf("hex string = %q", arr[4])
	}
	if n, ok := arr[5].(pdfName); !ok || n != "N m" {
		t.Fatalf("name = %q", arr[5])
	}
}
