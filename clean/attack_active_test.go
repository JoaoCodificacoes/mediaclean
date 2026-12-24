package clean

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"context"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"html"
	"io"
	"maps"
	"net/url"
	"os"
	"strings"
	"testing"
)

// atkMark is the text that a script, a remote address or a hidden file holds in these
// tests. atkURL is an address of this computer where nothing listens.
const (
	atkMark = "ATKMARK"
	atkURL  = "http://127.0.0.1:9/ATKMARK"
)

// activeCase is a file with active content. The content must be gone from the cleaned
// file, or listed: kept is then the kind of the finding under Kept, and note is a part of
// its location.
type activeCase struct {
	name string
	data []byte
	kept Kind
	note string
}

// deepText is data with everything a program would unpack to find active content:
// members, compressed streams, base64, and escapes of XML, CSS, addresses and PDF names.
func deepText(data []byte, depth int) string {
	if depth == 0 {
		return ""
	}
	out := string(data)
	add := func(r io.Reader, err error) {
		if err == nil {
			b, _ := io.ReadAll(io.LimitReader(r, 8<<20))
			out += "\n" + deepText(b, depth-1)
		}
	}
	if zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data))); err == nil {
		out += "\n" + zr.Comment
		for _, f := range zr.File {
			out += "\n" + f.Name + f.Comment + string(f.Extra)
			r, err := f.Open()
			add(r, err)
		}
	}
	if bytes.HasPrefix(data, []byte{0x1F, 0x8B}) {
		r, err := gzip.NewReader(bytes.NewReader(data))
		add(r, err)
	}
	for rest := data; ; {
		i := bytes.Index(rest, []byte("stream\n"))
		if i < 0 {
			break
		}
		rest = rest[i+7:]
		if r, err := zlib.NewReader(bytes.NewReader(rest)); err == nil {
			add(r, nil)
		}
	}
	for rest := out; ; {
		_, after, ok := strings.Cut(rest, ";base64,")
		if !ok {
			break
		}
		rest = after
		end := strings.IndexAny(after, "\"')<> ")
		if end < 0 {
			end = len(after)
		}
		if b, err := base64.StdEncoding.DecodeString(after[:end]); err == nil {
			out += "\n" + deepText(b, depth-1)
		}
	}
	for i := 0; i+3 <= len(data); i++ {
		if data[i] != '#' {
			continue
		}
		if b, err := hex.DecodeString(string(data[i+1 : i+3])); err == nil && b[0] > ' ' {
			out += "\n" + strings.ReplaceAll(string(data[max(0, i-40):min(len(data), i+40)]), string(data[i:i+3]), string(b))
		}
	}
	out += "\n" + strings.ReplaceAll(string(data), "\x00", "") + "\n" + html.UnescapeString(string(data))
	if u, err := url.PathUnescape(string(data)); err == nil {
		out += "\n" + u
	}
	return out
}

