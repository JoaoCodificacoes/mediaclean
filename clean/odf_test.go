package clean

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

const odfMetaXML = `<?xml version="1.0" encoding="UTF-8"?>
<office:document-meta xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:meta="urn:oasis:names:tc:opendocument:xmlns:meta:1.0" xmlns:dc="http://purl.org/dc/elements/1.1/" office:version="1.2">
<office:meta>
<meta:initial-creator>` + canary + `-initial</meta:initial-creator>
<dc:creator>` + canary + `-creator</dc:creator>
<meta:creation-date>2020-01-02T03:04:05</meta:creation-date>
<dc:date>2021-02-03T04:05:06</dc:date>
<meta:generator>LibreOffice ` + canary + `-generator</meta:generator>
<meta:editing-cycles>7</meta:editing-cycles>
<meta:editing-duration>PT1H</meta:editing-duration>
<meta:document-statistic meta:word-count="12"/>
<dc:title>Quarterly report</dc:title>
<dc:subject>` + canary + `-subject</dc:subject>
<meta:keyword>` + canary + `-keyword</meta:keyword>
<dc:language>en-GB</dc:language>
<meta:user-defined meta:name="Client">` + canary + `-userdef</meta:user-defined>
</office:meta>
</office:document-meta>`

const odfSettingsXML = `<?xml version="1.0" encoding="UTF-8"?>
<office:document-settings xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:config="urn:oasis:names:tc:opendocument:xmlns:config:1.0" office:version="1.2">
<office:settings>
<config:config-item-set config:name="ooo:view-settings">
<config:config-item config:name="ViewAreaTop" config:type="int">0</config:config-item>
<config:config-item config:name="CursorPosition" config:type="string">` + canary + `-cursor</config:config-item>
</config:config-item-set>
<config:config-item-set config:name="ooo:configuration-settings">
<config:config-item config:name="PrinterName" config:type="string">` + canary + `-printer</config:config-item>
<config:config-item config:name="PrinterSetup" config:type="base64Binary">` + canary + `-setup</config:config-item>
<config:config-item config:name="LastExportPath" config:type="string">file:///home/` + canary + `-path/doc.pdf</config:config-item>
<config:config-item config:name="AddParaTableSpacing" config:type="boolean">true</config:config-item>
</config:config-item-set>
</office:settings>
</office:document-settings>`

// odfContentXML has a body paragraph (content, must stay), an annotation and a
// tracked change with authors and dates, and a speaker-note-free body.
const odfContentXML = `<?xml version="1.0" encoding="UTF-8"?>
<!-- ` + canary + `-comment -->
<office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0" xmlns:meta="urn:oasis:names:tc:opendocument:xmlns:meta:1.0" xmlns:draw="urn:oasis:names:tc:opendocument:xmlns:drawing:1.0" xmlns:svg="urn:oasis:names:tc:opendocument:xmlns:svg-compatible:1.0" xmlns:xlink="http://www.w3.org/1999/xlink" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:script="http://openoffice.org/2000/script" xmlns:loext="urn:org:documentfoundation:names:experimental:office:xmlns:loext:1.0" office:version="1.2">
<office:scripts><office:script script:language="ooo:Basic"><ooo:libraries xmlns:ooo="http://openoffice.org/2004/office"/></office:script></office:scripts>
<office:body><office:text>
<text:tracked-changes>
<text:changed-region text:id="ct1"><text:insertion><office:change-info><dc:creator>` + canary + `-track</dc:creator><dc:date>2022-03-04T05:06:07</dc:date></office:change-info></text:insertion></text:changed-region>
</text:tracked-changes>
<text:p text:style-name="P1" loext:rsid="` + canary + `-rsid">Visible body text one <text:change-start text:change-id="ct1"/>inserted<text:change-end text:change-id="ct1"/>.</text:p>
<text:p><office:annotation><dc:creator>` + canary + `-annot</dc:creator><meta:creator-initials>` + canary + `-init</meta:creator-initials><dc:date>2022-03-04T05:06:08</dc:date><text:p>Annotation text</text:p></office:annotation>Visible body text two.</text:p>
<text:variable-decls><text:user-field-decl office:name="Client" office:value-type="string" office:string-value="Visible name"/></text:variable-decls>
<text:p><draw:frame draw:name="Logo" svg:width="2cm" svg:height="2cm"><draw:image xlink:href="Pictures/image1.png" xlink:type="simple" xlink:show="embed" xlink:actuate="onLoad"/></draw:frame></text:p>
</office:text></office:body>
</office:document-content>`

