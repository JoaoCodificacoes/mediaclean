package clean

import (
	"strings"
	"testing"
)

// pdfCanaryKey is an unlisted key whose value is the canary. The allow-list must
// drop it wherever it appears.
const pdfCanaryKey = "/Zcanary (" + pdfCanary + ")"

// pdfWithCanary puts the canary key into every dictionary of text. Streams
// pass their dictionary here before their data is added.
func pdfWithCanary(text string) string {
	return strings.ReplaceAll(text, "<<", "<< "+pdfCanaryKey+" ")
}

// pdfAllTypesDoc returns a document that has every dictionary type the cleaner
// knows, each with an unlisted canary key. The page content has inline
// property lists with the canary too.
func pdfAllTypesDoc(t testing.TB) []byte {
	t.Helper()
	jp := pdfJPEGPlain(t)
	objs := map[int]string{
		1:  "<< /Type /Catalog /Pages 2 0 R /Outlines 10 0 R /Names 11 0 R /ViewerPreferences 12 0 R /PageLabels 13 0 R /MarkInfo 14 0 R /StructTreeRoot 15 0 R /OCProperties 20 0 R /OutputIntents [21 0 R] /AcroForm 30 0 R /Lang (en) /PageMode /UseOutlines /Requirements [] >>",
		2:  "<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		3:  "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 300] /Contents 4 0 R /Resources 5 0 R /Annots [40 0 R 41 0 R 42 0 R 43 0 R 44 0 R 45 0 R] /Group 46 0 R /Trans 47 0 R /StructParents 0 /Tabs /S /Dur 2 >>",
		4:  pdfStreamBody("", []byte("BT /F1 12 Tf 10 10 Td (Hi) Tj ET /MC0 BDC EMC /Span << /ActualText (t) /E (e) >> BDC EMC q 100 0 0 50 0 0 cm /Im1 Do Q q /Fm1 Do Q /G1 gs /P1 scn 0 0 m 1 1 l S EMC")),
		5:  "<< /Font << /F1 6 0 R /F2 7 0 R >> /XObject << /Im1 8 0 R /Fm1 9 0 R >> /ExtGState << /G1 16 0 R >> /Pattern << /P1 17 0 R /P2 18 0 R >> /Shading << /Sh1 19 0 R >> /ColorSpace << /CS1 22 0 R /CS2 23 0 R >> /Properties << /MC0 24 0 R >> /ProcSet [/PDF /Text] >>",
		6:  "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /FirstChar 32 /LastChar 32 /Widths [500] /FontDescriptor 25 0 R /Encoding 26 0 R /Name /F1X >>",
		7:  "<< /Type /Font /Subtype /Type0 /BaseFont /X /Encoding /Identity-H /DescendantFonts [27 0 R] /ToUnicode 28 0 R >>",
		8:  pdfStreamBody(pdfWithCanary("/Type /XObject /Subtype /Image /Width 16 /Height 12 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /SMask 29 0 R /Name /Im1X /Decode [0 1 0 1 0 1]"), jp),
		9:  pdfFlateStream(pdfWithCanary("/Type /XObject /Subtype /Form /BBox [0 0 50 50] /Resources << /Font << /F1 6 0 R >> >> /Group 46 0 R"), []byte("BT /F1 9 Tf (x) Tj ET")),
		10: "<< /Type /Outlines /First 31 0 R /Last 31 0 R /Count 1 >>",
		11: "<< /Dests 32 0 R >>",
		12: "<< /HideToolbar false /Direction /L2R /NumCopies 1 >>",
		13: "<< /Nums [0 << /S /D >>] >>",
		14: "<< /Marked true >>",
		15: "<< /Type /StructTreeRoot /K [33 0 R] /RoleMap << /Foo /P >> >>",
		16: "<< /Type /ExtGState /LW 2 /CA 0.5 /SMask << /Type /Mask /S /Luminosity /G 9 0 R >> /TR 56 0 R >>",
		17: pdfStreamBody(pdfWithCanary("/Type /Pattern /PatternType 1 /PaintType 1 /TilingType 1 /BBox [0 0 10 10] /XStep 10 /YStep 10 /Resources << >>"), []byte("0 0 1 rg 0 0 5 5 re f")),
		18: "<< /Type /Pattern /PatternType 2 /Shading 19 0 R >>",
		19: "<< /ShadingType 2 /ColorSpace /DeviceRGB /Coords [0 0 1 1] /Function 35 0 R /Extend [true true] >>",
		20: "<< /OCGs [36 0 R] /D 37 0 R >>",
		21: "<< /Type /OutputIntent /S /GTS_PDFX /OutputConditionIdentifier (sRGB) /DestOutputProfile 38 0 R >>",
		22: "[/ICCBased 39 0 R]",
		23: "[/Indexed /DeviceRGB 1 41 0 R]",
		24: "<< /MCID 0 /ActualText (x) /Foo (y) >>",
		25: "<< /Type /FontDescriptor /FontName /Helvetica /Flags 32 /FontBBox [0 0 1 1] /ItalicAngle 0 /Ascent 1 /Descent 0 /CapHeight 1 /StemV 80 /FontFile2 42 0 R >>",
		26: "<< /Type /Encoding /BaseEncoding /WinAnsiEncoding /Differences [32 /space] >>",
		27: "<< /Type /Font /Subtype /CIDFontType2 /BaseFont /X /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /FontDescriptor 25 0 R /DW 1000 /W [1 [500]] /CIDToGIDMap /Identity >>",
		28: pdfStreamBody(pdfWithCanary("/Type /CMap /CMapName /X-Map"), []byte("/CIDInit /ProcSet findresource begin 12 dict begin begincmap endcmap")),
		29: pdfFlateStream(pdfWithCanary("/Type /XObject /Subtype /Image /Width 16 /Height 12 /ColorSpace /DeviceGray /BitsPerComponent 8"), make([]byte, 16*12)),
		30: "<< /Fields [50 0 R] /NeedAppearances false /DR << /Font << /Helv 6 0 R >> >> /DA (/Helv 0 Tf 0 g) /Q 0 /SigFlags 0 >>",
		31: "<< /Title (Chapter) /Parent 10 0 R /Dest [3 0 R /Fit] /Count 0 /SE 53 0 R /C [1 0 0] /F 2 >>",
		32: "<< /Names [(d1) [3 0 R /Fit]] >>",
		33: "<< /Type /StructElem /S /P /P 15 0 R /K [34 0 R] /Pg 3 0 R /Alt (alt text) /ActualText (act) /Lang (en) /T (title) >>",
		34: "<< /Type /MCR /Pg 3 0 R /MCID 0 >>",
		35: "<< /FunctionType 2 /Domain [0 1] /C0 [1 0 0] /C1 [0 0 1] /N 1 >>",
		36: "<< /Type /OCG /Name (Layer) /Usage 52 0 R /Intent /View >>",
		37: "<< /Name (Default) /BaseState /ON /ON [36 0 R] /Order [36 0 R] /Creator (App) >>",
		38: pdfFlateStream(pdfWithCanary("/N 3"), testICC("out")),
		39: pdfFlateStream(pdfWithCanary("/N 3 /Alternate /DeviceRGB"), testICC("cs")),
		40: "<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /Border [0 0 1] /A 53 0 R /QuadPoints [0 0 1 0 0 1 1 1] /H /I >>",
		41: "<< /Type /Annot /Subtype /Text /Rect [0 0 10 10] /Contents (note) /Open false /Name /Note /T (author) /M (D:20200101) /Subj (subj) /NM (nm) /RC (<p>rich</p>) >>",
		42: "<< /Type /Annot /Subtype /Widget /Rect [0 0 10 10] /FT /Tx /T (fld) /V (val) /DV (def) /TU (alt) /MK << /BG [1 1 1] >> /DA (/Helv 0 Tf 0 g) /Parent 50 0 R /P 3 0 R >>",
		43: "<< /Type /Annot /Subtype /Popup /Rect [0 0 10 10] /Parent 41 0 R /Open false >>",
		44: "<< /Type /Annot /Subtype /Highlight /Rect [0 0 10 10] /QuadPoints [0 0 1 0 0 1 1 1] /C [1 1 0] /IRT 41 0 R /RT /R >>",
		45: "<< /Type /Annot /Subtype /Ink /Rect [0 0 10 10] /InkList [[0 0 1 1]] /BS << /W 1 >> >>",
		46: "<< /Type /Group /S /Transparency /CS /DeviceRGB /I false /K false >>",
		47: "<< /Type /Trans /S /Dissolve /D 1 >>",
		50: "<< /FT /Tx /T (parent) /Kids [42 0 R] >>",
		52: "<< /Print << /Subtype /Production /PrintState /ON >> /View << /ViewState /ON >> /Language << /Lang (en) >> >>",
		53: "<< /Type /Action /S /GoTo /D [3 0 R /Fit] >>",
		56: pdfStreamBody(pdfWithCanary("/FunctionType 0 /Domain [0 1] /Range [0 1] /Size [2] /BitsPerSample 8"), []byte{0, 255}),
	}
	// Each dictionary gets the canary key. The page content's inline property
	// list gets it too, and the content stream is built from the marked text.
	objs[1] = pdfWithCanary(strings.Replace(objs[1], " /Requirements [] ", " ", 1))
	objs[3] = pdfWithCanary(objs[3])
	objs[4] = pdfStreamBody("", []byte(pdfWithCanary(strings.TrimSuffix(strings.TrimPrefix(objs[4], "<< /Length 0 >>\nstream\n"), "\nendstream"))))
	for _, k := range []int{2, 5, 6, 7, 10, 11, 12, 13, 14, 15, 16, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 30, 31, 32, 33, 34, 35, 36, 37, 40, 41, 42, 43, 44, 45, 46, 47, 50, 52, 53} {
		objs[k] = pdfWithCanary(objs[k])
	}
	n := 0
	for k := range objs {
		if k > n {
			n = k
		}
	}
	list := make([]string, 0, n)
	for i := 1; i <= n; i++ {
		o, ok := objs[i]
		if !ok {
			o = "null"
		}
		list = append(list, o)
	}
	return pdfWriteClassic(nil, "1.7", list, "", "", nil)
}