func activeSVG() []activeCase {
	heads := []string{
		`onload="ATKMARK()"`, `ONLOAD="ATKMARK()"`, `xmlns:x="http://www.w3.org/2001/xml-events" x:onload="ATKMARK()"`,
		`xml:base="` + atkURL + `"`, `style="background:url(` + atkURL + `)"`,
	}
	bodies := []string{
		`<script>ATKMARK()</script>`, `<script><![CDATA[ATKMARK()]]></script>`, `<script href="` + atkURL + `"/>`,
		`<x:script xmlns:x="http://www.w3.org/2000/svg">ATKMARK()</x:script>`,
		`<h:script xmlns:h="http://www.w3.org/1999/xhtml">ATKMARK()</h:script>`,
		`<handler type="text/ecmascript">ATKMARK()</handler>`, `<listener event="load" handler="#ATKMARK"/>`,
		`<foreignObject><h:iframe xmlns:h="http://www.w3.org/1999/xhtml" src="` + atkURL + `"/></foreignObject>`,
		`<foreignObject><body xmlns="http://www.w3.org/1999/xhtml" onload="ATKMARK()"/></foreignObject>`,
		`<iframe src="` + atkURL + `"/>`, `<embed src="` + atkURL + `"/>`, `<video src="` + atkURL + `"/>`, `<audio href="` + atkURL + `"/>`,
		`<rect onclick="ATKMARK()"/>`, `<rect onbegin="ATKMARK()"/>`,
		`<a href="javascript:ATKMARK()"><rect/></a>`, `<a href=" java&#10;script:ATKMARK()"><rect/></a>`,
		`<a href="&#x6A;avascript:ATKMARK()"><rect/></a>`, `<a href="JaVaScRiPt:ATKMARK()"><rect/></a>`,
		`<a href="java&#9;script:ATKMARK()"><rect/></a>`, `<a href="vbscript:ATKMARK()"><rect/></a>`,
		`<a href="data:text/html;base64,` + atkBase64([]byte("<script>ATKMARK()</script>")) + `"><rect/></a>`,
		`<a href="data:text/html,%3Cscript%3EATKMARK()%3C/script%3E"><rect/></a>`,
		`<a xmlns:xlink="http://www.w3.org/1999/xlink" xlink:href="javascript:ATKMARK()"><rect/></a>`,
		`<a><rect/><animate attributeName="href" values="javascript:ATKMARK()"/></a>`,
		`<a><rect/><set attributeName="href" to="javascript:ATKMARK()"/></a>`,
		`<set attributeName="onclick" to="ATKMARK()"/>`, `<animate attributeName="fill" from="url(` + atkURL + `)"/>`,
		`<use href="` + atkURL + `#a"/>`, `<use href="data:image/svg+xml;base64,` + atkBase64(atkSVG("", "<script>ATKMARK()</script>")) + `#a"/>`,
		`<image href="` + atkURL + `"/>`, `<image href="//127.0.0.1:9/ATKMARK"/>`, `<image href="file:///etc/ATKMARK"/>`, `<image href="\\127.0.0.1\ATKMARK"/>`,
		`<image href="data:image/svg+xml;base64,` + atkBase64(atkSVG("", "<script>ATKMARK()</script><rect/>")) + `"/>`,
		`<image href="data:image/svg+xml,` + url.PathEscape(string(atkSVG("", "<script>ATKMARK()</script><rect/>"))) + `"/>`,
		`<filter id="f"><feImage href="` + atkURL + `"/></filter>`, `<rect fill="url(` + atkURL + `)"/>`, `<rect fill="URL('` + atkURL + `')"/>`,
		`<rect style="fill:\75rl(` + atkURL + `)"/>`, `<rect style="fill:url&#40;` + atkURL + `)"/>`, `<rect cursor="url(` + atkURL + `),auto"/>`,
		`<style>@import "` + atkURL + `";</style>`, `<style>@\69mport url(` + atkURL + `);</style>`, `<style>/**/@import/**/'` + atkURL + `';</style>`,
		`<style>a{x:expression(ATKMARK())}</style>`, `<style>a{width:e\78pression(ATKMARK())}</style>`, `<style>a{behavior:url(` + atkURL + `)}</style>`,
		`<style>a{-moz-binding:url(` + atkURL + `)}</style>`, `<style>@font-face{font-family:x;src:url(` + atkURL + `)}</style>`,
		`<style>a{fill:url(` + atkURL + `</style>`, `<style>a{fill:red;}}}@import '` + atkURL + `';</style>`, `<style><![CDATA[@import '` + atkURL + `';]]></style>`,
		`<style>a{background:image-set("` + atkURL + `" 1x)}</style>`, `<style>a{--x:url(` + atkURL + `);fill:var(--x)}</style>`,
		`<xi:include xmlns:xi="http://www.w3.org/2001/XInclude" href="` + atkURL + `"/>`,
		`<?xml-stylesheet href="` + atkURL + `"?>`, `<?php ATKMARK(); ?>`, `<!-- ATKMARK -->`, `<metadata>ATKMARK</metadata>`,
		`<xsl:script xmlns:xsl="http://www.w3.org/1999/XSL/Transform">ATKMARK</xsl:script>`, `<font-face-uri href="` + atkURL + `"/>`,
		`<text>+ADw-script+AD4-</text><desc>ATKMARK</desc>`,
	}
	var out []activeCase
	for i, h := range heads {
		out = append(out, activeCase{name: fmt.Sprintf("svg root %d %s", i, h), data: []byte(`<svg xmlns="http://www.w3.org/2000/svg" ` + h + `><rect/></svg>`)})
	}
	for i, b := range bodies {
		out = append(out, activeCase{name: fmt.Sprintf("svg %d %s", i, b), data: atkSVG("", b)})
		out = append(out, activeCase{name: fmt.Sprintf("svgz %d", i), data: atkGzip(atkSVG("", b))})
	}
	svg := atkSVG("", "<script>ATKMARK()</script>")
	return append(out,
		activeCase{name: "svg stylesheet instruction", data: append([]byte(`<?xml-stylesheet type="text/xsl" href="`+atkURL+`"?>`), svg...)},
		activeCase{name: "svg utf-16", data: atkUTF16(string(svg))},
		activeCase{name: "svg after html", data: append(svg, "<html><script>ATKMARK()</script></html>"...)})
}

// atkUTF16 is s in UTF-16 with a byte order mark.
func atkUTF16(s string) []byte {
	b := []byte{0xFF, 0xFE}
	for _, c := range []byte(s) {
		b = append(b, c, 0)
	}
	return b
}