const odfStylesXML = `<?xml version="1.0" encoding="UTF-8"?>
<office:document-styles xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:style="urn:oasis:names:tc:opendocument:xmlns:style:1.0" xmlns:fo="urn:oasis:names:tc:opendocument:xmlns:xsl-fo-compatible:1.0" office:version="1.2"><office:styles><style:default-style style:family="paragraph"/></office:styles></office:document-styles>`

const odfManifestXML = `<?xml version="1.0" encoding="UTF-8"?>
<manifest:manifest xmlns:manifest="urn:oasis:names:tc:opendocument:xmlns:manifest:1.0" manifest:version="1.2">
<manifest:file-entry manifest:full-path="/" manifest:version="1.2" manifest:media-type="application/vnd.oasis.opendocument.text"/>
<manifest:file-entry manifest:full-path="Thumbnails/thumbnail.png" manifest:media-type="image/png"/>
<manifest:file-entry manifest:full-path="Pictures/image1.png" manifest:media-type="image/png"/>
<manifest:file-entry manifest:full-path="Object 1/" manifest:media-type="application/vnd.oasis.opendocument.chart"/>
<manifest:file-entry manifest:full-path="Object 1/content.xml" manifest:media-type="text/xml"/>
<manifest:file-entry manifest:full-path="content.xml" manifest:media-type="text/xml"/>
<manifest:file-entry manifest:full-path="styles.xml" manifest:media-type="text/xml"/>
<manifest:file-entry manifest:full-path="meta.xml" manifest:media-type="text/xml"/>
<manifest:file-entry manifest:full-path="settings.xml" manifest:media-type="text/xml"/>
<manifest:file-entry manifest:full-path="Basic/script-lc.xml" manifest:media-type="text/xml"/>
<manifest:file-entry manifest:full-path="META-INF/documentsignatures.xml" manifest:media-type="application/xml"/>
</manifest:manifest>`

// odfTestFiles returns the members of a planted package, in order. The
// mimetype comes first, as the format requires.
func odfTestFiles(t testing.TB, mime string) (map[string][]byte, []string) {
	t.Helper()
	png := tinyPNGWithText(t, canary+"-pngtext")
	files := map[string][]byte{
		"mimetype":                        []byte(mime),
		"META-INF/manifest.xml":           []byte(odfManifestXML),
		"content.xml":                     []byte(odfContentXML),
		"styles.xml":                      []byte(odfStylesXML),
		"meta.xml":                        []byte(odfMetaXML),
		"settings.xml":                    []byte(odfSettingsXML),
		"Thumbnails/thumbnail.png":        png,
		"Pictures/image1.png":             png,
		"Object 1/content.xml":            []byte(odfContentXML),
		"Basic/script-lc.xml":             []byte(`<!DOCTYPE library:libraries><library:libraries xmlns:library="x">` + canary + `-macro</library:libraries>`),
		"Configurations2/toolbar/x.xml":   []byte(`<toolbar>` + canary + `-ui</toolbar>`),
		"VersionList.xml":                 []byte(`<version-list><version dc:creator="` + canary + `-version"/></version-list>`),
		"manifest.rdf":                    []byte(`<rdf:RDF xmlns:rdf="x"><rdf:Description>` + canary + `-rdf</rdf:Description></rdf:RDF>`),
		"META-INF/documentsignatures.xml": []byte(`<signatures>` + canary + `-sig</signatures>`),
		"layout-cache":                    []byte(canary + "-layout"),
		"unlisted.bin":                    []byte(canary + "-unlisted"),
	}
	order := []string{
		"mimetype", "META-INF/manifest.xml", "content.xml", "styles.xml", "meta.xml", "settings.xml",
		"Thumbnails/thumbnail.png", "Pictures/image1.png", "Object 1/content.xml", "Basic/script-lc.xml",
		"Configurations2/toolbar/x.xml", "VersionList.xml", "manifest.rdf", "META-INF/documentsignatures.xml",
		"layout-cache", "unlisted.bin",
	}
	return files, order
}

