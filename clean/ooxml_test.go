package clean

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image/png"
	"io"
	"strings"
	"testing"
)

// ooxCanary is planted in every place an Office file can hold personal data.
// Output must not contain it, raw or inside a deflate stream. The markers
// HIDDEN7731, DEL7731 and NOTE7731 are content: they are kept by default and
// removed only with RemoveHiddenContent.
const ooxCanary = "CANARY7731"

const (
	ctXMLWord   = "application/vnd.openxmlformats-officedocument.wordprocessingml."
	ctXMLSheetP = "application/vnd.openxmlformats-officedocument.spreadsheetml."
	ctXMLPresP  = "application/vnd.openxmlformats-officedocument.presentationml."
	xmlDecl     = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"
	ooxRelNS    = `xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`
	ooxWNS      = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"`
	ooxSNS      = `xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"`
	relBase     = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
	pkgRelBase  = "http://schemas.openxmlformats.org/package/2006/relationships/"
)

// ooxPNG returns a small PNG with a tEXt chunk holding text. Fixtures use it
// without a *testing.T, so fuzz seeds can be built too.
func ooxPNG(text string) []byte {
	var b bytes.Buffer
	_ = png.Encode(&b, gradient(4, 4))
	return insertBeforeIEND(b.Bytes(), pngChunk("tEXt", []byte("Comment\x00"+text)))
}

// ooxPkg collects the members of a fixture package in order.
type ooxPkg struct {
	order []string
	data  map[string][]byte
}

func (p *ooxPkg) put(name string, s string) { p.putBytes(name, []byte(s)) }

func (p *ooxPkg) putBytes(name string, b []byte) {
	if p.data == nil {
		p.data = map[string][]byte{}
	}
	if _, ok := p.data[name]; !ok {
		p.order = append(p.order, name)
	}
	p.data[name] = b
}

// ctXML builds [Content_Types].xml from the default extensions and overrides.
func ctXML(overrides map[string]string) string {
	var b strings.Builder
	b.WriteString(xmlDecl + `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">`)
	b.WriteString(`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>`)
	b.WriteString(`<Default Extension="xml" ContentType="application/xml"/>`)
	b.WriteString(`<Default Extension="png" ContentType="image/png"/>`)
	b.WriteString(`<Default Extension="jpeg" ContentType="image/jpeg"/>`)
	b.WriteString(`<Default Extension="bin" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.printerSettings"/>`)
	for name, ct := range overrides {
		b.WriteString(`<Override PartName="/` + name + `" ContentType="` + ct + `"/>`)
	}
	b.WriteString(`</Types>`)
	return b.String()
}