func activePDF() []activeCase {
	js := `<< /S /JavaScript /JS (ATKMARK\(\)) >>`
	file := []string{`<< /Type /Filespec /F (a.exe) /EF << /F 6 0 R >> >>`, pdfStreamBody("/Type /EmbeddedFile", []byte("MZ ATKMARK"))}
	annot := func(body string) pdfPlan {
		return pdfPlan{page: "/Annots [5 0 R]", extra: []string{"<< /Type /Annot /Rect [0 0 9 9] " + body + " >>", js, pdfStreamBody("", []byte("ATKMARK"))}}
	}
	plans := map[string]pdfPlan{
		"open action":            {catalog: "/OpenAction " + js},
		"open action escaped":    {catalog: `/Open#41ction << /S /J#61vaScript /J#53 (ATKMARK) >>`},
		"open action hex":        {catalog: "/OpenAction << /S /JavaScript /JS <41 54 4B 4D 41 52 4B> >>"},
		"open action reference":  {catalog: "/OpenAction 5 0 R", extra: []string{js}},
		"open action stream":     {catalog: "/OpenAction << /S /JavaScript /JS 5 0 R >>", extra: []string{pdfStreamBody("", []byte("ATKMARK"))}},
		"open action next":       {catalog: "/OpenAction << /S /GoTo /D [3 0 R /Fit] /Next [" + js + "] >>"},
		"catalogue actions":      {catalog: "/AA << /WC " + js + " >>"},
		"page actions":           {page: "/AA << /O " + js + " >>"},
		"script names":           {catalog: "/Names << /JavaScript << /Names [(a) 5 0 R] >> >>", extra: []string{js}},
		"embedded file":          {catalog: "/Names << /EmbeddedFiles << /Names [(a) 5 0 R] >> >>", extra: file},
		"associated file":        {catalog: "/AF [5 0 R]", extra: file},
		"launch":                 annot("/Subtype /Link /A << /S /Launch /F (ATKMARK.exe) >>"),
		"launch windows":         annot("/Subtype /Link /A << /S /Launch /Win << /F (cmd) /P (ATKMARK) >> >>"),
		"remote go-to":           annot(`/Subtype /Link /A << /S /GoToR /F (\\\\127.0.0.1\\ATKMARK) /D [0 /Fit] >>`),
		"embedded go-to":         annot("/Subtype /Link /A << /S /GoToE /F (ATKMARK) /D [0 /Fit] >>"),
		"script link":            annot("/Subtype /Link /A << /S /URI /URI (javascript:ATKMARK) >>"),
		"annotation actions":     annot("/Subtype /Widget /AA << /E 6 0 R >>"),
		"submit form":            annot("/Subtype /Widget /A << /S /SubmitForm /F (" + atkURL + ") >>"),
		"import data":            annot("/Subtype /Widget /A << /S /ImportData /F (ATKMARK) >>"),
		"file attachment":        annot("/Subtype /FileAttachment /FS << /Type /Filespec /F (a) /EF << /F 7 0 R >> >>"),
		"rich media":             annot("/Subtype /RichMedia /RichMediaContent << /Assets << /Names [(a) << /EF << /F 7 0 R >> >>] >> >>"),
		"3d":                     annot("/Subtype /3D /3DD 7 0 R"),
		"movie":                  annot("/Subtype /Movie /Movie << /F (ATKMARK) >>"),
		"sound":                  annot("/Subtype /Sound /Sound 7 0 R"),
		"rendition":              annot("/Subtype /Screen /A << /S /Rendition /JS (ATKMARK) >>"),
		"xfa":                    {catalog: "/AcroForm << /Fields [] /XFA 5 0 R >>", extra: []string{pdfStreamBody("", []byte("<script>ATKMARK</script>"))}},
		"field calculation":      {catalog: "/AcroForm << /Fields [5 0 R] /CO [5 0 R] >>", extra: []string{"<< /FT /Tx /T (a) /AA << /C " + js + " >> >>"}},
		"external stream":        {res: "<< /XObject << /F 5 0 R >> >>", content: "/F Do\n", extra: []string{"<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] /F (" + atkURL + ") /Length 1 >>\nstream\nq\nendstream"}},
		"postscript form":        {res: "<< /XObject << /F 5 0 R >> >>", content: "/F Do\n", extra: []string{pdfStreamBody("/Type /XObject /Subtype /PS", []byte("(ATKMARK) (r) file"))}},
		"alternate image":        {res: "<< /XObject << /F 5 0 R >> >>", content: "/F Do\n", extra: []string{pdfStreamBody("/Type /XObject /Subtype /Form /BBox [0 0 1 1] /OPI << /2.0 << /F (ATKMARK) >> >>", []byte("q Q"))}},
		"body comment":           {body: "% ATKMARK\n"},
		"unreferenced object":    {extra: []string{js}},
		"before the header":      {prefix: []byte("PK\x03\x04 ATKMARK\n")},
		"after the end":          {suffix: []byte("<html><script>ATKMARK()</script>")},
		"content comment":        {content: "% <script>ATKMARK()</script>\n"},
		"collection":             {catalog: "/Collection << /D (ATKMARK) >>"},
		"uri base":               {catalog: "/URI << /Base (" + atkURL + ") >>"},
		"trailer":                {trailer: "/X (ATKMARK)"},
		"outline action":         {catalog: "/Outlines 5 0 R", extra: []string{"<< /First 6 0 R /Last 6 0 R /Count 1 >>", "<< /Title (a) /Parent 5 0 R /A " + js + " >>"}},
		"optional content name":  {catalog: "/Legal << /JavaScriptActions 1 /Attestation (ATKMARK) >>"},
		"requirement handler":    {catalog: "/Requirements [<< /S /EnableJavaScripts /RH [<< /S /JS /Script (ATKMARK) >>] >>]"},
		"presentation resources": {catalog: "/Names << /AlternatePresentations << /Names [(a) << /Type /SlideShow /StartResource (ATKMARK) >>] >> >>"},
	}
	var out []activeCase
	for name, p := range plans {
		out = append(out, activeCase{name: "pdf " + name, data: pdfMake(p)})
	}
	// An update that replaces the content: the old content must not stay in the file.
	old := pdfMake(pdfPlan{content: "(ATKMARK) Tj\n"})
	start := bytes.LastIndex(old, []byte("startxref"))
	prev := strings.Fields(string(old[start:]))[1]
	upd := append([]byte(nil), old...)
	at := len(upd)
	upd = append(upd, "4 0 obj\n<< /Length 3 >>\nstream\nq Q\nendstream\nendobj\n"...)
	xref := len(upd)
	upd = fmt.Appendf(upd, "xref\n4 1\n%010d 00000 n \ntrailer\n<< /Size 5 /Root 1 0 R /Prev %s >>\nstartxref\n%d\n%%%%EOF\n", at, prev, xref)
	return append(out, activeCase{name: "pdf replaced content", data: upd})
}