// odfPackage writes a package with the mimetype stored and every other member
// deflated, the way the format asks. A comment and trailing bytes are added
// when trailer is set.
func odfPackage(t testing.TB, files map[string][]byte, order []string, trailer bool) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, name := range order {
		method := zip.Deflate
		if name == "mimetype" {
			method = zip.Store
		}
		fw, err := w.CreateHeader(&zip.FileHeader{Name: name, Method: method})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(files[name]); err != nil {
			t.Fatal(err)
		}
	}
	w.SetComment("archive comment " + canary)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	out := buf.Bytes()
	if trailer {
		out = append(out, []byte("\n"+canary+"-after-end")...)
	}
	return out
}

const odtMIME = "application/vnd.oasis.opendocument.text"

// unzipAll returns every member's name and decompressed content.
func unzipAll(t *testing.T, data []byte) map[string][]byte {
	t.Helper()
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("output is not a readable zip: %v", err)
	}
	out := map[string][]byte{}
	for _, f := range r.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		out[f.Name] = b
	}
	return out
}

// assertNoCanary checks the output raw and inside every member. Members listed
// in allowed may keep the canary: macros are kept by default, and their text is
// code, not metadata.
func assertNoCanary(t *testing.T, out []byte, what string, allowed ...string) {
	t.Helper()
	ok := map[string]bool{}
	for _, a := range allowed {
		ok[a] = true
	}
	if bytes.Contains(out, []byte(canary)) && len(allowed) == 0 {
		t.Errorf("%s: canary survives in the raw bytes", what)
	}
	for name, b := range unzipAll(t, out) {
		if ok[name] {
			continue
		}
		if bytes.Contains(b, []byte(canary)) {
			t.Errorf("%s: canary survives in member %q", what, name)
		}
	}
}

// Every hidden place in the package is planted. Removing comments and the rest
// of the metadata, with default options, leaves no canary: the annotation text
// and the tracked-change text are content, so they keep their canary-free text.
func TestODFPlantedMetadataRemoved(t *testing.T) {
	files, order := odfTestFiles(t, odtMIME)
	in := odfPackage(t, files, order, true)
	res := mustClean(t, in, Options{})
	if res.Format != FormatODF {
		t.Fatalf("format = %s, want ODF", res.Format)
	}
	assertNoCanary(t, res.Data, "default options", "Basic/script-lc.xml")
	// The annotation and tracked change keep their text by default, but not
	// their authors.
	if !strings.Contains(string(unzipAll(t, res.Data)["content.xml"]), "Visible body text one") {
		t.Errorf("body text lost")
	}
	if !strings.Contains(string(unzipAll(t, res.Data)["content.xml"]), "Annotation text") {
		t.Errorf("annotation text should be kept by default")
	}
}

// With RemoveHiddenContent the comments, tracked changes, macros and notes go
// too. The canary is then nowhere in the output.
func TestODFPlantedHiddenRemoved(t *testing.T) {
	files, order := odfTestFiles(t, odtMIME)
	in := odfPackage(t, files, order, true)
	res := mustClean(t, in, Options{RemoveHiddenContent: true})
	if bytes.Contains(res.Data, []byte(canary)) {
		t.Errorf("RemoveHiddenContent: canary survives in the raw bytes")
	}
	assertNoCanary(t, res.Data, "RemoveHiddenContent")
	members := unzipAll(t, res.Data)
	if _, ok := members["Basic/script-lc.xml"]; ok {
		t.Errorf("macro member kept under RemoveHiddenContent")
	}
	if strings.Contains(string(members["content.xml"]), "Annotation text") {
		t.Errorf("annotation kept under RemoveHiddenContent")
	}
	if !strings.Contains(string(members["content.xml"]), "Visible body text one") {
		t.Errorf("body text lost under RemoveHiddenContent")
	}
}