// rels builds a relationships part. Each entry is id, type, target and an
// optional TargetMode.
func rels(entries ...[4]string) string {
	var b strings.Builder
	b.WriteString(xmlDecl + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`)
	for _, e := range entries {
		b.WriteString(`<Relationship Id="` + e[0] + `" Type="` + e[1] + `" Target="` + e[2] + `"`)
		if e[3] != "" {
			b.WriteString(` TargetMode="` + e[3] + `"`)
		}
		b.WriteString(`/>`)
	}
	b.WriteString(`</Relationships>`)
	return b.String()
}

// docPropsParts adds core, app and custom properties and a thumbnail, all with
// the canary in them.
func docPropsParts(p *ooxPkg, overrides map[string]string) {
	p.put("docProps/core.xml", xmlDecl+`<cp:coreProperties xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:dcterms="http://purl.org/dc/terms/" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"><dc:title>Plan</dc:title><dc:creator>`+ooxCanary+`</dc:creator><cp:lastModifiedBy>`+ooxCanary+`</cp:lastModifiedBy><dcterms:created xsi:type="dcterms:W3CDTF">2024-01-01T00:00:00Z</dcterms:created><cp:revision>4</cp:revision></cp:coreProperties>`)
	p.put("docProps/app.xml", xmlDecl+`<Properties xmlns="http://schemas.openxmlformats.org/officeDocument/2006/extended-properties"><Application>Word</Application><Pages>3</Pages><Company>`+ooxCanary+`</Company><Template>C:\`+ooxCanary+`\t.dotx</Template></Properties>`)
	p.put("docProps/custom.xml", xmlDecl+`<Properties xmlns="http://schemas.openxmlformats.org/officeDocument/2006/custom-properties" xmlns:vt="http://schemas.openxmlformats.org/officeDocument/2006/docPropsVTypes"><property fmtid="{D5CDD505-2E9C-101B-9397-08002B2CF9AE}" pid="2" name="Owner"><vt:lpwstr>`+ooxCanary+`</vt:lpwstr></property></Properties>`)
	p.put("docProps/thumbnail.jpeg", "thumbnail "+ooxCanary)
	overrides["docProps/core.xml"] = "application/vnd.openxmlformats-package.core-properties+xml"
	overrides["docProps/app.xml"] = "application/vnd.openxmlformats-officedocument.extended-properties+xml"
	overrides["docProps/custom.xml"] = "application/vnd.openxmlformats-officedocument.custom-properties+xml"
}

// rootRels lists the package root relationships for the docProps parts, the
// main document and a signature origin with a canary file behind it.
func rootRels(main string, mainType string) string {
	return rels(
		[4]string{"rId1", relBase + "officeDocument", main, ""},
		[4]string{"rId2", pkgRelBase + "metadata/core-properties", "docProps/core.xml", ""},
		[4]string{"rId3", relBase + "extended-properties", "docProps/app.xml", ""},
		[4]string{"rId4", relBase + "custom-properties", "docProps/custom.xml", ""},
		[4]string{"rId5", pkgRelBase + "metadata/thumbnail", "docProps/thumbnail.jpeg", ""},
		[4]string{"rId6", pkgRelBase + "digital-signature/origin", "_xmlsignatures/origin.sigs", ""},
	)
}

// sigParts adds a digital signature with the canary in it.
func sigParts(p *ooxPkg, overrides map[string]string) {
	p.put("_xmlsignatures/origin.sigs", "signature "+ooxCanary)
	overrides["_xmlsignatures/origin.sigs"] = "application/vnd.openxmlformats-package.digital-signature-origin"
}

// docxDocRels returns the document relationships the fixture's body refers to,
// plus any extra relationships.
func docxDocRels(extra ...[4]string) string {
	base := [][4]string{
		{"rId1", relBase + "styles", "styles.xml", ""},
		{"rId2", relBase + "settings", "settings.xml", ""},
		{"rId3", relBase + "comments", "comments.xml", ""},
		{"rId4", pkgRelBase + "people", "people.xml", ""},
		{"rId5", relBase + "customXml", "../customXml/item1.xml", ""},
		{"rId6", relBase + "image", "media/image1.png", ""},
		{"rId7", relBase + "hyperlink", "https://example.com/page", "External"},
		{"rId8", relBase + "hyperlink", "file:///C:/Users/" + ooxCanary + "/secret.docx", "External"},
	}
	return rels(append(base, extra...)...)
}

// docxParts builds a Word document that holds the canary in every place the
// cleaner must handle. Extra parts or relationships can be added by the caller.
func docxParts() (*ooxPkg, map[string]string) {
	p := &ooxPkg{}
	ov := map[string]string{
		"word/document.xml":         ctXMLWord + "document.main+xml",
		"word/styles.xml":           ctXMLWord + "styles+xml",
		"word/settings.xml":         ctXMLWord + "settings+xml",
		"word/comments.xml":         ctXMLWord + "comments+xml",
		"word/people.xml":           "application/vnd.openxmlformats-officedocument.wordprocessingml.people+xml",
		"customXml/item1.xml":       "application/xml",
		"customXml/itemProps1.xml":  "application/vnd.openxmlformats-officedocument.customXmlProperties+xml",
		"word/unreferenced.xml":     "application/xml",
		"word/printerSettings1.bin": "application/vnd.openxmlformats-officedocument.wordprocessingml.printerSettings",
	}
	p.put("[Content_Types].xml", ctXML(nil)) // replaced below
	p.put("_rels/.rels", rootRels("word/document.xml", ""))
	docPropsParts(p, ov)
	sigParts(p, ov)
	p.put("word/_rels/document.xml.rels", docxDocRels())
	p.put("word/_rels/settings.xml.rels", rels(
		[4]string{"rId1", relBase + "attachedTemplate", "file:///C:/Users/" + ooxCanary + "/Template.dotx", "External"},
		[4]string{"rId2", relBase + "printerSettings", "printerSettings1.bin", ""},
	))
	p.put("customXml/_rels/item1.xml.rels", rels([4]string{"rId1", relBase + "customXmlProps", "itemProps1.xml", ""}))
	p.put("customXml/item1.xml", "<data>"+ooxCanary+"</data>")
	p.put("customXml/itemProps1.xml", `<ds:datastoreItem xmlns:ds="http://schemas.openxmlformats.org/officeDocument/2006/customXml" ds:itemID="{X}"/>`)
	p.put("word/printerSettings1.bin", "printer "+ooxCanary)
	p.put("word/unreferenced.xml", "<x>"+ooxCanary+"</x>")
	p.put("word/styles.xml", xmlDecl+`<w:styles `+ooxWNS+`><w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style></w:styles>`)
	p.put("word/settings.xml", xmlDecl+`<w:settings `+ooxWNS+` `+ooxRelNS+`><w:rsids><w:rsidRoot w:val="00A1B2C3"/><w:rsid w:val="`+ooxCanary+`"/></w:rsids><w:mailMerge><w:mainDocumentType w:val="formLetters"/><w:connectString w:val="C:\`+ooxCanary+`.xlsx"/></w:mailMerge><w:attachedTemplate r:id="rId1"/><w:docVars><w:docVar w:name="`+ooxCanary+`" w:val="x"/></w:docVars><w:defaultTabStop w:val="720"/></w:settings>`)
	p.put("word/comments.xml", xmlDecl+`<w:comments `+ooxWNS+`><w:comment w:id="0" w:author="`+ooxCanary+`" w:date="2024-03-01T10:00:00Z" w:initials="`+ooxCanary+`"><w:p><w:r><w:t>NOTE7731 review this</w:t></w:r></w:p></w:comment></w:comments>`)
	p.put("word/people.xml", xmlDecl+`<w15:people xmlns:w15="http://schemas.microsoft.com/office/word/2012/wordml"><w15:person w15:author="`+ooxCanary+`"><w15:presenceInfo w15:providerId="AD" w15:userId="`+ooxCanary+`"/></w15:person></w15:people>`)
	p.put("word/document.xml", xmlDecl+
		`<w:document `+ooxWNS+` `+ooxRelNS+` xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml" mc:Ignorable="w14">`+
		`<w:body>`+
		`<w:p w:rsidR="`+ooxCanary+`" w:rsidRDefault="00A1B2C3"><w:bookmarkStart w:id="0" w:name="`+ooxCanary+`"/><w:r><w:t>Hello</w:t></w:r><w:bookmarkEnd w:id="0"/></w:p>`+
		`<w:p><w:ins w:id="1" w:author="`+ooxCanary+`" w:date="2024-03-02T10:00:00Z"><w:r><w:t>inserted text</w:t></w:r></w:ins>`+
		`<w:del w:id="2" w:author="`+ooxCanary+`" w:date="2024-03-03T10:00:00Z"><w:r><w:delText>DEL7731 deleted</w:delText></w:r></w:del></w:p>`+
		`<w:p><w:commentRangeStart w:id="0"/><w:r><w:t>commented</w:t></w:r><w:commentRangeEnd w:id="0"/><w:r><w:commentReference w:id="0"/></w:r></w:p>`+
		`<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> REF `+ooxCanary+` \h </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>Hello</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`+
		`<w:p><w:hyperlink r:id="rId7"><w:r><w:t>site</w:t></w:r></w:hyperlink><w:hyperlink r:id="rId8"><w:r><w:t>local copy</w:t></w:r></w:hyperlink></w:p>`+
		`<w:p><w:r><w:rPr><w:vanish/></w:rPr><w:t>HIDDEN7731 text</w:t></w:r></w:p>`+
		`<w:p><w:r><w:drawing><wp:inline><wp:docPr id="1" name="Picture 1" descr="ALT7731 a chart"/><a:graphic><a:graphicData><a:blip r:embed="rId6"/></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>`+
		`<w:sectPr><w:pgSz w:w="12240" w:h="15840"/></w:sectPr></w:body></w:document>`)
	p.putBytes("word/media/image1.png", ooxPNG(ooxCanary))
	ov["word/media/image1.png"] = "image/png"
	return p, ov
}

// finish writes [Content_Types].xml from the overrides, then builds the ZIP.
func (p *ooxPkg) finish(overrides map[string]string) []byte {
	p.putBytes("[Content_Types].xml", []byte(ctXML(overrides)))
	// [Content_Types].xml goes first, as Office writes it.
	order := []string{"[Content_Types].xml"}
	for _, n := range p.order {
		if n != "[Content_Types].xml" {
			order = append(order, n)
		}
	}
	p.order = order
	return ooxZIP(p.data, p.order)
}

// ooxZIP builds a deflate ZIP from members in the given order.
func ooxZIP(data map[string][]byte, order []string) []byte {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, name := range order {
		fw, err := w.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
		if err != nil {
			panic(err)
		}
		if _, err := fw.Write(data[name]); err != nil {
			panic(err)
		}
	}
	if err := w.Close(); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

// buildDOCX returns the fixture with its content types finished.
func buildDOCX() []byte {
	p, ov := docxParts()
	return p.finish(ov)
}

// readPkg returns the members of a ZIP by name, decompressed. It fails the test
// when the archive does not read.
func readPkg(t *testing.T, data []byte) map[string][]byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("output is not a readable ZIP: %v", err)
	}
	out := map[string][]byte{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("member %s: %v", f.Name, err)
		}
		out[f.Name] = b
	}
	return out
}

// requireNoCanary fails when the canary survives in the output, raw or in any
// decompressed member. Embedded images are checked the same way.
func requireNoCanary(t *testing.T, out []byte, canary string) {
	t.Helper()
	if bytes.Contains(out, []byte(canary)) {
		t.Errorf("canary %s survives in the raw output", canary)
	}
	for name, b := range readPkg(t, out) {
		if bytes.Contains(b, []byte(canary)) {
			t.Errorf("canary %s survives in member %s", canary, name)
		}
	}
}

// requirePackageConsistent checks what a reader needs: every member has a content
// type, every internal relationship points at a member, every r:id in a member
// names one of its own relationships, and the main document exists.
func requirePackageConsistent(t *testing.T, out []byte) {
	t.Helper()
	m := readPkg(t, out)
	ct, ok := m["[Content_Types].xml"]
	if !ok {
		t.Fatal("no [Content_Types].xml")
	}
	defaults, overrides, err := parseContentTypes(ct)
	if err != nil {
		t.Fatal(err)
	}
	for name := range m {
		if name == "[Content_Types].xml" || isRelsName(name) {
			continue
		}
		if overrides["/"+name] == "" && defaults[extKey(name)] == "" {
			t.Errorf("part %s has no content type", name)
		}
	}
	for name := range overrides {
		if _, ok := m[strings.TrimPrefix(name, "/")]; !ok {
			t.Errorf("content type override for missing part %s", name)
		}
	}
	for name, b := range m {
		if !isRelsName(name) {
			continue
		}
		src, _ := relsSource(name)
		if src != "" {
			if _, ok := m[src]; !ok {
				t.Errorf("relationships for missing part %s", src)
			}
		}
		rs, err := parseRels(b)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		ids := map[string]bool{}
		for _, r := range rs {
			ids[r.id] = true
			if r.external {
				continue
			}
			target := resolveTarget(src, r.target)
			if _, ok := m[target]; !ok {
				t.Errorf("%s: relationship %s points at missing part %s", name, r.id, target)
			}
		}
		if src != "" {
			if data, ok := m[src]; ok && strings.HasSuffix(src, ".xml") {
				root, _, err := parseXMLSafe(data, 1<<20)
				if err != nil {
					t.Fatalf("%s: %v", src, err)
				}
				root.walk(func(e *xmlNode) {
					for _, a := range e.attrs {
						if a.space == nsRel && a.value != "" && !ids[a.value] {
							t.Errorf("%s refers to relationship %s, which is not in %s", src, a.value, name)
						}
					}
				})
			}
		}
	}
}