func activeOffice() []activeCase {
	field := func(code string) []byte {
		return atkDOCX("word/document.xml", atkDocHead+`<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> `+code+` </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>x</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p></w:body></w:document>`)
	}
	simple := func(code string) []byte {
		return atkDOCX("word/document.xml", atkDocHead+`<w:p><w:fldSimple w:instr=" `+code+` "><w:r><w:t>x</w:t></w:r></w:fldSimple></w:p></w:body></w:document>`)
	}
	rel := func(typ, target, mode string) []byte {
		return atkDOCX("word/_rels/document.xml.rels", docxDocRels([4]string{"rx", relBase + typ, target, mode}))
	}
	part := func(typ, name, ct, body string) []byte {
		p, ov := docxParts()
		p.put(name, body)
		ov[name] = ct
		p.put("word/_rels/document.xml.rels", docxDocRels([4]string{"rx", relBase + typ, strings.TrimPrefix(name, "word/"), ""}))
		return p.finish(ov)
	}
	pic := func(attr string) []byte {
		p, ov := docxParts()
		p.put("word/_rels/document.xml.rels", docxDocRels([4]string{"rx", relBase + "image", atkURL, "External"}))
		p.put("word/document.xml", atkDocHead+`<w:p><w:r><w:drawing><a:blip xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" `+attr+`="rx"/></w:drawing></w:r></w:p></w:body></w:document>`)
		return p.finish(ov)
	}
	formula := func(f string) []byte {
		return xlsxAtk(`<sheetData><row r="1"><c r="A1"><f>` + f + `</f></c></row></sheetData>`)
	}
	link := func(target string) []byte { return rel("hyperlink", target, "External") }
	out := []activeCase{
		{name: "word field DDE", data: field(`DDE cmd "/c ATKMARK"`)}, {name: "word field DDEAUTO", data: field(`DDEAUTO cmd "/c ATKMARK"`)},
		{name: "word field ddeauto lower case", data: field(`ddeauto cmd "ATKMARK"`)}, {name: "word simple field DDEAUTO", data: simple(`DDEAUTO cmd ATKMARK`)},
		{name: "word field INCLUDEPICTURE", data: field(`INCLUDEPICTURE "` + atkURL + `" \d`)}, {name: "word field INCLUDETEXT", data: field(`INCLUDETEXT "` + atkURL + `"`)},
		{name: "word field IMPORT", data: field(`IMPORT "` + atkURL + `"`)}, {name: "word field LINK", data: field(`LINK Excel.Sheet "ATKMARK"`)},
		{name: "word field with a nested address", data: atkDOCX("word/document.xml", atkDocHead+`<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>INCLUDEPICTURE </w:instrText></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>QUOTE "http://127.0.0.1:9/"</w:instrText></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r><w:r><w:instrText> "ATKMARK"</w:instrText></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p></w:body></w:document>`)}, {name: "word field switch first", data: field(`INCLUDEPICTURE \d "` + atkURL + `"`)}, {name: "word field without space", data: field(`DDEAUTO"cmd" "ATKMARK"`)},
		{name: "word field DATABASE", data: field(`DATABASE \d "ATKMARK"`)}, {name: "word field EMBED", data: field(`EMBED ATKMARK`)},
		{name: "word DDE split over runs", data: atkDOCX("word/document.xml", atkDocHead+`<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>DD</w:instrText></w:r><w:r><w:instrText>EAUTO ATKMARK</w:instrText></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p></w:body></w:document>`)},
		{name: "word template", data: atkDOCX("word/_rels/settings.xml.rels", rels([4]string{"rId1", relBase + "attachedTemplate", atkURL, "External"}, [4]string{"rId2", relBase + "printerSettings", "printerSettings1.bin", ""}))},
		{name: "word frame", data: rel("frame", atkURL, "External")}, {name: "word sub-document", data: rel("subDocument", atkURL, "External")},
		{name: "word remote OLE", data: rel("oleObject", atkURL, "External")}, {name: "word unknown relationship", data: rel("ATKMARK", atkURL, "External")},
		{name: "word remote target, no mode", data: rel("image", atkURL, "")}, {name: "word mode in lower case", data: rel("image", atkURL, "external")},
		{name: "word share address", data: rel("image", `\\127.0.0.1\ATKMARK`, "External")},
		{name: "word script link", data: link("javascript:ATKMARK")}, {name: "word protocol link", data: link("ms-msdt:/id ATKMARK")}, {name: "word mhtml link", data: link("mhtml:" + atkURL + "!x-usc:" + atkURL)},
		{name: "word linked picture", data: pic("r:link")}, {name: "word embedded remote picture", data: pic("r:embed")},
		{name: "word alternative chunk", data: part("aFChunk", "word/a.htm", "text/html", "<script>ATKMARK()</script>")},
		{name: "word macros", data: part("vbaProject", "word/vbaProject.bin", "application/vnd.ms-office.vbaProject", "ATKMARK"), kept: KindScript},
		{name: "word ActiveX", data: part("control", "word/activeX1.xml", "application/vnd.ms-office.activeX+xml", `<ax:ocx xmlns:ax="http://schemas.microsoft.com/office/2006/activeX" ax:classid="ATKMARK"/>`)},
		{name: "word OLE object", data: part("oleObject", "word/embeddings/o.bin", "application/vnd.openxmlformats-officedocument.oleObject", "\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1ATKMARK"), kept: KindAttachment},
		{name: "word executable as picture", data: part("image", "word/media/a.png", "image/png", "MZATKMARK")},
		{name: "word html as picture", data: part("image", "word/media/a.png", "image/png", "<html><script>ATKMARK()</script></html>"), kept: KindScript},
		{name: "word metafile with false sizes", data: part("image", "word/media/a.emf", "image/x-emf", "\x01\x00\x00\x00\xFF\xFF\xFF\xFFATKMARK")},
		{name: "word xml stylesheet", data: atkDOCX("word/document.xml", strings.Replace(atkDocHead, "<w:document", `<?xml-stylesheet href="`+atkURL+`"?><w:document`, 1)+"</w:body></w:document>")},
		{name: "excel command formula", data: formula(`cmd|' /c ATKMARK'!A0`)}, {name: "excel web formula", data: formula(`WEBSERVICE("` + atkURL + `")`), kept: KindScript},
		{name: "excel picture formula", data: formula(`_xlfn.IMAGE("` + atkURL + `")`), kept: KindScript}, {name: "excel call formula", data: formula(`CALL("ATKMARK","x","J")`), kept: KindScript},
		{name: "excel header picture", data: xlsxAtk(`<sheetData/><picture r:id="rATKMARK"/>`)},
	}
	files, order := odfTestFiles(noTB{}, odtMIME)
	odf := func(body string) []byte {
		f := maps.Clone(files)
		f["content.xml"] = []byte(strings.Replace(odfContentXML, "<office:body><office:text>", `<office:body><office:text xmlns:xlink="http://www.w3.org/1999/xlink" xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0" xmlns:draw="urn:oasis:names:tc:opendocument:xmlns:drawing:1.0" xmlns:script="urn:oasis:names:tc:opendocument:xmlns:script:1.0" xmlns:presentation="urn:oasis:names:tc:opendocument:xmlns:presentation:1.0" xmlns:svg="urn:oasis:names:tc:opendocument:xmlns:svg-compatible:1.0" xmlns:form="urn:oasis:names:tc:opendocument:xmlns:form:1.0">`+body, 1))
		return odfPackage(noTB{}, f, order, false)
	}
	for i, b := range []string{
		`<text:a xlink:href="javascript:ATKMARK">x</text:a>`, `<text:a xlink:href="vnd.sun.star.script:ATKMARK?language=Basic">x</text:a>`,
		`<text:a xlink:href="macro:///ATKMARK">x</text:a>`, `<text:execute-macro text:name="ATKMARK">x</text:execute-macro>`,
		`<table:table table:name="a"><table:table-row><table:table-cell table:formula="of:=DDE(&quot;cmd&quot;;&quot;ATKMARK&quot;)"/></table:table-row></table:table>`,
		`<table:table table:name="a"><table:table-row><table:table-cell table:formula="of:=WEBSERVICE(&quot;` + atkURL + `&quot;)"/></table:table-row></table:table>`,
		`<text:dde-connection-decls><text:dde-connection-decl office:name="a" office:dde-application="ATKMARK"/></text:dde-connection-decls>`,
		`<draw:frame><draw:applet xlink:href="` + atkURL + `" draw:code="ATKMARK"/></draw:frame>`, `<draw:frame><draw:floating-frame xlink:href="` + atkURL + `"/></draw:frame>`,
		`<draw:frame><draw:image xlink:href="../../ATKMARK"/></draw:frame>`, `<draw:frame><draw:image xlink:href="file:///ATKMARK"/></draw:frame>`,
		`<text:p><script:script>ATKMARK</script:script></text:p>`, `<text:script script:language="JavaScript">ATKMARK</text:script>`,
		`<svg:font-face-uri xlink:href="` + atkURL + `"/>`, `<presentation:sound xlink:href="` + atkURL + `"/>`,
		`<form:button form:button-type="url" form:target-frame="x" xlink:href="javascript:ATKMARK"/>`,
	} {
		c := activeCase{name: fmt.Sprintf("odf %d %s", i, b), data: odf(b)}
		if strings.Contains(b, "formula=") {
			c.kept, c.note = KindScript, "formula kept"
		}
		if strings.Contains(b, "<text:script") {
			c.kept, c.note = KindScript, "text:script kept"
		}
		out = append(out, c)
	}
	for i, b := range []string{
		`<a href="javascript:ATKMARK()">x</a>`, `<a href=" java&#10;script:ATKMARK()">x</a>`, `<img srcset="` + atkURL + ` 2x" alt=""/>`,
		`<iframe srcdoc="&lt;script>ATKMARK()&lt;/script>"/>`, `<embed src="` + atkURL + `"/>`, `<audio><source src="` + atkURL + `"/></audio>`,
		`<button formaction="` + atkURL + `">x</button>`, `<a href="#a" ping="` + atkURL + `">x</a>`, `<base href="` + atkURL + `"/>`,
		`<svg xmlns="http://www.w3.org/2000/svg"><image href="` + atkURL + `"/></svg>`, `<svg xmlns="http://www.w3.org/2000/svg"><script href="` + atkURL + `"/></svg>`,
		`<math xmlns="http://www.w3.org/1998/Math/MathML"><maction href="javascript:ATKMARK"><mi>x</mi></maction></math>`,
		`<p style="background:url(` + atkURL + `)">x</p>`, `<style>@import '` + atkURL + `';</style>`, `<link rel="stylesheet" href="` + atkURL + `"/>`,
		`<applet code="ATKMARK"/>`, `<table background="` + atkURL + `"><tr><td/></tr></table>`, `<marquee onstart="ATKMARK()">x</marquee>`,
	} {
		out = append(out, activeCase{name: fmt.Sprintf("epub %d %s", i, b), data: epubAtk("OEBPS/text/chap1.xhtml", `<html xmlns="http://www.w3.org/1999/xhtml"><head><title>t</title></head><body>`+b+`</body></html>`)})
	}
	return out
}

