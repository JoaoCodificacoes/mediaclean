package clean

import (
	"bytes"
	"context"
	"crypto/sha1"
	"errors"
	"regexp"
	"strings"
	"testing"
)

const epubOPFTemplate = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE package PUBLIC "-//IDPF//DTD" "http://example.invalid/opf.dtd">
<!-- ` + canary + `-opfcomment -->
<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="uid">
<metadata xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:opf="http://www.idpf.org/2007/opf">
<dc:identifier id="uid" opf:scheme="` + canary + `-scheme">%s</dc:identifier>
<dc:identifier>isbn:` + canary + `-isbn</dc:identifier>
<dc:title>Test book</dc:title>
<dc:language>en</dc:language>
<dc:creator opf:role="aut">` + canary + `-creator</dc:creator>
<dc:contributor>` + canary + `-contrib</dc:contributor>
<dc:publisher>` + canary + `-publisher</dc:publisher>
<dc:date>2019-01-01</dc:date>
<dc:description>` + canary + `-description</dc:description>
<dc:subject>` + canary + `-subject</dc:subject>
<dc:rights>` + canary + `-rights</dc:rights>
<meta property="dcterms:modified">2021-05-06T07:08:09Z</meta>
<meta name="calibre:series" content="` + canary + `-calibre"/>
<meta name="Sigil_version" content="` + canary + `-sigil"/>
<meta property="belongs-to-collection" id="c1">` + canary + `-collection</meta>
<meta name="cover" content="cover-img"/>
</metadata>
<manifest>
<item id="c1" href="text/chap1.xhtml" media-type="application/xhtml+xml"/>
<item id="css" href="style/style.css" media-type="text/css"/>
<item id="img" href="img/pic.png" media-type="image/png"/>
<item id="cover-img" href="img/cover.png" media-type="image/png"/>
<item id="ncx" href="toc.ncx" media-type="application/x-dtbncx+xml"/>
<item id="f1" href="fonts/f1.otf" media-type="font/otf"/>
</manifest>
<spine toc="ncx"><itemref idref="c1"/></spine>
</package>`

const epubNCXXML = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE ncx PUBLIC "-//NISO//DTD ncx 2005-1//EN" "http://example.invalid/ncx.dtd">
<ncx xmlns="http://www.daisy.org/z3986/2005/ncx/" version="2005-1">
<head>
<meta name="dtb:uid" content="%s"/>
<meta name="dtb:depth" content="1"/>
<meta name="calibre:` + canary + `" content="x"/>
</head>
<docTitle><text>Test book</text></docTitle>
<docAuthor><text>` + canary + `-docauthor</text></docAuthor>
<navInfo><text>` + canary + `-navinfo</text></navInfo>
<navMap><navPoint id="p1" playOrder="1"><navLabel><text>Start</text></navLabel><content src="text/chap1.xhtml"/></navPoint></navMap>
</ncx>`