func cleanDOCX(t *testing.T, data []byte, opts Options) (Result, []byte) {
	t.Helper()
	res := mustClean(t, data, opts)
	return res, res.Data
}

// TestOOXMLDOCXRemovesEveryPlantedCanary runs the default options. Each planted
// place is removed or anonymised, and the package stays consistent.
func TestOOXMLDOCXRemovesEveryPlantedCanary(t *testing.T) {
	res, out := cleanDOCX(t, buildDOCX(), Options{})
	requireNoCanary(t, out, ooxCanary)
	requirePackageConsistent(t, out)
	if res.Format != FormatDOCX {
		t.Errorf("format = %s, want DOCX", res.Format)
	}
	m := readPkg(t, out)
	for _, gone := range []string{"docProps/custom.xml", "docProps/thumbnail.jpeg", "customXml/item1.xml",
		"word/people.xml", "word/printerSettings1.bin", "word/unreferenced.xml", "_xmlsignatures/origin.sigs"} {
		if _, ok := m[gone]; ok {
			t.Errorf("%s should not be in the output", gone)
		}
	}
	if _, ok := m["word/comments.xml"]; !ok {
		t.Error("comments are hidden content: they are kept by default")
	}
	if !bytes.Contains(m["word/comments.xml"], []byte("NOTE7731")) {
		t.Error("the comment text is content and must be kept by default")
	}
	if !bytes.Contains(m["word/document.xml"], []byte("ALT7731")) {
		t.Error("alt text is content and must be kept")
	}
}

// TestOOXMLDOCXHiddenContentKeptByDefault checks that tracked changes, comments
// and hidden text stay, with the author and date anonymised.
func TestOOXMLDOCXHiddenContentKeptByDefault(t *testing.T) {
	_, out := cleanDOCX(t, buildDOCX(), Options{})
	doc := readPkg(t, out)["word/document.xml"]
	for _, want := range []string{"inserted text", "DEL7731 deleted", "HIDDEN7731 text", "commentReference"} {
		if !bytes.Contains(doc, []byte(want)) {
			t.Errorf("default output lost %q", want)
		}
	}
	if !bytes.Contains(doc, []byte(`w:author="Author"`)) {
		t.Error("tracked-change author was not anonymised to Author")
	}
	if bytes.Contains(doc, []byte("2024-03-02")) {
		t.Error("tracked-change date survives")
	}
}

// TestOOXMLDOCXRemoveHiddenContent accepts insertions, drops deletions, hidden
// text, comments and their anchors, and the comment parts.
func TestOOXMLDOCXRemoveHiddenContent(t *testing.T) {
	res, out := cleanDOCX(t, buildDOCX(), Options{RemoveHiddenContent: true})
	requireNoCanary(t, out, ooxCanary)
	requirePackageConsistent(t, out)
	m := readPkg(t, out)
	doc := string(m["word/document.xml"])
	for _, gone := range []string{"DEL7731", "HIDDEN7731", "commentReference", "commentRangeStart"} {
		if strings.Contains(doc, gone) {
			t.Errorf("RemoveHiddenContent left %s in the document", gone)
		}
	}
	if !strings.Contains(doc, "inserted text") {
		t.Error("an accepted insertion must keep its text")
	}
	if _, ok := m["word/comments.xml"]; ok {
		t.Error("comments part should be removed")
	}
	if _, ok := m["word/people.xml"]; ok {
		t.Error("people part should be removed")
	}
	if res.Report.Format != FormatDOCX {
		t.Errorf("report format = %s", res.Report.Format)
	}
}

// TestOOXMLDOCXRewritesRelationshipsAndDropsLocalLinks: the local-file hyperlink
// loses its target and its r:id, the web link stays, and the text stays.
func TestOOXMLDOCXRewritesRelationshipsAndDropsLocalLinks(t *testing.T) {
	_, out := cleanDOCX(t, buildDOCX(), Options{})
	m := readPkg(t, out)
	doc := string(m["word/document.xml"])
	if !strings.Contains(doc, "local copy") {
		t.Error("link text must stay")
	}
	if !strings.Contains(doc, `r:id="rId7"`) {
		t.Error("web hyperlink was removed")
	}
	if strings.Contains(string(m["word/_rels/document.xml.rels"]), "file:///") {
		t.Error("local-path relationship survives")
	}
}

// TestOOXMLDOCXBookmarksAndFieldsStayConsistent: the renamed bookmark and the
// REF field that names it must still agree.
func TestOOXMLDOCXBookmarksAndFieldsStayConsistent(t *testing.T) {
	_, out := cleanDOCX(t, buildDOCX(), Options{})
	doc := string(readPkg(t, out)["word/document.xml"])
	start := strings.Index(doc, `w:bookmarkStart`)
	if start < 0 {
		t.Fatal("bookmark was dropped; it should be renamed")
	}
	name := between(doc[start:], `w:name="`, `"`)
	if !isGeneratedBookmark(name) {
		t.Errorf("bookmark name %q is not a generated name", name)
	}
	if !strings.Contains(doc, " REF "+name+" ") {
		t.Errorf("REF field does not name the renamed bookmark %q", name)
	}
}

func between(s, a, b string) string {
	i := strings.Index(s, a)
	if i < 0 {
		return ""
	}
	s = s[i+len(a):]
	j := strings.Index(s, b)
	if j < 0 {
		return s
	}
	return s[:j]
}

// TestOOXMLTrailingBytesAndUnreferencedPartsAreDropped: bytes after the ZIP end
// record and a part no relationship reaches must not carry the canary out.
func TestOOXMLTrailingBytesAndUnreferencedPartsAreDropped(t *testing.T) {
	data := append(buildDOCX(), []byte("tail "+ooxCanary)...)
	_, out := cleanDOCX(t, data, Options{})
	requireNoCanary(t, out, ooxCanary)
}

// TestOOXMLCleaningTwiceChangesNothing: Clean(Clean(x)) == Clean(x), and the
// second report removes nothing.
func TestOOXMLCleaningTwiceChangesNothing(t *testing.T) {
	for _, opts := range []Options{{}, {RemoveHiddenContent: true}} {
		first := mustClean(t, buildDOCX(), opts)
		second := mustClean(t, first.Data, opts)
		if !bytes.Equal(first.Data, second.Data) {
			t.Errorf("opts %+v: second clean changed the file", opts)
		}
		if len(second.Report.Removed) != 0 {
			t.Errorf("opts %+v: second report removed %v", opts, second.Report.Removed)
		}
	}
}

// TestOOXMLReportListsEveryRemoval: the report names the removed kinds.
func TestOOXMLReportListsEveryRemoval(t *testing.T) {
	res := mustClean(t, buildDOCX(), Options{})
	for _, k := range []Kind{KindAuthor, KindDates, KindHistory, KindUserData, KindThumbnail,
		KindDevice, KindAttachment, KindSignature, KindSoftware} {
		if !hasKind(res.Report.Removed, k) {
			t.Errorf("no removed finding of kind %s", k)
		}
	}
	if !hasKind(res.Report.Kept, KindComment) {
		t.Error("kept comments are not listed")
	}
}