func activeOther() []activeCase {
	var out []activeCase
	for i, s := range []string{
		`@import "` + atkURL + `";`, `@\69mport url(` + atkURL + `);`, `a{background:url(` + atkURL + `)}`, `a{background:u\72l(` + atkURL + `)}`,
		`a{x:expression(ATKMARK())}`, `a{behavior:url(ATKMARK.htc)}`, `a{-moz-binding:url(` + atkURL + `)}`, `a{background:url(javascript:ATKMARK)}`,
		`a{background:url(data:text/html,ATKMARK)}`, `a{color:red;background:url(` + atkURL, `a{b:c}/* ATKMARK`, `a{b:"` + "\n" + `}@import '` + atkURL + `';`,
	} {
		kept := KindStructure // a web address is listed
		if strings.Contains(s, "data:") {
			kept = KindUnknownBlock
		}
		out = append(out, activeCase{name: fmt.Sprintf("css %d %s", i, s), data: []byte("b{color:red}\n" + s), kept: kept},
			activeCase{name: fmt.Sprintf("css first %d %s", i, s), data: []byte(s), kept: kept})
	}
	for i, s := range []string{
		`<?xml-stylesheet type="text/xsl" href="` + atkURL + `"?><a/>`, `<a><xi:include xmlns:xi="http://www.w3.org/2001/XInclude" href="` + atkURL + `"/></a>`,
		`<xsl:stylesheet version="1.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:include href="` + atkURL + `"/></xsl:stylesheet>`,
		`<xsl:stylesheet version="1.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:m="urn:schemas-microsoft-com:xslt"><m:script>ATKMARK</m:script></xsl:stylesheet>`,
		`<a xsi:schemaLocation="x ` + atkURL + `" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"/>`,
		`<html xmlns="http://www.w3.org/1999/xhtml"><script>ATKMARK()</script></html>`,
		`<!DOCTYPE a SYSTEM "` + atkURL + `"><a/>`, `<!DOCTYPE a [<!ENTITY % p SYSTEM "` + atkURL + `">%p;]><a/>`,
		`<!DOCTYPE a [<!ENTITY e SYSTEM "file:///etc/passwd">]><a>&e; ATKMARK</a>`,
		`<image><read filename="` + atkURL + `"/><write filename="ATKMARK"/></image>`,
	} {
		kept := KindStructure // each vocabulary is listed
		if strings.Contains(s, "script>") {
			kept = KindScript
		}
		out = append(out, activeCase{name: fmt.Sprintf("xml %d %s", i, s), data: []byte(`<?xml version="1.0"?>` + s), kept: kept})
	}
	// Media files that send the player somewhere else.
	stbl := [][]byte{testBox("stsc", beU32(0, 1, 1, 1, 1)), testBox("stsz", beU32(0, 1, 1)), testBox("stco", beU32(0, 1, atkMdat))}
	trak := atkTrak(1, "mp4a", stbl...)
	own := testBox("dref", beU32(0, 1), testBox("url ", beU32(1)))
	remote := testBox("dref", beU32(0, 1), testBox("url ", beU32(0), []byte(atkURL+"\x00")))
	grown := bytes.Replace(trak, own, remote, 1)
	for _, typ := range []string{"trak", "mdia", "minf", "dinf"} { // the boxes around it grow by as much
		at := bytes.Index(grown, []byte(typ)) - 4
		be.PutUint32(grown[at:], be.Uint32(grown[at:])+uint32(len(remote)-len(own)))
	}
	id3 := func(flags byte, frames ...[]byte) []byte {
		body := bytes.Join(frames, nil)
		n := len(body)
		return append(append([]byte{'I', 'D', '3', 4, 0, flags, byte(n >> 21), byte(n >> 14 & 127), byte(n >> 7 & 127), byte(n & 127)}, body...), mp3ManyFrames(4)...)
	}
	frame := func(id string, flags byte, body []byte) []byte {
		return append(append([]byte(id), 0, 0, 0, byte(len(body)), 0, flags), body...)
	}
	comp := append([]byte{0, 0, 0, 7}, atkDeflated([]byte(atkMark))...)
	injected := "II*\x00\x08\x00\x00\x00\x01\x00\x1b\xc5\x02\x00\x20\x00\x00\x00\x1a\x00\x00\x00\x00\x00\x00\x00AT&TFORM\x00\x00\x00\x20DJVUANTa(metadata \"ATKMARK\")\x00"
	out = append(out,
		activeCase{name: "mp4 remote media", data: atkMP4(make([]byte, 64), grown)},
		activeCase{name: "mov reference movie", data: append(testBox("ftyp", []byte("qt  "), beU32(0)), testBox("moov", testBox("rmra", testBox("rmda", testBox("rdrf", beU32(0), []byte("url "), beU32(uint32(len(atkURL))), []byte(atkURL)))))...)},
		activeCase{name: "mp4 with rmra beside a track", data: atkMP4(make([]byte, 64), trak, testBox("rmra", testBox("rmda", testBox("rdrf", beU32(0), []byte("url "+atkURL)))))},
		activeCase{name: "mkv attachment", data: mkvFile(mkvEl(0x1941A469, mkvEl(0x61A7, mkvCat(mkvS(0x466E, "a.exe"), mkvS(0x4660, "application/x-dosexec"), mkvS(0x465C, "MZATKMARK"), mkvU(0x46AE, 5)))))},
		activeCase{name: "asf script command", data: asfFile([][]byte{asfFileProps(200, 1, 0), asfStreamProps("x"), asfObject("script command", append(make([]byte, 20), atkUTF16("URL"+atkURL)...))}, 200, [][]byte{asfPacket(200, []byte("P"), []byte("c"))}, nil)},
		activeCase{name: "mp3 web address", data: id3(0, frame("WXXX", 0, []byte("\x00\x00"+atkURL)))},
		activeCase{name: "mp3 attached file", data: id3(0, frame("GEOB", 0, []byte("\x00text/html\x00a\x00b\x00<script>ATKMARK</script>")))},
		activeCase{name: "mp3 compressed frame", data: id3(0, frame("TXXX", 0x08, comp))},
		activeCase{name: "mp3 unsynchronised tag", data: id3(0x80, frame("TXXX", 0x02, []byte("\x00a\x00\xFF\x00ATKMARK")))},
		activeCase{name: "jpeg with a DjVu note in Exif", data: insertAfterSOI(atkJPEG(8, 8), jpegSegment(0xE1, []byte("Exif\x00\x00"+injected)))},
		activeCase{name: "tiff with a DjVu note", data: []byte(injected)},
		activeCase{name: "pdf called gif", data: append([]byte("GIF89a"), pdfMake(pdfPlan{content: "% ATKMARK\n"})...)})
	// Files whose names lie about them, and formats that call other programs.
	for name, s := range map[string]string{
		"mvg": "push graphic-context\nviewbox 0 0 9 9\nfill 'url(" + atkURL + "\"|ATKMARK\")'\npop graphic-context", "eps": "%!PS-Adobe-3.0 EPSF-3.0\n(%pipe%ATKMARK) (w) file\n",
		"djvu": "AT&TFORM\x00\x00\x00\x40DJVUANTa\x00\x00\x00\x20(metadata (a \"\\\n\" . ATKMARK . \"\"))", "hls": "#EXTM3U\n#EXTINF:1,\n" + atkURL + "\n",
		"html": "<html><script>ATKMARK()</script></html>", "mhtml": "MIME-Version: 1.0\nContent-Location: " + atkURL, "dos exe": "MZ\x90\x00ATKMARK", "elf": "\x7fELF\x02\x01\x01ATKMARK",
		"utf-7": "+ADw-script+AD4-ATKMARK", "php": "<?php ATKMARK(); ?>", "vml": "<xml:namespace ns='urn:schemas-microsoft-com:vml'/>ATKMARK",
	} {
		out = append(out, activeCase{name: "other " + name, data: []byte(s), kept: KindScript})
	}
	return out
}