// The mimetype is the first member, stored, and the manifest lists only the
// members that remain.
func TestODFPackageStructure(t *testing.T) {
	files, order := odfTestFiles(t, odtMIME)
	res := mustClean(t, odfPackage(t, files, order, false), Options{})
	r, err := zip.NewReader(bytes.NewReader(res.Data), int64(len(res.Data)))
	if err != nil {
		t.Fatal(err)
	}
	if r.File[0].Name != "mimetype" || r.File[0].Method != zip.Store {
		t.Fatalf("first member = %q method %d, want stored mimetype", r.File[0].Name, r.File[0].Method)
	}
	members := unzipAll(t, res.Data)
	if string(members["mimetype"]) != odtMIME {
		t.Fatalf("mimetype = %q", members["mimetype"])
	}
	man := string(members["META-INF/manifest.xml"])
	for _, gone := range []string{"Thumbnails/thumbnail.png", "META-INF/documentsignatures.xml"} {
		if strings.Contains(man, gone) {
			t.Errorf("manifest still lists removed member %s", gone)
		}
		if _, ok := members[gone]; ok {
			t.Errorf("member %s was kept", gone)
		}
	}
	for _, kept := range []string{"content.xml", "Pictures/image1.png"} {
		if !strings.Contains(man, kept) {
			t.Errorf("manifest lost kept member %s", kept)
		}
	}
	if _, ok := members["unlisted.bin"]; ok {
		t.Errorf("unlisted member kept")
	}
}

// Cleaning a cleaned file changes nothing, and its report removes nothing.
func TestODFIdempotent(t *testing.T) {
	for _, hidden := range []bool{false, true} {
		files, order := odfTestFiles(t, odtMIME)
		opts := Options{RemoveHiddenContent: hidden}
		first := mustClean(t, odfPackage(t, files, order, true), opts)
		second := mustClean(t, first.Data, opts)
		if !bytes.Equal(first.Data, second.Data) {
			t.Errorf("hidden=%v: second clean changed the file", hidden)
		}
		if len(second.Report.Removed) != 0 {
			t.Errorf("hidden=%v: second report removes %v", hidden, second.Report.Removed)
		}
	}
}

// An encrypted member refuses the package.
func TestODFEncryptedRefused(t *testing.T) {
	files, order := odfTestFiles(t, odtMIME)
	files["META-INF/manifest.xml"] = []byte(strings.Replace(odfManifestXML,
		`<manifest:file-entry manifest:full-path="content.xml" manifest:media-type="text/xml"/>`,
		`<manifest:file-entry manifest:full-path="content.xml" manifest:media-type="text/xml"><manifest:encryption-data manifest:checksum-type="x"/></manifest:file-entry>`, 1))
	_, err := Clean(context.Background(), odfPackage(t, files, order, false), Options{})
	if !errors.Is(err, ErrEncrypted) {
		t.Fatalf("err = %v, want ErrEncrypted", err)
	}
}