// TestPDFEveryDictionaryDropsUnlistedKeys puts a canary under an unlisted key in
// every dictionary of a document with all the dictionary types. None of the
// canaries may survive, and the document must still clean.
func TestPDFEveryDictionaryDropsUnlistedKeys(t *testing.T) {
	src := pdfAllTypesDoc(t)
	res := mustClean(t, src, Options{})
	if pdfHasCanary(res.Data) {
		t.Fatalf("a canary under an unlisted key survived")
	}
	if strings.Count(string(src), pdfCanary) < 40 {
		t.Fatalf("test document has too few canaries (%d): the generator lost dictionaries", strings.Count(string(src), pdfCanary))
	}
}

// TestPDFListedKeysAreKept checks the keys the cleaner keeps on purpose survive
// in the output: text for accessibility and visible text.
func TestPDFListedKeysAreKept(t *testing.T) {
	res := mustClean(t, pdfAllTypesDoc(t), Options{})
	out := string(res.Data)
	for _, want := range []string{"/Contents", "/RC", "/TU", "/DV", "/Title", "/ActualText", "/Alt", "/Lang"} {
		if !strings.Contains(out, want) {
			t.Errorf("listed key %s was dropped", want)
		}
	}
	for _, gone := range []string{"/Subj", "/SE ", "/Creator", "/Name /F1X", "/Name /Im1X", "/SigFlags", "/Zcanary"} {
		if strings.Contains(out, gone) {
			t.Errorf("unlisted key %s survived", gone)
		}
	}
	if !strings.Contains(out, "/MCID") {
		t.Errorf("MCID of a marked-content property list was dropped")
	}
}

// TestPDFActionJavaScriptKeyDropped checks that a JavaScript key inside an
// action of another type is dropped: the allow-list keeps no script.
func TestPDFActionJavaScriptKeyDropped(t *testing.T) {
	src := pdfMake(pdfPlan{
		page: "/Annots [5 0 R]",
		extra: []string{
			"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /A << /S /GoTo /D [3 0 R /Fit] /JS (" + pdfCanary + ") >> >>",
		},
	})
	res := mustClean(t, src, Options{})
	if pdfHasCanary(res.Data) {
		t.Fatal("JavaScript key inside a GoTo action survived")
	}
}

// TestPDFAnnotationAuthorDropped checks that a markup annotation's author (T)
// is dropped, while a form field's name (T) is kept.
func TestPDFAnnotationAuthorDropped(t *testing.T) {
	src := pdfMake(pdfPlan{
		page: "/Annots [5 0 R]",
		extra: []string{
			"<< /Type /Annot /Subtype /Text /Rect [0 0 10 10] /Contents (note) /T (" + pdfCanary + ") >>",
		},
	})
	res := mustClean(t, src, Options{})
	if pdfHasCanary(res.Data) {
		t.Fatal("annotation author survived")
	}
}