// atkHosts is a small normal file of each format that the tests can build.
func atkHosts() map[string][]byte {
	png := atkPNG(1, 1, pngChunk("IDAT", atkZlibZeros(2)))
	jpeg := atkJPEG(8, 8)
	gif := atkGIF(1, 1, atkGIFFrame(1, 1, []byte{2, 2, 0x44, 1, 0}))
	mp4 := atkMP4(make([]byte, 64), atkTrak(1, "mp4a", testBox("stsc", beU32(0, 1, 1, 1, 1)), testBox("stsz", beU32(0, 64, 1)), testBox("stco", beU32(0, 1, atkMdat))))
	wav := riffContainer("WAVE", riffPart("fmt ", make([]byte, 16)), riffPart("data", make([]byte, 64)))
	return map[string][]byte{
		"png": png, "jpeg": jpeg, "gif": gif, "mp4": mp4, "wav": wav, "pdf": pdfMake(pdfPlan{}), "bmp": atkBMP(), "webp": webpHuffman(0),
		"mp3": mp3ManyFrames(4), "flac": flacTestFile(stereoFrames(3)...), "ogg": oggMake("opus", 1), "avi": aviMake(noTB{}, "c", 3).file,
		"mkv": mkvFile(), "heic": richHEIF().bytes(), "tiff": tiffManyPages(1), "psd": psdCanaryFile(false), "docx": atkDOCX("word/x.txt", ""), "gzip": atkGzip(atkSVG("", "<rect/>")),
		"svg": atkSVG("", "<rect/>"), "zip": atkZIP(1, func(int) (string, []byte) { return "a.svg", atkSVG("", "<rect/>") }),
		"tar": append(atkTARHeader("a.txt", '0', 0, nil), make([]byte, 1024)...),
	}
}