const epubChapterXML = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE html PUBLIC "-//W3C//DTD XHTML 1.1//EN" "http://example.invalid/xhtml11.dtd">
<?xml-stylesheet href="` + canary + `-pi.css"?>
<!-- ` + canary + `-chapcomment -->
<html xmlns="http://www.w3.org/1999/xhtml" xml:lang="en">
<head>
<title>Chapter one</title>
<meta name="author" content="` + canary + `-meta-author"/>
<meta name="generator" content="` + canary + `-generator"/>
<meta charset="utf-8"/>
<meta name="viewport" content="width=device-width"/>
</head>
<body><p>Spine text <a href="../text/chap1.xhtml#x">link</a> &amp; &#233;</p></body>
</html>`

const epubCSS = `/* ` + canary + `-css-comment */
p { color: red; } /* another ` + canary + `-css2 */
a[href$="/*x"]::after { content: "/* kept */"; }`

// epubTestFiles returns the members of a planted EPUB and their order.
func epubTestFiles(t testing.TB) (map[string][]byte, []string) {
	t.Helper()
	png := tinyPNGWithText(t, canary+"-pngtext")
	files := map[string][]byte{
		"mimetype":               []byte(epubMIME),
		"META-INF/container.xml": []byte(`<?xml version="1.0"?><container xmlns="urn:oasis:names:tc:opendocument:xmlns:container" version="1.0"><rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`),
		"META-INF/com.apple.ibooks.display-options.xml": []byte(`<display>` + canary + `-apple</display>`),
		"META-INF/signatures.xml":                       []byte(`<signatures>` + canary + `-sig</signatures>`),
		"OEBPS/content.opf":                             []byte(strings.Replace(epubOPFTemplate, "%s", "urn:uuid:"+"11111111-2222-4333-8444-555555555555", 1)),
		"OEBPS/toc.ncx":                                 []byte(strings.Replace(epubNCXXML, "%s", "urn:uuid:11111111-2222-4333-8444-555555555555", 1)),
		"OEBPS/text/chap1.xhtml":                        []byte(epubChapterXML),
		"OEBPS/style/style.css":                         []byte(epubCSS),
		"OEBPS/img/pic.png":                             png,
		"OEBPS/img/cover.png":                           png,
		"OEBPS/fonts/f1.otf":                            append([]byte("\x00\x01\x00\x00"), bytes.Repeat([]byte{7}, 64)...),
		"iTunesMetadata.plist":                          []byte(`<plist>` + canary + `-itunes</plist>`),
		"calibre_bookmarks.txt":                         []byte(canary + "-bookmark"),
	}
	order := []string{
		"mimetype", "META-INF/container.xml", "META-INF/com.apple.ibooks.display-options.xml", "META-INF/signatures.xml",
		"OEBPS/content.opf", "OEBPS/toc.ncx", "OEBPS/text/chap1.xhtml", "OEBPS/style/style.css",
		"OEBPS/img/pic.png", "OEBPS/img/cover.png", "OEBPS/fonts/f1.otf", "iTunesMetadata.plist", "calibre_bookmarks.txt",
	}
	return files, order
}

// epubPackage writes a ZIP with a stored mimetype and deflated members. The
// archive comment carries the canary too.
func epubPackage(t testing.TB, files map[string][]byte, order []string) []byte {
	t.Helper()
	return odfPackage(t, files, order, true)
}

// Every place a planted EPUB can hold hidden data is planted: package metadata,
// the identifier, NCX author and navigation info, head metadata, comments,
// processing instructions, the DOCTYPE, CSS comments, package files, unlisted
// members, the archive comment and bytes after the end record.
func TestEPUBPlantedRemoved(t *testing.T) {
	files, order := epubTestFiles(t)
	res := mustClean(t, epubPackage(t, files, order), Options{})
	if res.Format != FormatEPUB {
		t.Fatalf("format = %s, want EPUB", res.Format)
	}
	// The picture cleaner removes its text chunk. The font is kept without
	// cleaning, and its bytes do not carry the canary.
	assertNoCanary(t, res.Data, "EPUB default options")
	members := unzipAll(t, res.Data)
	opf := string(members["OEBPS/content.opf"])
	if !strings.Contains(opf, "Test book") || !strings.Contains(opf, "<dc:language>en</dc:language>") {
		t.Errorf("title or language lost from OPF")
	}
	id := cleanedIdentifier(t, opf)
	if id == "" {
		t.Fatalf("identifier is not the content-derived mediaclean form")
	}
	if !strings.Contains(string(members["OEBPS/toc.ncx"]), id) {
		t.Errorf("NCX dtb:uid does not carry the same identifier as the OPF")
	}
	if strings.Contains(opf, "scheme") {
		t.Errorf("identifier scheme describes the old identifier and must go")
	}
	if _, ok := members["iTunesMetadata.plist"]; ok {
		t.Errorf("iTunesMetadata.plist kept")
	}
	if _, ok := members["META-INF/signatures.xml"]; ok {
		t.Errorf("signatures kept")
	}
	if !strings.Contains(string(members["OEBPS/text/chap1.xhtml"]), "Spine text") {
		t.Errorf("spine text lost")
	}
}

// Spine text, reading order and links are the same before and after.
func TestEPUBContentUnchanged(t *testing.T) {
	files, order := epubTestFiles(t)
	res := mustClean(t, epubPackage(t, files, order), Options{})
	out := string(unzipAll(t, res.Data)["OEBPS/text/chap1.xhtml"])
	// The fixture links to an identifier the package does not hold. The fragment is
	// removed and the link to the chapter stays.
	if !strings.Contains(out, `href="../text/chap1.xhtml"`) || strings.Contains(out, "#x") {
		t.Errorf("link to a missing identifier not reduced to the chapter: %s", out)
	}
	for _, want := range []string{"Spine text", "link", "&amp;", "é", "<title>Chapter one</title>"} {
		if !strings.Contains(out, want) {
			t.Errorf("chapter lost %q", want)
		}
	}
	if !strings.HasPrefix(out, "<?xml") || !strings.Contains(out, "<!DOCTYPE html>") {
		t.Errorf("XHTML should carry the HTML5 doctype and the declaration")
	}
	css := string(unzipAll(t, res.Data)["OEBPS/style/style.css"])
	// The sheet is written by the shared filter, so spacing may differ; the string
	// literals must be intact.
	if !strings.Contains(css, `"/* kept */"`) || !strings.Contains(css, `a[href$="/*x"]`) {
		t.Errorf("CSS comment stripping touched a string literal: %q", css)
	}
}

// Cleaning a cleaned book changes nothing and its report removes nothing.
func TestEPUBIdempotent(t *testing.T) {
	files, order := epubTestFiles(t)
	first := mustClean(t, epubPackage(t, files, order), Options{})
	second := mustClean(t, first.Data, Options{})
	if !bytes.Equal(first.Data, second.Data) {
		t.Errorf("second clean changed the book")
	}
	if len(second.Report.Removed) != 0 {
		t.Errorf("second report removes %v", second.Report.Removed)
	}
}

// Obfuscated fonts are re-keyed: the font decodes with the key of the new
// identifier, and to the same bytes as before. The key rule (SHA-1 of the
// identifier) is the one the EPUB 3 sample files confirm.
func TestEPUBObfuscatedFontRekeyed(t *testing.T) {
	files, order := epubTestFiles(t)
	files["OEBPS/content.opf"] = []byte(strings.Replace(epubOPFTemplate, "%s", "code.example.book-1", 1))
	font := append([]byte("\x00\x01\x00\x00"), bytes.Repeat([]byte("font-table-"), 200)...)
	files["OEBPS/fonts/f1.otf"] = xorPrefixForTest(font, sha1Test("code.example.book-1"))
	files["META-INF/encryption.xml"] = []byte(`<encryption xmlns="urn:oasis:names:tc:opendocument:xmlns:container" xmlns:enc="http://www.w3.org/2001/04/xmlenc#"><enc:EncryptedData><enc:EncryptionMethod Algorithm="http://www.idpf.org/2008/embedding"/><enc:CipherData><enc:CipherReference URI="OEBPS/fonts/f1.otf"/></enc:CipherData></enc:EncryptedData></encryption>`)
	order = append(order, "META-INF/encryption.xml")
	res := mustClean(t, epubPackage(t, files, order), Options{})
	got := unzipAll(t, res.Data)["OEBPS/fonts/f1.otf"]
	id := cleanedIdentifier(t, string(unzipAll(t, res.Data)["OEBPS/content.opf"]))
	want := xorPrefixForTest(font, sha1Test(id))
	if !bytes.Equal(got, want) {
		t.Fatalf("font not re-obfuscated with the identifier of the cleaned book")
	}
	if bytes.Contains(res.Data, []byte("code.example.book-1")) {
		t.Errorf("old identifier survives")
	}
}

// A font whose key cannot be found is refused, not re-keyed blindly.
func TestEPUBFontWithUnknownKeyRefused(t *testing.T) {
	files, order := epubTestFiles(t)
	files["OEBPS/content.opf"] = []byte(strings.Replace(epubOPFTemplate, "%s", "code.example.book-2", 1))
	files["OEBPS/fonts/f1.otf"] = bytes.Repeat([]byte{0x5a}, 2048)
	files["META-INF/encryption.xml"] = []byte(`<encryption xmlns="urn:oasis:names:tc:opendocument:xmlns:container" xmlns:enc="http://www.w3.org/2001/04/xmlenc#"><enc:EncryptedData><enc:EncryptionMethod Algorithm="http://www.idpf.org/2008/embedding"/><enc:CipherData><enc:CipherReference URI="OEBPS/fonts/f1.otf"/></enc:CipherData></enc:EncryptedData></encryption>`)
	order = append(order, "META-INF/encryption.xml")
	_, err := Clean(context.Background(), epubPackage(t, files, order), Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

// Rights management and any encryption other than the font scheme refuse the book.
func TestEPUBDRMRefused(t *testing.T) {
	cases := map[string]func(files map[string][]byte, order *[]string){
		"rights.xml": func(f map[string][]byte, o *[]string) {
			f["META-INF/rights.xml"] = []byte(`<rights/>`)
			*o = append(*o, "META-INF/rights.xml")
		},
		"real encryption": func(f map[string][]byte, o *[]string) {
			f["META-INF/encryption.xml"] = []byte(`<encryption xmlns="urn:oasis:names:tc:opendocument:xmlns:container" xmlns:enc="http://www.w3.org/2001/04/xmlenc#"><enc:EncryptedData><enc:EncryptionMethod Algorithm="http://www.w3.org/2001/04/xmlenc#aes128-cbc"/><enc:CipherData><enc:CipherReference URI="OEBPS/text/chap1.xhtml"/></enc:CipherData></enc:EncryptedData></encryption>`)
			*o = append(*o, "META-INF/encryption.xml")
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			files, order := epubTestFiles(t)
			mutate(files, &order)
			_, err := Clean(context.Background(), epubPackage(t, files, order), Options{})
			if !errors.Is(err, ErrEncrypted) {
				t.Fatalf("err = %v, want ErrEncrypted", err)
			}
		})
	}
}

// A DOCTYPE with an entity declaration is never expanded.
func TestEPUBEntityNotExpanded(t *testing.T) {
	files, order := epubTestFiles(t)
	files["OEBPS/text/chap1.xhtml"] = []byte(`<?xml version="1.0"?><!DOCTYPE html [<!ENTITY boom "` + canary + `">]><html xmlns="http://www.w3.org/1999/xhtml"><body>&boom;</body></html>`)
	_, err := Clean(context.Background(), epubPackage(t, files, order), Options{})
	if err == nil {
		t.Fatal("an entity reference the cleaner does not define must refuse the book")
	}
}

// A manifest item that is missing from the archive refuses the book.
func TestEPUBMissingManifestItemRefused(t *testing.T) {
	files, order := epubTestFiles(t)
	delete(files, "OEBPS/style/style.css")
	order = []string{"mimetype", "META-INF/container.xml", "OEBPS/content.opf", "OEBPS/toc.ncx", "OEBPS/text/chap1.xhtml", "OEBPS/img/pic.png", "OEBPS/img/cover.png", "OEBPS/fonts/f1.otf"}
	_, err := Clean(context.Background(), epubPackage(t, files, order), Options{})
	if !errors.Is(err, ErrMalformed) {
		t.Fatalf("err = %v, want ErrMalformed", err)
	}
}

// A media type this cleaner does not handle refuses the book.
func TestEPUBUnknownMediaTypeRefused(t *testing.T) {
	files, order := epubTestFiles(t)
	files["OEBPS/content.opf"] = []byte(strings.Replace(epubOPFTemplate, `<item id="css"`, `<item id="x" href="x.bin" media-type="application/x-weird"/><item id="css"`, 1))
	files["OEBPS/x.bin"] = []byte("data")
	order = append(order, "OEBPS/x.bin")
	_, err := Clean(context.Background(), epubPackage(t, files, order), Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

// sha1Test is the key derivation the test oracle uses: SHA-1 of the identifier
// with white space removed.
func sha1Test(id string) []byte {
	sum := sha1.Sum([]byte(strings.Join(strings.Fields(id), "")))
	return sum[:]
}

// xorPrefixForTest XORs the first 1040 bytes with key, as the IDPF scheme does.
func xorPrefixForTest(data, key []byte) []byte {
	out := append([]byte(nil), data...)
	for i := 0; i < len(out) && i < 1040; i++ {
		out[i] ^= key[i%len(key)]
	}
	return out
}

// stripCSSComments is checked directly on tricky input.
func TestStripCSSComments(t *testing.T) {
	cases := map[string]string{
		"a{} /* x */ b{}": "a{}   b{}",
		`c: "/* not */";`: `c: "/* not */";`,
		"d /* open":       "d  ",
	}
	for in, want := range cases {
		got, _ := stripCSSComments([]byte(in))
		if strings.Join(strings.Fields(string(got)), " ") != strings.Join(strings.Fields(want), " ") {
			t.Errorf("stripCSSComments(%q) = %q, want %q", in, got, want)
		}
	}
}

// cleanedIdentifier returns the dc:identifier text of an OPF written by the
// cleaner, or "" if it is not in the mediaclean form.
func cleanedIdentifier(t testing.TB, opf string) string {
	t.Helper()
	m := regexp.MustCompile(`urn:mediaclean:[0-9a-f]{32}`).FindString(opf)
	return m
}

// Two books with different content get different identifiers, so reading apps
// that key the library on the identifier do not merge them. The same book
// cleaned twice gets the same identifier.
func TestEPUBIdentifierFromContent(t *testing.T) {
	files, order := epubTestFiles(t)
	a := unzipAll(t, mustClean(t, epubPackage(t, files, order), Options{}).Data)["OEBPS/content.opf"]
	files["OEBPS/text/chap1.xhtml"] = []byte(strings.Replace(string(files["OEBPS/text/chap1.xhtml"]), "<p>", "<p>Another sentence. ", 1))
	b := unzipAll(t, mustClean(t, epubPackage(t, files, order), Options{}).Data)["OEBPS/content.opf"]
	ida, idb := cleanedIdentifier(t, string(a)), cleanedIdentifier(t, string(b))
	if ida == "" || idb == "" || ida == idb {
		t.Fatalf("identifiers %q and %q must be distinct content-derived values", ida, idb)
	}
	again := unzipAll(t, mustClean(t, epubPackage(t, files, order), Options{}).Data)["OEBPS/content.opf"]
	if cleanedIdentifier(t, string(again)) != idb {
		t.Errorf("identifier of the same book changed between runs")
	}
}

// An element the package vocabulary does not define is removed from the package
// document and from the navigation document, not only from the content.
func TestEPUBUnknownPackageElementsRemoved(t *testing.T) {
	files, order := epubTestFiles(t)
	opf := string(files["OEBPS/content.opf"])
	ncx := string(files["OEBPS/toc.ncx"])
	if !strings.Contains(ncx, "<navMap>") {
		t.Fatal("fixture has no navMap")
	}
	if !strings.Contains(opf, "<spine") {
		t.Fatal("fixture has no spine element")
	}
	files["OEBPS/content.opf"] = []byte(strings.Replace(opf, "<spine", "<x-canary7731>"+canary+"</x-canary7731><spine", 1))
	files["OEBPS/toc.ncx"] = []byte(strings.Replace(ncx, "<navMap>", "<navMap><x-canary7731/>", 1))
	res := mustClean(t, epubPackage(t, files, order), Options{})
	all := unzipAll(t, res.Data)
	for _, name := range []string{"OEBPS/content.opf", "OEBPS/toc.ncx"} {
		if bytes.Contains(all[name], []byte("x-canary7731")) {
			t.Errorf("%s kept an element outside the vocabulary: %s", name, all[name])
		}
	}
}