// An OpenDocument chart (not in the supported list) is refused, not passed.
func TestODFUnsupportedTypeRefused(t *testing.T) {
	files, order := odfTestFiles(t, "application/vnd.oasis.opendocument.chart")
	_, err := Clean(context.Background(), odfPackage(t, files, order, false), Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

// A picture that cannot be cleaned refuses the package instead of keeping its
// metadata.
func TestODFUncleanablePictureRefused(t *testing.T) {
	files, order := odfTestFiles(t, odtMIME)
	files["Pictures/image1.png"] = []byte("II*\x00not really a tiff")
	_, err := Clean(context.Background(), odfPackage(t, files, order, false), Options{})
	if err == nil {
		t.Fatal("expected a refusal")
	}
}

// A DOCTYPE with an internal subset (entity declarations) is not expanded and
// is removed, so a billion-laughs style entity cannot reach the output.
func TestODFEntityDeclarationNotExpanded(t *testing.T) {
	files, order := odfTestFiles(t, odtMIME)
	files["content.xml"] = []byte(`<?xml version="1.0"?>
<!DOCTYPE office:document-content [<!ENTITY boom "` + canary + `">]>
<office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0"><office:body><office:text><text:p>&boom;</text:p></office:text></office:body></office:document-content>`)
	_, err := Clean(context.Background(), odfPackage(t, files, order, false), Options{})
	if err == nil {
		t.Fatal("an undefined-by-us entity reference must be refused, not expanded")
	}
}

// Deeply nested XML is refused with a limit error and does not exhaust the stack.
func TestODFDeepNestingRefused(t *testing.T) {
	files, order := odfTestFiles(t, odtMIME)
	deep := strings.Repeat("<a>", 5000) + strings.Repeat("</a>", 5000)
	files["content.xml"] = []byte(`<?xml version="1.0"?><office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0">` + deep + `</office:document-content>`)
	_, err := Clean(context.Background(), odfPackage(t, files, order, false), Options{})
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("err = %v, want ErrLimit", err)
	}
}

// The mimetype must be the first member and stored. A package that breaks
// either rule is not an OpenDocument file: it is a plain ZIP with a document
// marker, which is refused.
func TestODFMimetypeRules(t *testing.T) {
	files, order := odfTestFiles(t, odtMIME)
	late := append([]string{"content.xml"}, order[1:]...)
	late = append(late, "mimetype")
	cases := map[string][]string{
		"mimetype not first": late,
	}
	for name, ord := range cases {
		t.Run(name, func(t *testing.T) {
			var buf bytes.Buffer
			w := zip.NewWriter(&buf)
			for _, n := range ord {
				method := zip.Deflate
				if n == "mimetype" {
					method = zip.Store
				}
				fw, err := w.CreateHeader(&zip.FileHeader{Name: n, Method: method})
				if err != nil {
					t.Fatal(err)
				}
				_, _ = fw.Write(files[n])
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			_, err := Clean(context.Background(), buf.Bytes(), Options{})
			if !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrMalformed) {
				t.Fatalf("err = %v, want a refusal", err)
			}
		})
	}
}

// A header or footer that shows a document property (here the modification
// date) reads its value from the metadata that cleaning removes. The field is
// kept as a fixed field, so it shows the text it holds, and the stored date
// value (a copy of the metadata) is removed.
func TestODFMetadataFieldFixed(t *testing.T) {
	files, order := odfTestFiles(t, odtMIME)
	files["styles.xml"] = []byte(`<?xml version="1.0"?><office:document-styles xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0" xmlns:style="urn:oasis:names:tc:opendocument:xmlns:style:1.0"><office:master-styles><style:master-page><style:footer><text:p><text:modification-date style:data-style-name="N75" text:date-value="2022-03-04">04.03.2022</text:modification-date></text:p></style:footer></style:master-page></office:master-styles></office:document-styles>`)
	res, err := Clean(context.Background(), odfPackage(t, files, order, false), Options{})
	if err != nil {
		t.Fatalf("clean: %v", err)
	}
	out := string(unzipAll(t, res.Data)["styles.xml"])
	if !strings.Contains(out, `text:fixed="true"`) || !strings.Contains(out, "04.03.2022") {
		t.Errorf("field not kept as its shown text: %s", out)
	}
	if strings.Contains(out, "date-value") || strings.Contains(out, "2022-03-04") {
		t.Errorf("stored date value kept")
	}
}

// The title is kept by the cleaner, so a field that shows it is not a reason to refuse.
func TestODFTitleFieldAllowed(t *testing.T) {
	files, order := odfTestFiles(t, odtMIME)
	files["styles.xml"] = []byte(`<?xml version="1.0"?><office:document-styles xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0"><office:master-styles><style:master-page xmlns:style="urn:oasis:names:tc:opendocument:xmlns:style:1.0"><style:footer><text:p><text:title/></text:p></style:footer></style:master-page></office:master-styles></office:document-styles>`)
	mustClean(t, odfPackage(t, files, order, false), Options{})
}

// A bookmark reference is a cross-reference field; the schema lists it, so it is
// kept with its shown text.
func TestODFBookmarkRefKept(t *testing.T) {
	files, order := odfTestFiles(t, odtMIME)
	content := string(files["content.xml"])
	const body = "Visible body text two."
	if !strings.Contains(content, body) {
		t.Fatal("fixture body changed")
	}
	content = strings.Replace(content, body,
		body+`<text:bookmark-ref text:reference-format="text" text:ref-name="ref1">Shown reference</text:bookmark-ref>`, 1)
	files["content.xml"] = []byte(content)
	res := mustClean(t, odfPackage(t, files, order, false), Options{})
	out := string(unzipAll(t, res.Data)["content.xml"])
	if !strings.Contains(out, "bookmark-ref") || !strings.Contains(out, "Shown reference") {
		t.Errorf("bookmark reference or its shown text was removed")
	}
}