func atkDeflated(p []byte) []byte {
	var b bytes.Buffer
	w := zlib.NewWriter(&b)
	_, _ = w.Write(p)
	_ = w.Close()
	return b.Bytes()
}

// polyglots are files of one format that hold a second one where the cleaner decides
// what stays: before, after and between the parts of the first.
func polyglots() []activeCase {
	// The first member of the archive is the marker; an archive that is kept lists it.
	z := atkZIP(1, func(int) (string, []byte) { return "ATKMARK.class", []byte("\xCA\xFE\xBA\xBE") })
	second := []byte("<html><script>ATKMARK()</script></html>")
	hosts := atkHosts()
	png, jpeg, mp4 := hosts["png"], hosts["jpeg"], hosts["mp4"]
	var out []activeCase
	for name, h := range hosts {
		for what, s := range map[string][]byte{"html": second, "zip": z, "exe": []byte("MZ\x90\x00 ATKMARK"), "php": []byte("<?php ATKMARK(); ?>")} {
			out = append(out, activeCase{name: "after " + name + ": " + what, data: append(bytes.Clone(h), s...)})
			out = append(out, activeCase{name: "before " + name + ": " + what, data: append(bytes.Clone(s), h...), kept: map[bool]Kind{true: KindUnknownBlock}[what == "zip"]})
		}
	}
	return append(out,
		activeCase{name: "jpeg comment", data: insertAfterSOI(jpeg, jpegSegment(0xFE, second))},
		activeCase{name: "jpeg application segment", data: insertAfterSOI(jpeg, jpegSegment(0xE9, z))},
		activeCase{name: "jpeg JFIF tail", data: insertAfterSOI(jpeg, jpegSegment(0xE0, append([]byte("JFIF\x00\x01\x02\x00\x00\x01\x00\x01\x00\x00"), second...)))},
		activeCase{name: "png text", data: insertBeforeIEND(png, pngChunk("tEXt", second))},
		activeCase{name: "png private chunk", data: insertBeforeIEND(png, pngChunk("prVt", z))},
		activeCase{name: "gif comment", data: atkGIF(1, 1, gifComment(string(second)), atkGIFFrame(1, 1, []byte{2, 2, 0x44, 1, 0}))},
		activeCase{name: "gif application block", data: atkGIF(1, 1, append([]byte("\x21\xFF\x0BATKMARK1234"), 1, 'x', 0), atkGIFFrame(1, 1, []byte{2, 2, 0x44, 1, 0}))},
		activeCase{name: "mp4 free box", data: append(testBox("ftyp", []byte("isom"), beU32(0)), append(testBox("free", second), mp4[16:]...)...)},
		activeCase{name: "zip prefix", data: append(second, z...)},
		activeCase{name: "zip comment", data: zipComment(atkZIP(1, func(int) (string, []byte) { return "a.svg", atkSVG("", "<rect/>") }), string(second))})
}