// TestOOXMLUnknownRelationshipRefusesFile: a relationship the cleaner does not
// know is refused, never kept silently.
func TestOOXMLUnknownRelationshipRefusesFile(t *testing.T) {
	p, ov := docxParts()
	p.put("word/_rels/document.xml.rels", rels(
		[4]string{"rId1", relBase + "styles", "styles.xml", ""},
		[4]string{"rId2", "http://example.com/relationships/unknown", "unknown.bin", ""},
	))
	p.put("word/unknown.bin", "data")
	_, err := Clean(context.Background(), p.finish(ov), Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

// TestOOXMLEmbeddedOLERefusesFile: an OLE object cannot be cleaned.
func TestOOXMLEmbeddedOLERefusesFile(t *testing.T) {
	p, ov := docxParts()
	p.put("word/_rels/document.xml.rels", rels(
		[4]string{"rId1", relBase + "styles", "styles.xml", ""},
		[4]string{"rId2", relBase + "oleObject", "embeddings/oleObject1.bin", ""},
	))
	p.put("word/embeddings/oleObject1.bin", "ole")
	ov["word/embeddings/oleObject1.bin"] = "application/vnd.openxmlformats-officedocument.oleObject"
	_, err := Clean(context.Background(), p.finish(ov), Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

// TestOOXMLUnsupportedImageRefusesFile: an EMF picture has no cleaner here.
func TestOOXMLUnsupportedImageRefusesFile(t *testing.T) {
	p, ov := docxParts()
	p.put("word/media/image1.png", "\x01\x00\x00\x00 EMF")
	ov["word/media/image1.png"] = "image/x-emf"
	_, err := Clean(context.Background(), p.finish(ov), Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

// TestOOXMLEncryptedPackageIsErrEncrypted: an encrypted Office file is an OLE
// compound file with an EncryptionInfo stream.
func TestOOXMLEncryptedPackageIsErrEncrypted(t *testing.T) {
	data := make([]byte, 512)
	copy(data, []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1})
	copy(data[300:], utf16LE("EncryptionInfo"))
	_, err := Clean(context.Background(), data, Options{})
	if !errors.Is(err, ErrEncrypted) {
		t.Fatalf("err = %v, want ErrEncrypted", err)
	}
}

// TestOOXMLLegacyOLEIsUnsupported: an OLE file without encryption is not a
// format this package cleans.
func TestOOXMLLegacyOLEIsUnsupported(t *testing.T) {
	data := make([]byte, 512)
	copy(data, []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1})
	_, err := Clean(context.Background(), data, Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

func utf16LE(s string) []byte {
	var b []byte
	for _, r := range s {
		b = binary.LittleEndian.AppendUint16(b, uint16(r))
	}
	return b
}

// TestXMLFilterRefusesDTDAndEntities: a document type declaration, an undefined
// entity and a bad nesting are refused by the parser.
func TestXMLFilterRefusesDTDAndEntities(t *testing.T) {
	cases := []struct {
		name string
		body string
		want error
	}{
		{"doctype", `<!DOCTYPE x [<!ENTITY e "y">]><x/>`, ErrUnsupported},
		{"undefined entity", `<x>&nbsp;</x>`, ErrMalformed},
		{"mismatched end tag", `<x><y></x></y>`, ErrMalformed},
		{"unbound prefix", `<p:x/>`, ErrMalformed},
		{"utf-16", "\xff\xfe<\x00x\x00/\x00>\x00", ErrUnsupported},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, _, err := parseXMLSafe([]byte(c.body), 100)
			if !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
		})
	}
}

// TestXMLFilterBoundsDepthAndNodes: nesting past xmlMaxDepth and too many nodes
// are refused with ErrLimit.
func TestXMLFilterBoundsDepthAndNodes(t *testing.T) {
	deep := strings.Repeat("<a>", xmlMaxDepth+1) + strings.Repeat("</a>", xmlMaxDepth+1)
	if _, _, err := parseXMLSafe([]byte(deep), 1<<20); !errors.Is(err, ErrLimit) {
		t.Errorf("deep nesting: err = %v, want ErrLimit", err)
	}
	wide := "<r>" + strings.Repeat("<i/>", 50) + "</r>"
	if _, _, err := parseXMLSafe([]byte(wide), 10); !errors.Is(err, ErrLimit) {
		t.Errorf("many nodes: err = %v, want ErrLimit", err)
	}
}

// TestXMLFilterKeepsPrefixesAndDeclarations: mc:Ignorable names a prefix that
// must still be declared in the output, or Office refuses the file.
func TestXMLFilterKeepsPrefixesAndDeclarations(t *testing.T) {
	in := `<w:doc xmlns:w="urn:w" xmlns:w14="urn:w14" mc:Ignorable="w14" xmlns:mc="urn:mc"><!-- gone --><?pi x?><w:t xml:space="preserve">a &amp; &#x41;</w:t></w:doc>`
	root, st, err := parseXMLSafe([]byte(in), 100)
	if err != nil {
		t.Fatal(err)
	}
	if st.comments != 1 || st.procs != 1 {
		t.Errorf("stats = %+v, want one comment and one processing instruction", st)
	}
	out := string(marshalXML(root))
	for _, want := range []string{`xmlns:w14="urn:w14"`, `mc:Ignorable="w14"`, `xmlns:mc="urn:mc"`, `xml:space="preserve"`, "a &amp; A"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "gone") {
		t.Error("a comment survived")
	}
}

// xlsxParts builds a workbook with a hidden sheet, legacy and threaded comments,
// persons, a connection, a calcChain, a revision log and an external link.
func xlsxParts() (*ooxPkg, map[string]string) {
	p := &ooxPkg{}
	ov := map[string]string{
		"xl/workbook.xml":                          ctXMLSheetP + "sheet.main+xml",
		"xl/worksheets/sheet1.xml":                 ctXMLSheetP + "worksheet+xml",
		"xl/worksheets/sheet2.xml":                 ctXMLSheetP + "worksheet+xml",
		"xl/sharedStrings.xml":                     ctXMLSheetP + "sharedStrings+xml",
		"xl/styles.xml":                            ctXMLSheetP + "styles+xml",
		"xl/calcChain.xml":                         ctXMLSheetP + "calcChain+xml",
		"xl/connections.xml":                       ctXMLSheetP + "connections+xml",
		"xl/externalLinks/externalLink1.xml":       ctXMLSheetP + "externalLink+xml",
		"xl/comments1.xml":                         ctXMLSheetP + "comments+xml",
		"xl/threadedComments/threadedComment1.xml": "application/vnd.ms-excel.threadedcomments+xml",
		"xl/persons/person.xml":                    "application/vnd.ms-excel.person+xml",
		"xl/revisions/revisionHeaders.xml":         ctXMLSheetP + "revisionHeaders+xml",
		"xl/printerSettings1.bin":                  "application/vnd.openxmlformats-officedocument.spreadsheetml.printerSettings",
	}
	p.put("_rels/.rels", rootRels("xl/workbook.xml", ""))
	docPropsParts(p, ov)
	sigParts(p, ov)
	p.put("xl/_rels/workbook.xml.rels", rels(
		[4]string{"rId1", relBase + "worksheet", "worksheets/sheet1.xml", ""},
		[4]string{"rId2", relBase + "worksheet", "worksheets/sheet2.xml", ""},
		[4]string{"rId3", relBase + "styles", "styles.xml", ""},
		[4]string{"rId4", relBase + "sharedStrings", "sharedStrings.xml", ""},
		[4]string{"rId5", relBase + "calcChain", "calcChain.xml", ""},
		[4]string{"rId6", relBase + "connections", "connections.xml", ""},
		[4]string{"rId7", relBase + "externalLink", "externalLinks/externalLink1.xml", ""},
		[4]string{"rId8", "http://schemas.microsoft.com/office/2017/10/relationships/person", "persons/person.xml", ""},
		[4]string{"rId9", relBase + "revisionHeaders", "revisions/revisionHeaders.xml", ""},
	))
	p.put("xl/worksheets/_rels/sheet1.xml.rels", rels(
		[4]string{"rId1", relBase + "printerSettings", "../printerSettings1.bin", ""},
		[4]string{"rId2", relBase + "comments", "../comments1.xml", ""},
		[4]string{"rId3", "http://schemas.microsoft.com/office/2017/10/relationships/threadedComment", "../threadedComments/threadedComment1.xml", ""},
	))
	p.put("xl/externalLinks/_rels/externalLink1.xml.rels", rels(
		[4]string{"rId1", relBase + "externalLinkPath", "file:///C:/Users/" + ooxCanary + "/book.xlsx", "External"},
	))
	p.put("xl/workbook.xml", xmlDecl+`<workbook `+ooxSNS+` `+ooxRelNS+` xmlns:x15ac="http://schemas.microsoft.com/office/spreadsheetml/2010/11/ac">`+
		`<fileVersion appName="xl" lastEdited="7" lowestEdited="7" rupBuild="22228"/>`+
		`<fileSharing userName="`+ooxCanary+`"/>`+
		`<x15ac:absPath url="C:\Users\`+ooxCanary+`\"/>`+
		`<bookViews><workbookView activeTab="1"/></bookViews>`+
		`<sheets><sheet name="Public" sheetId="1" r:id="rId1"/><sheet name="Secret" sheetId="2" state="hidden" r:id="rId2"/></sheets>`+
		`<externalReferences><externalReference r:id="rId7"/></externalReferences>`+
		`<definedNames><definedName name="Keep" localSheetId="0">Public!$A$1</definedName><definedName name="Local" localSheetId="1">Secret!$A$1</definedName><definedName name="Ext">[1]Sheet1!$A$1</definedName></definedNames>`+
		`<calcPr calcId="191029"/></workbook>`)
	p.put("xl/worksheets/sheet1.xml", xmlDecl+`<worksheet `+ooxSNS+` `+ooxRelNS+`><sheetPr codeName="Sheet1"/><sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>visible</t></is></c><c r="B1"><f>A1&amp;"x"</f><v>0</v></c></row></sheetData><pageSetup r:id="rId1"/><legacyDrawingHF/></worksheet>`)
	p.put("xl/worksheets/sheet2.xml", xmlDecl+`<worksheet `+ooxSNS+`><sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>SECRETCELL</t></is></c></row></sheetData></worksheet>`)
	p.put("xl/sharedStrings.xml", xmlDecl+`<sst `+ooxSNS+` count="0" uniqueCount="0"/>`)
	p.put("xl/styles.xml", xmlDecl+`<styleSheet `+ooxSNS+`/>`)
	p.put("xl/calcChain.xml", xmlDecl+`<calcChain `+ooxSNS+`><c r="B1" i="1"/></calcChain>`)
	p.put("xl/connections.xml", xmlDecl+`<connections `+ooxSNS+`><connection id="1" name="`+ooxCanary+`"><dbPr connection="Data Source=C:\`+ooxCanary+`.accdb"/></connection></connections>`)
	p.put("xl/externalLinks/externalLink1.xml", xmlDecl+`<externalLink `+ooxSNS+` `+ooxRelNS+`><externalBook r:id="rId1"><sheetNames><sheetName val="Sheet1"/></sheetNames></externalBook></externalLink>`)
	p.put("xl/comments1.xml", xmlDecl+`<comments `+ooxSNS+`><authors><author>`+ooxCanary+`</author></authors><commentList><comment ref="A1" authorId="0"><text><r><t>NOTE7731 check</t></r></text></comment></commentList></comments>`)
	p.put("xl/threadedComments/threadedComment1.xml", xmlDecl+`<ThreadedComments xmlns="http://schemas.microsoft.com/office/spreadsheetml/2018/threadedcomments"><threadedComment ref="A1" dT="2024-03-04T10:00:00.00" personId="{P1}" id="{T1}"><text>NOTE7731 threaded</text></threadedComment></ThreadedComments>`)
	p.put("xl/persons/person.xml", xmlDecl+`<personList xmlns="http://schemas.microsoft.com/office/spreadsheetml/2018/threadedcomments"><person displayName="`+ooxCanary+`" id="{P1}" userId="`+ooxCanary+`" providerId="None"/></personList>`)
	p.put("xl/revisions/revisionHeaders.xml", xmlDecl+`<headers `+ooxSNS+` userName="`+ooxCanary+`"/>`)
	p.put("xl/printerSettings1.bin", "printer "+ooxCanary)
	return p, ov
}

// TestOOXMLXLSXRemovesCanaries: workbook history, sharing, external links, data
// connections, revision logs, persons and printer settings are removed.
func TestOOXMLXLSXRemovesCanaries(t *testing.T) {
	p, ov := xlsxParts()
	res := mustClean(t, p.finish(ov), Options{})
	out := res.Data
	requireNoCanary(t, out, ooxCanary)
	requirePackageConsistent(t, out)
	if res.Format != FormatXLSX {
		t.Errorf("format = %s", res.Format)
	}
	m := readPkg(t, out)
	for _, gone := range []string{"xl/connections.xml", "xl/externalLinks/externalLink1.xml", "xl/calcChain.xml", "xl/revisions/revisionHeaders.xml", "xl/printerSettings1.bin"} {
		if _, ok := m[gone]; ok {
			t.Errorf("%s should be removed", gone)
		}
	}
	wb := string(m["xl/workbook.xml"])
	for _, bad := range []string{"fileSharing", "lastEdited", "absPath", "externalReference", `name="Ext"`} {
		if strings.Contains(wb, bad) {
			t.Errorf("workbook still has %s", bad)
		}
	}
	if !strings.Contains(wb, `name="Local"`) || !strings.Contains(wb, `state="hidden"`) {
		t.Error("hidden content is kept by default: the hidden sheet and its name must stay")
	}
}

// TestOOXMLXLSXHiddenSheetRemoved: with RemoveHiddenContent the hidden sheet is
// removed, its defined name follows it, and the remaining sheet index is kept.
func TestOOXMLXLSXHiddenSheetRemoved(t *testing.T) {
	p, ov := xlsxParts()
	res := mustClean(t, p.finish(ov), Options{RemoveHiddenContent: true})
	requireNoCanary(t, res.Data, ooxCanary)
	requirePackageConsistent(t, res.Data)
	m := readPkg(t, res.Data)
	if _, ok := m["xl/worksheets/sheet2.xml"]; ok {
		t.Error("hidden sheet part should be removed")
	}
	if strings.Contains(string(m["xl/workbook.xml"]), "Secret") {
		t.Error("workbook still names the hidden sheet")
	}
	if strings.Contains(string(m["xl/workbook.xml"]), `activeTab="1"`) {
		t.Error("activeTab points past the remaining sheets")
	}
}

// TestOOXMLXLSXExternalFormulaRefused: a formula that reads another workbook
// cannot be cleaned without changing its value, so the file is refused.
func TestOOXMLXLSXExternalFormulaRefused(t *testing.T) {
	p, ov := xlsxParts()
	p.put("xl/worksheets/sheet1.xml", xmlDecl+`<worksheet `+ooxSNS+`><sheetData><row r="1"><c r="B1"><f>[1]Sheet1!A1</f></c></row></sheetData></worksheet>`)
	_, err := Clean(context.Background(), p.finish(ov), Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

// pptxParts builds a presentation with a visible and a hidden slide, notes,
// tags, comment authors, presentation properties and a section list.
func pptxParts() (*ooxPkg, map[string]string) {
	p := &ooxPkg{}
	ov := map[string]string{
		"ppt/presentation.xml":              ctXMLPresP + "presentation.main+xml",
		"ppt/slideMasters/slideMaster1.xml": ctXMLPresP + "slideMaster+xml",
		"ppt/slides/slide1.xml":             ctXMLPresP + "slide+xml",
		"ppt/slides/slide2.xml":             ctXMLPresP + "slide+xml",
		"ppt/notesSlides/notesSlide1.xml":   ctXMLPresP + "notesSlide+xml",
		"ppt/presProps.xml":                 ctXMLPresP + "presProps+xml",
		"ppt/commentAuthors.xml":            ctXMLPresP + "commentAuthors+xml",
		"ppt/tags/tag1.xml":                 ctXMLPresP + "tags+xml",
	}
	p.put("_rels/.rels", rootRels("ppt/presentation.xml", ""))
	docPropsParts(p, ov)
	sigParts(p, ov)
	p.put("ppt/_rels/presentation.xml.rels", rels(
		[4]string{"rId1", relBase + "slideMaster", "slideMasters/slideMaster1.xml", ""},
		[4]string{"rId2", relBase + "slide", "slides/slide1.xml", ""},
		[4]string{"rId3", relBase + "slide", "slides/slide2.xml", ""},
		[4]string{"rId4", relBase + "presProps", "presProps.xml", ""},
		[4]string{"rId5", relBase + "commentAuthors", "commentAuthors.xml", ""},
	))
	p.put("ppt/slides/_rels/slide1.xml.rels", rels(
		[4]string{"rId1", relBase + "notesSlide", "../notesSlides/notesSlide1.xml", ""},
		[4]string{"rId2", relBase + "tags", "../tags/tag1.xml", ""},
	))
	p.put("ppt/slides/_rels/slide2.xml.rels", rels())
	p.put("ppt/presentation.xml", xmlDecl+`<p:presentation xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:p14="http://schemas.microsoft.com/office/powerpoint/2010/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">`+
		`<p:sldMasterIdLst><p:sldMasterId id="2147483648" r:id="rId1"/></p:sldMasterIdLst>`+
		`<p:sldIdLst><p:sldId id="256" r:id="rId2"/><p:sldId id="257" r:id="rId3"/></p:sldIdLst>`+
		`<p:sldSz cx="9144000" cy="6858000"/><p:notesSz cx="6858000" cy="9144000"/>`+
		`<p:extLst><p:ext uri="{521415D9-36F7-43E2-AB2F-B90AF26B5E84}"><p14:sectionLst><p14:section name="Main" id="{S1}"><p14:sldIdLst><p14:sldId id="256"/><p14:sldId id="257"/></p14:sldIdLst></p14:section></p14:sectionLst></p:ext></p:extLst></p:presentation>`)
	p.put("ppt/slides/slide1.xml", xmlDecl+`<p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><p:cSld><p:spTree><p:sp><p:nvSpPr><p:cNvPr id="2" name="Title"/><p:nvPr><p:custDataLst><p:tags r:id="rId2"/></p:custDataLst></p:nvPr></p:nvSpPr><p:txBody><a:p><a:r><a:t>Slide one</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`)
	p.put("ppt/slides/slide2.xml", xmlDecl+`<p:sld show="0" xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><p:cSld><p:spTree><p:sp><p:txBody><a:p><a:r><a:t>HIDDEN7731 slide</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`)
	p.put("ppt/slideMasters/slideMaster1.xml", xmlDecl+`<p:sldMaster xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main"><p:cSld><p:spTree/></p:cSld></p:sldMaster>`)
	p.put("ppt/notesSlides/notesSlide1.xml", xmlDecl+`<p:notes xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><p:cSld><p:spTree><p:sp><p:txBody><a:p><a:r><a:t>NOTE7731 speaker notes</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:notes>`)
	p.put("ppt/presProps.xml", xmlDecl+`<p:presentationPr xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:p14="http://schemas.microsoft.com/office/powerpoint/2010/main"><p:extLst><p:ext uri="{E76CE94A-603C-4142-B9EB-6D1370010A27}"><p14:discardImageEditData val="0"/><p14:extra>`+ooxCanary+`</p14:extra></p:ext></p:extLst></p:presentationPr>`)
	p.put("ppt/commentAuthors.xml", xmlDecl+`<p:cmAuthorLst xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main"><p:cmAuthor id="0" name="`+ooxCanary+`" initials="CA" lastIdx="1" clrIdx="0"/></p:cmAuthorLst>`)
	p.put("ppt/tags/tag1.xml", xmlDecl+`<p:tagLst xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main"><p:tag name="`+ooxCanary+`" val="`+ooxCanary+`"/></p:tagLst>`)
	return p, ov
}

// TestOOXMLPPTXDefaultKeepsNotesAndHiddenSlide: notes and hidden slides stay;
// comment authors, tags and presentation extensions are cleaned.
func TestOOXMLPPTXDefaultKeepsNotesAndHiddenSlide(t *testing.T) {
	p, ov := pptxParts()
	res := mustClean(t, p.finish(ov), Options{})
	requireNoCanary(t, res.Data, ooxCanary)
	requirePackageConsistent(t, res.Data)
	m := readPkg(t, res.Data)
	if _, ok := m["ppt/tags/tag1.xml"]; ok {
		t.Error("tags part should be removed")
	}
	for _, want := range []string{"NOTE7731 speaker notes", "HIDDEN7731 slide", "Slide one"} {
		found := false
		for _, b := range m {
			if bytes.Contains(b, []byte(want)) {
				found = true
			}
		}
		if !found {
			t.Errorf("default output lost %q", want)
		}
	}
	if res.Format != FormatPPTX {
		t.Errorf("format = %s", res.Format)
	}
}

// TestOOXMLPPTXRemoveHiddenContentDropsSlidesAndNotes: the hidden slide, its
// notes and its section entry go; the presentation stays consistent.
func TestOOXMLPPTXRemoveHiddenContentDropsSlidesAndNotes(t *testing.T) {
	p, ov := pptxParts()
	res := mustClean(t, p.finish(ov), Options{RemoveHiddenContent: true})
	requireNoCanary(t, res.Data, ooxCanary)
	requirePackageConsistent(t, res.Data)
	m := readPkg(t, res.Data)
	if _, ok := m["ppt/slides/slide2.xml"]; ok {
		t.Error("hidden slide should be removed")
	}
	if _, ok := m["ppt/notesSlides/notesSlide1.xml"]; ok {
		t.Error("speaker notes should be removed")
	}
	pres := string(m["ppt/presentation.xml"])
	if strings.Contains(pres, `id="257"`) {
		t.Error("removed slide is still in the slide or section list")
	}
}

// TestOOXMLMacroEnabledKeptThenRemoved: macros are kept and reported by default;
// RemoveHiddenContent removes them and the main type becomes macro-free.
func TestOOXMLMacroEnabledKeptThenRemoved(t *testing.T) {
	p, ov := docxParts()
	ov["word/document.xml"] = ctWordDocM
	p.put("word/vbaProject.bin", "vba macros")
	ov["word/vbaProject.bin"] = ctVBA
	p.put("word/_rels/document.xml.rels", docxDocRels(
		[4]string{"rId9", "http://schemas.microsoft.com/office/2006/relationships/vbaProject", "vbaProject.bin", ""},
	))
	data := p.finish(ov)
	kept := mustClean(t, data, Options{})
	if !hasKind(kept.Report.Kept, KindScript) {
		t.Error("macros must be listed as kept")
	}
	if kept.Format != FormatDOCM {
		t.Errorf("format = %s, want DOCM", kept.Format)
	}
	if _, ok := readPkg(t, kept.Data)["word/vbaProject.bin"]; !ok {
		t.Error("macros are kept by default")
	}
	removed := mustClean(t, data, Options{RemoveHiddenContent: true})
	m := readPkg(t, removed.Data)
	if _, ok := m["word/vbaProject.bin"]; ok {
		t.Error("RemoveHiddenContent should remove the macro project")
	}
	if !strings.Contains(string(m["[Content_Types].xml"]), "wordprocessingml.document.main+xml") {
		t.Error("main content type should drop the macro-enabled type")
	}
	requirePackageConsistent(t, removed.Data)
}

// TestOOXMLEmbeddedPackageIsCleanedRecursively: an embedded workbook inside a
// document is cleaned with the same rules, and its canary is gone.
func TestOOXMLEmbeddedPackageIsCleanedRecursively(t *testing.T) {
	inner, innerOV := xlsxParts()
	innerData := inner.finish(innerOV)
	p, ov := docxParts()
	p.putBytes("word/embeddings/Microsoft_Excel_Worksheet.xlsx", innerData)
	ov["word/embeddings/Microsoft_Excel_Worksheet.xlsx"] = ctXMLSheetP + "sheet"
	p.put("word/_rels/document.xml.rels", docxDocRels(
		[4]string{"rId9", relBase + "package", "embeddings/Microsoft_Excel_Worksheet.xlsx", ""},
	))
	res := mustClean(t, p.finish(ov), Options{})
	requireNoCanary(t, res.Data, ooxCanary)
	if !hasKind(res.Report.Removed, KindHistory) {
		t.Error("the embedded workbook's findings must appear in the outer report")
	}
}

// TestOOXMLSignatureRemoved: a digital signature is removed and reported.
func TestOOXMLSignatureRemoved(t *testing.T) {
	res := mustClean(t, buildDOCX(), Options{})
	if !hasKind(res.Report.Removed, KindSignature) {
		t.Error("signature removal is not reported")
	}
	if _, ok := readPkg(t, res.Data)["_xmlsignatures/origin.sigs"]; ok {
		t.Error("signature part survives")
	}
}

// TestOOXMLEmptyRelationshipIDIsNotAReference: an empty r:id means no
// relationship, as on a slide-jump hyperlink. It must clean, not refuse.
func TestOOXMLEmptyRelationshipIDIsNotAReference(t *testing.T) {
	p, ov := pptxParts()
	p.put("ppt/slides/slide1.xml", xmlDecl+`<p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><p:cSld><p:spTree><p:sp><p:nvSpPr><p:cNvPr id="2" name="Title"/><p:nvPr/></p:nvSpPr><p:txBody><a:p><a:r><a:rPr><a:hlinkClick r:id="" action="ppaction://hlinkshowjump?jump=firstslide"/></a:rPr><a:t>Slide one</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`)
	res := mustClean(t, p.finish(ov), Options{})
	requirePackageConsistent(t, res.Data)
	if !bytes.Contains(readPkg(t, res.Data)["ppt/slides/slide1.xml"], []byte(`r:id=""`)) {
		t.Error("empty relationship id should stay as it is")
	}
}

// TestOOXMLLockedCanvasDrawingIsKept: a DrawingML lockedCanvas is part of the
// base drawing schema, not an extension. Dropping it removed a drawing from a
// real file and changed its pagination.
func TestOOXMLLockedCanvasDrawingIsKept(t *testing.T) {
	p, ov := docxParts()
	p.put("word/document.xml", xmlDecl+`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><w:body><w:p><w:r><w:drawing><a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/lockedCanvas"><lc:lockedCanvas xmlns:lc="http://schemas.openxmlformats.org/drawingml/2006/lockedCanvas"/></a:graphicData></a:graphic></w:drawing></w:r><w:r><w:t>Canvas text</w:t></w:r></w:p></w:body></w:document>`)
	res := mustClean(t, p.finish(ov), Options{})
	if !bytes.Contains(readPkg(t, res.Data)["word/document.xml"], []byte(":lockedCanvas")) {
		t.Error("lockedCanvas drawing was dropped")
	}
}

// TestOOXMLSmartArtDrawingIsKept: the cached SmartArt shapes live in the dsp
// (diagram drawing) namespace. A viewer that does not rebuild SmartArt draws
// only these shapes, so dropping them lost the text of a real deck.
func TestOOXMLSmartArtDrawingIsKept(t *testing.T) {
	p, ov := docxParts()
	p.put("word/document.xml", xmlDecl+`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><w:body><w:p><w:r><w:drawing><dsp:drawing xmlns:dsp="http://schemas.microsoft.com/office/drawing/2008/diagram"><dsp:spTree><dsp:sp><dsp:txBody><a:p><a:r><a:t>SMARTART7731</a:t></a:r></a:p></dsp:txBody></dsp:sp></dsp:spTree></dsp:drawing></w:drawing></w:r></w:p></w:body></w:document>`)
	res := mustClean(t, p.finish(ov), Options{})
	if !bytes.Contains(readPkg(t, res.Data)["word/document.xml"], []byte("SMARTART7731")) {
		t.Error("cached SmartArt shape text was dropped")
	}
}

// TestOOXMLElementWithoutNamespaceIsDropped: an element outside every namespace
// is not in any schema the cleaner knows, so it is dropped and reported rather
// than copied through.
func TestOOXMLElementWithoutNamespaceIsDropped(t *testing.T) {
	p, ov := docxParts()
	p.put("word/document.xml", xmlDecl+`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>Body</w:t></w:r><loose>NOSPACE7731</loose></w:p></w:body></w:document>`)
	res := mustClean(t, p.finish(ov), Options{})
	if bytes.Contains(readPkg(t, res.Data)["word/document.xml"], []byte("NOSPACE7731")) {
		t.Error("element without a namespace was copied through")
	}
}

// TestOOXMLPictureHoldingPDFIsRefused: an EMF part whose content is a PDF is
// not cleaned as a PDF, because the PDF trailer rule would drop the picture
// bytes after its %%EOF. The file is refused.
func TestOOXMLPictureHoldingPDFIsRefused(t *testing.T) {
	p, ov := docxParts()
	p.put("word/_rels/document.xml.rels", docxDocRels(
		[4]string{"rId20", relBase + "image", "media/image1.emf", ""},
	))
	p.putBytes("word/media/image1.emf", []byte("%PDF-1.4\n1 0 obj<<>>endobj\ntrailer<<>>\n%%EOF\nEMFRECORDS7731"))
	ov["word/media/image1.emf"] = "image/x-emf"
	_, err := Clean(context.Background(), p.finish(ov), Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

// TestOOXMLSplitFieldFragmentIsLeftAlone: Word can split one field instruction
// across runs. A fragment with an open quote has no whole target, and it must
// not be blanked, because that breaks the result that follows.
func TestOOXMLSplitFieldFragmentIsLeftAlone(t *testing.T) {
	p, ov := docxParts()
	p.put("word/document.xml", xmlDecl+`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> HYPERLINK "</w:instrText></w:r><w:r><w:instrText xml:space="preserve">\l "Table8"</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>10</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p></w:body></w:document>`)
	res := mustClean(t, p.finish(ov), Options{})
	if !bytes.Contains(readPkg(t, res.Data)["word/document.xml"], []byte("<w:t>10</w:t>")) {
		t.Error("field result was lost")
	}
}

// TestOOXMLDefinedNameFreeTextIsRemoved: the comment, description, help, status
// bar and custom menu of a defined name are free text typed by a person.
func TestOOXMLDefinedNameFreeTextIsRemoved(t *testing.T) {
	p, ov := xlsxParts()
	p.put("xl/workbook.xml", xmlDecl+`<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="Sheet1" sheetId="1" r:id="rId1"/></sheets><definedNames><definedName name="Pick" comment="FREETEXT7731" description="FREETEXT7731d" help="FREETEXT7731h" statusBar="FREETEXT7731s" customMenu="FREETEXT7731m">Sheet1!$A$1</definedName></definedNames></workbook>`)
	res := mustClean(t, p.finish(ov), Options{})
	if bytes.Contains(readPkg(t, res.Data)["xl/workbook.xml"], []byte("FREETEXT7731")) {
		t.Error("defined name free text survived")
	}
}

// splitFieldDoc builds a document whose HYPERLINK field target is split over
// several instrText runs, the way Word writes long instructions. The local
// path in the target must not survive, and the result must stay.
func splitFieldDoc(instr ...string) string {
	var b strings.Builder
	b.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r>`)
	for _, s := range instr {
		b.WriteString(`<w:r><w:instrText xml:space="preserve">` + s + `</w:instrText></w:r>`)
	}
	b.WriteString(`<w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>Shown result 7731</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p></w:body></w:document>`)
	return b.String()
}

// TestOOXMLSplitLocalFieldTargetIsRemoved: a HYPERLINK whose local file path is
// split over runs leaks the path unless the fragments are joined first.
func TestOOXMLSplitLocalFieldTargetIsRemoved(t *testing.T) {
	p, ov := docxParts()
	p.put("word/document.xml", xmlDecl+splitFieldDoc(` HYPERLINK "C:\Users\CANARYSPLIT7731\`, `report.docx"`))
	res := mustClean(t, p.finish(ov), Options{})
	doc := readPkg(t, res.Data)["word/document.xml"]
	if bytes.Contains(doc, []byte("CANARYSPLIT7731")) {
		t.Error("local path split over field instruction runs survived")
	}
	if !bytes.Contains(doc, []byte("Shown result 7731")) {
		t.Error("field result was lost")
	}
}

// TestOOXMLParaIDRenumberedConsistently: a paragraph identifier used by the
// document and by the extended comment part must map to the same new value in
// both, and the original value must not survive.
func TestOOXMLParaIDRenumberedConsistently(t *testing.T) {
	p, ov := docxParts()
	p.put("word/document.xml", xmlDecl+`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body><w:p w14:paraId="7AB3C9D1" w14:textId="77777777"><w:r><w:t>Body</w:t></w:r></w:p><w:p w14:paraId="1F2E3D4C"><w:r><w:t>More</w:t></w:r></w:p></w:body></w:document>`)
	res := mustClean(t, p.finish(ov), Options{})
	doc := readPkg(t, res.Data)["word/document.xml"]
	if bytes.Contains(doc, []byte("7AB3C9D1")) || bytes.Contains(doc, []byte("textId")) {
		t.Error("original paragraph identifier or textId survived")
	}
	if !bytes.Contains(doc, []byte(`w14:paraId="00000001"`)) || !bytes.Contains(doc, []byte(`w14:paraId="00000002"`)) {
		t.Errorf("identifiers not numbered sequentially: %s", doc)
	}
}

// TestOOXMLConnectionIDIsRemovedNotRefused: a data connection id names an
// external source. The id goes and the file cleans; cached values stay.
func TestOOXMLConnectionIDIsRemovedNotRefused(t *testing.T) {
	p, ov := xlsxParts()
	p.put("xl/worksheets/sheet1.xml", xmlDecl+`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData connectionId="CONN7731"><row r="1"><c r="A1"><v>42</v></c></row></sheetData></worksheet>`)
	res := mustClean(t, p.finish(ov), Options{})
	sheet := readPkg(t, res.Data)["xl/worksheets/sheet1.xml"]
	if bytes.Contains(sheet, []byte("CONN7731")) || !bytes.Contains(sheet, []byte("<v>42</v>")) {
		t.Errorf("connection id not removed or cached value lost: %s", sheet)
	}
}

// plantEveryElement rebuilds a package once per element of part, with a
// canary attribute on that element and, separately, a canary child element in
// the main Word namespace. The canary must never reach the output. An element
// in a main namespace that the table does not list must refuse the file.
func plantEveryElement(t *testing.T, build func() (*ooxPkg, map[string]string), part string) {
	t.Helper()
	const canary = "CANARYPLANT7731"
	base, _ := build()
	src := base.data[part]
	root, _, err := parseXMLSafe(src, 1<<20)
	if err != nil {
		t.Fatalf("base %s: %v", part, err)
	}
	count, skipped := 0, 0
	root.walk(func(e *xmlNode) {
		count++
		if _, ok := vocabKeyOf(e.space); !ok {
			skipped++
		}
	})
	// The table covers the four main namespaces only. Elements in other
	// namespaces (drawing containers, VML, compatibility) are not planted: their
	// unqualified attributes carry meaning the table does not describe.
	t.Logf("%s: planting at %d of %d elements (others are outside the table)", part, count-skipped, count)
	for i := 0; i < count; i++ {
		if _, ok := vocabKeyOf(elementAt(src, i)); !ok {
			continue
		}
		for _, child := range []bool{false, true} {
			p, ov := build()
			tree, _, _ := parseXMLSafe(src, 1<<20)
			n := 0
			tree.walk(func(e *xmlNode) {
				if n == i {
					if child {
						e.kids = append(e.kids, &xmlNode{kind: xmlElem, space: root.space, prefix: root.prefix, local: "zzplant",
							kids: []*xmlNode{{kind: xmlText, text: canary}}})
					} else {
						e.attrs = append(e.attrs, xmlAttr{local: "zzplant", value: canary})
					}
				}
				n++
			})
			p.putBytes(part, marshalXML(tree))
			data := p.finish(ov)
			res, err := Clean(context.Background(), data, Options{})
			if child {
				if !errors.Is(err, ErrUnsupported) {
					t.Fatalf("%s element %d: planted main-namespace element: err = %v, want ErrUnsupported", part, i, err)
				}
				continue
			}
			if err != nil {
				continue // refusing the file is also safe
			}
			if bytes.Contains(readPkg(t, res.Data)[part], []byte(canary)) {
				t.Fatalf("%s element %d: planted attribute survived", part, i)
			}
		}
	}
}

func TestOOXMLPlantedUnknownsDocx(t *testing.T) {
	plantEveryElement(t, docxParts, "word/document.xml")
}

func TestOOXMLPlantedUnknownsXlsx(t *testing.T) {
	plantEveryElement(t, xlsxParts, "xl/worksheets/sheet1.xml")
}

func TestOOXMLPlantedUnknownsPptx(t *testing.T) {
	plantEveryElement(t, pptxParts, "ppt/slides/slide1.xml")
}

// elementAt returns the namespace of the i-th element in document order.
func elementAt(src []byte, i int) string {
	root, _, err := parseXMLSafe(src, 1<<20)
	if err != nil {
		return ""
	}
	n, space := 0, ""
	root.walk(func(e *xmlNode) {
		if n == i {
			space = e.space
		}
		n++
	})
	return space
}

// TestOOXMLSimpleFieldLocalTargetIsRemoved: a simple field keeps its
// instruction in an attribute, not in instrText, and a local file target there
// leaks the same way.
func TestOOXMLSimpleFieldLocalTargetIsRemoved(t *testing.T) {
	p, ov := docxParts()
	p.put("word/document.xml", xmlDecl+`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:fldSimple w:instr=" INCLUDETEXT &quot;C:\Users\CANARYSIMPLE7731\notes.docx&quot; "><w:r><w:t>Shown 7731</w:t></w:r></w:fldSimple></w:p></w:body></w:document>`)
	res := mustClean(t, p.finish(ov), Options{})
	doc := readPkg(t, res.Data)["word/document.xml"]
	if bytes.Contains(doc, []byte("CANARYSIMPLE7731")) {
		t.Error("local target in a simple field instruction survived")
	}
	if !bytes.Contains(doc, []byte("Shown 7731")) {
		t.Error("simple field result was lost")
	}
}