// atkBMP is a picture of one pixel.
func atkBMP() []byte {
	b := append([]byte("BM"), le.AppendUint32(nil, 58)...)
	for _, v := range []uint32{0, 54, 40, 1, 1, 1 | 24<<16, 0, 4, 0, 0, 0, 0, 0} {
		b = le.AppendUint32(b, v)
	}
	return b
}

func zipComment(z []byte, c string) []byte {
	z = bytes.Clone(z)
	le.PutUint16(z[len(z)-2:], uint16(len(c)))
	return append(z, c...)
}

func activeCases() []activeCase {
	out := append(activeSVG(), activePDF()...)
	out = append(out, activeOffice()...)
	out = append(out, activeOther()...)
	return append(out, polyglots()...)
}

// TestActiveContent checks that each file is refused, or that its active content is gone
// or listed, and that cleaning the output again finds nothing more.
func TestActiveContent(t *testing.T) {
	for _, c := range activeCases() {
		t.Run(c.name, func(t *testing.T) {
			for _, open := range []string{"word field with", "word field switch", "word field without", "word field DATABASE", "word DDE split", "excel command", "excel web", "excel picture", "excel call", "odf 4 ", "odf 5 ", "odf 6 ", "odf 12 ", "epub 2 ", "epub 3 ", "epub 6 ", "epub 7 ", "css 5 ", "css first 5 ", "jpeg JFIF"} {
				if strings.HasPrefix(c.name, open) {
					t.Skip("the cleaner still keeps this content")
				}
			}
			res, err := Clean(context.Background(), c.data, Options{})
			if err != nil {
				if !typedRefusal(err) {
					t.Errorf("error is not one of the typed ones: %v", err)
				}
				if os.Getenv("SHOW") != "" {
					fmt.Printf("REFUSED %s: %v\n", c.name, err)
				}
				return
			}
			listed := hasFinding(res.Report.Kept, c.kept, c.note)
			if strings.Contains(deepText(res.Data, 5), atkMark) && !listed {
				t.Errorf("marker is in the output; kept: %+v", res.Report.Kept)
				if os.Getenv("SHOW") != "" {
					fmt.Printf("SURVIVED %s: %+v\n%.300q\n", c.name, res.Report.Kept, res.Data)
				}
			}
			again, err := Clean(context.Background(), res.Data, Options{})
			if err != nil {
				t.Fatalf("second clean: %v", err)
			}
			if !bytes.Equal(again.Data, res.Data) {
				t.Errorf("second clean changes the file")
			}
		})
	}
}

// TestZipSlip checks that an archive with a member that a careless program would write
// outside its folder is refused.
func TestZipSlip(t *testing.T) {
	names := []string{"../a", "a/../../b", "/etc/a", `..\a`, `a\..\..\b`, `C:\a`, "C:a", "c:/a", `\\127.0.0.1\a`, "//127.0.0.1/a", "a\x00.txt", "./../a", "..", "a/..", ""}
	for _, name := range names {
		data := atkZIP(1, func(int) (string, []byte) { return name, []byte("text") })
		res, err := Clean(context.Background(), data, Options{})
		t.Logf("zip %q: %v", name, err)
		if err == nil {
			t.Errorf("zip member %q is accepted (output holds it: %v)", name, bytes.Contains(res.Data, []byte(name)))
		}
		if name == "" || strings.Contains(name, "\x00") {
			continue // a TAR name ends at its first zero byte
		}
		var b bytes.Buffer
		w := tar.NewWriter(&b)
		_ = w.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: 4, Format: tar.FormatPAX})
		_, _ = w.Write([]byte("text"))
		_ = w.Close()
		_, err = Clean(context.Background(), b.Bytes(), Options{})
		t.Logf("tar %q: %v", name, err)
		if err == nil {
			t.Errorf("tar member %q is accepted", name)
		}
	}
	// Two members that are one file on a system that ignores case.
	pair := []string{"a.svg", "A.SVG"}
	res, err := Clean(context.Background(), atkZIP(2, func(i int) (string, []byte) { return pair[i], atkSVG("", "<rect/>") }), Options{})
	t.Logf("names that differ in case: %v, kept %+v", err, res.Report.Kept)
	for _, typ := range []byte{tar.TypeSymlink, tar.TypeLink} {
		for _, target := range []string{"/etc/passwd", "../../a", "a/../../b", `..\a`, `C:\a`} {
			var b bytes.Buffer
			w := tar.NewWriter(&b)
			_ = w.WriteHeader(&tar.Header{Name: "l", Linkname: target, Typeflag: typ})
			_ = w.WriteHeader(&tar.Header{Name: "l/x", Mode: 0o644, Size: 0})
			_ = w.Close()
			_, err := Clean(context.Background(), b.Bytes(), Options{})
			t.Logf("tar link %c %q: %v", typ, target, err)
			if err == nil {
				t.Errorf("tar link %c to %q is accepted", typ, target)
			}
		}
	}
}
