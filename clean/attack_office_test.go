package clean

import (
	"encoding/base64"
	"fmt"
	"maps"
	"strings"
)

func atkBase64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

// atkDOCX is the Word fixture with one part replaced or added.
func atkDOCX(name, body string) []byte {
	p, ov := docxParts()
	p.put(name, body)
	return p.finish(ov)
}

const atkDocHead = xmlDecl + `<w:document ` + ooxWNS + ` ` + ooxRelNS + `><w:body>`

func docxParagraphs(n int) []byte {
	return atkDOCX("word/document.xml", atkDocHead+strings.Repeat("<w:p/>", n)+"</w:body></w:document>")
}

func docxBookmarks(n int) []byte {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, `<w:p><w:bookmarkStart w:id="%d" w:name="b%d"/><w:bookmarkEnd w:id="%d"/><w:r><w:instrText> REF b%d \h </w:instrText></w:r></w:p>`, i, i, i, n-i)
	}
	return atkDOCX("word/document.xml", atkDocHead+b.String()+"</w:body></w:document>")
}

func docxFields(n int) []byte {
	return atkDOCX("word/document.xml", atkDocHead+"<w:p>"+strings.Repeat(`<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> DDE x </w:instrText></w:r>`, n)+"</w:p></w:body></w:document>")
}

func docxLaughs(n int) []byte {
	return atkDOCX("word/document.xml", xmlDecl+xmlLaughs(n)+`<w:document `+ooxWNS+`><w:body><w:p><w:r><w:t>&a9;</w:t></w:r></w:p></w:body></w:document>`)
}

func docxRelations(n int) []byte {
	extra := make([][4]string, n)
	for i := range extra {
		extra[i] = [4]string{fmt.Sprintf("x%d", i), relBase + "hyperlink", "http://127.0.0.1:9/", "External"}
	}
	return atkDOCX("word/_rels/document.xml.rels", docxDocRels(extra...))
}

// docxParts: n parts, each with a relationship to the next one.
func docxPartChain(n int) []byte {
	p, ov := docxParts()
	for i := range n {
		p.put(fmt.Sprintf("word/h%d.xml", i), xmlDecl+`<w:hdr `+ooxWNS+`/>`)
		ov[fmt.Sprintf("word/h%d.xml", i)] = ctXMLWord + "header+xml"
		if i == n-1 {
			break
		}
		p.put(fmt.Sprintf("word/_rels/h%d.xml.rels", i), rels([4]string{"r", relBase + "header", fmt.Sprintf("h%d.xml", i+1), ""}))
	}
	p.put("word/_rels/document.xml.rels", docxDocRels([4]string{"rh", relBase + "header", "h0.xml", ""}))
	return p.finish(ov)
}

func docxBombPart(n int) []byte {
	return atkDOCX("word/document.xml", atkDocHead+strings.Repeat(" ", n<<20)+"</w:body></w:document>")
}

func xlsxAtk(sheet string) []byte {
	p, ov := xlsxParts()
	p.put("xl/worksheets/sheet1.xml", xmlDecl+`<worksheet `+ooxSNS+`>`+sheet+`</worksheet>`)
	return p.finish(ov)
}

// xlsxHugeRange: a sheet that declares every cell there is.
func xlsxHugeRange(int) []byte {
	return xlsxAtk(`<dimension ref="A1:XFD1048576"/><cols><col min="1" max="16384" width="9"/></cols><sheetData><row r="1048576"><c r="XFD1048576"><v>1</v></c></row></sheetData><mergeCells count="1"><mergeCell ref="A1:XFD1048576"/></mergeCells>`)
}

// xlsxSharedStrings: a table of shared strings that is n MiB of text and declares more
// strings than there can be.
func xlsxSharedStrings(n int) []byte {
	p, ov := xlsxParts()
	p.put("xl/sharedStrings.xml", xmlDecl+`<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" count="4294967295" uniqueCount="4294967295"><si><t>`+strings.Repeat("a", n<<20)+`</t></si></sst>`)
	return p.finish(ov)
}

func xlsxManyCells(n int) []byte {
	return xlsxAtk(`<sheetData><row r="1">` + strings.Repeat(`<c r="A1"><v>1</v></c>`, n) + `</row></sheetData>`)
}

func xlsxFormulas(n int) []byte {
	return xlsxAtk(`<sheetData><row r="1">` + strings.Repeat(`<c r="A1"><f>`+strings.Repeat("(A1&amp;", 1000)+`</f></c>`, n) + `</row></sheetData>`)
}

func odfAtk(content string) []byte {
	files, order := odfTestFiles(noTB{}, "application/vnd.oasis.opendocument.text")
	files = maps.Clone(files)
	files["content.xml"] = []byte(content)
	return odfPackage(noTB{}, files, order, false)
}

func odfParagraphs(n int) []byte {
	return odfAtk(strings.Replace(odfContentXML, "<office:body><office:text>", "<office:body><office:text>"+strings.Repeat("<text:p/>", n), 1))
}

func docxPrefixes(n int) []byte {
	return atkDOCX("word/document.xml", xmlDecl+strings.Replace(xmlPrefixes("w:document "+ooxWNS, "", 0), ">", "><w:body>", 1)+strings.Repeat(`<w:p w:rsidR="1"/>`, n)+"</w:body></w:document>")
}

func odfPrefixes(n int) []byte {
	return odfAtk(strings.Replace(strings.Replace(odfContentXML, "<office:document-content", xmlPrefixes("office:document-content", " ", 0)[:len(xmlPrefixes("office:document-content", " ", 0))-1], 1),
		"<office:body><office:text>", "<office:body><office:text>"+strings.Repeat("<text:p/>", n), 1))
}

// docxAttributes: one element with n attributes, all empty.
func docxAttributes(n int) []byte {
	return atkDOCX("word/document.xml", atkDocHead+"<w:p"+strings.Repeat(" a=''", n)+"/></w:body></w:document>")
}

// odfManyParts: n embedded objects of 90000 nodes each.
func odfManyParts(n int) []byte {
	files, order := odfTestFiles(noTB{}, "application/vnd.oasis.opendocument.text")
	files, order = maps.Clone(files), append([]string(nil), order...)
	body := strings.Replace(odfContentXML, "<office:body><office:text>", "<office:body><office:text>"+strings.Repeat("<text:p/>", 45000), 1)
	var man strings.Builder
	for i := range n {
		name := fmt.Sprintf("Object %d/content.xml", 100+i)
		files[name] = []byte(body)
		order = append(order, name)
		fmt.Fprintf(&man, `<manifest:file-entry manifest:full-path="%s" manifest:media-type="text/xml"/>`, name)
	}
	files["META-INF/manifest.xml"] = []byte(strings.Replace(string(files["META-INF/manifest.xml"]), "</manifest:manifest>", man.String()+"</manifest:manifest>", 1))
	return odfPackage(noTB{}, files, order, false)
}

// odfRepeats: cells and rows with repeat counts near 2^31.
func odfRepeats(int) []byte {
	return odfAtk(strings.Replace(odfContentXML, "<office:body><office:text>",
		`<office:body><office:text><table:table xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0"><table:table-row table:number-rows-repeated="2147483647"><table:table-cell table:number-columns-repeated="2147483647"/></table:table-row></table:table>`, 1))
}

func odfStyles(n int) []byte {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, `<text:p text:style-name="S%d"><text:bookmark text:name="b%d"/><text:bookmark-ref text:ref-name="b%d"/></text:p>`, i, i, n-i)
	}
	return odfAtk(strings.Replace(odfContentXML, "<office:body><office:text>", "<office:body><office:text>"+b.String(), 1))
}

func epubAtk(name, body string) []byte {
	files, order := epubTestFiles(noTB{})
	files = maps.Clone(files)
	files[name] = []byte(body)
	return epubPackage(noTB{}, files, order)
}

func epubIDs(n int) []byte {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, `<p id="i%d" class="c%d"><a href="#i%d">x</a></p>`, i, i, n-i)
	}
	return epubAtk("OEBPS/text/chap1.xhtml", `<html xmlns="http://www.w3.org/1999/xhtml"><head><title>t</title></head><body>`+b.String()+`</body></html>`)
}

func epubCSSAtk(n int) []byte {
	return epubAtk("OEBPS/style/style.css", strings.Repeat("@import 'http://127.0.0.1:9/';a{b:url(x)}/*", n))
}

func officeAttacks() []attack {
	return []attack{
		{name: "docx-paragraphs", n: 80000, build: docxParagraphs},
		{name: "docx-nodes", n: 4900000, build: docxParagraphs},
		{name: "docx-attributes", n: 12000000, build: docxAttributes},
		{name: "docx-prefixes", n: 200000, build: docxPrefixes},
		{name: "odf-prefixes", n: 40000, build: odfPrefixes},
		{name: "odf-many-parts", n: 60, build: odfManyParts},
		{name: "docx-bookmarks", n: 15000, build: docxBookmarks},
		{name: "docx-fields", n: 20000, build: docxFields},
		{name: "docx-laughs", n: 9, build: docxLaughs},
		{name: "docx-relations", n: 40000, build: docxRelations},
		{name: "docx-part-chain", n: 5000, build: docxPartChain},
		{name: "docx-part-bomb", n: 100, build: docxBombPart, refuse: ErrLimit},
		{name: "xlsx-huge-range", build: xlsxHugeRange},
		{name: "xlsx-shared-strings", n: 60, build: xlsxSharedStrings},
		{name: "xlsx-many-cells", n: 40000, build: xlsxManyCells},
		{name: "xlsx-formulas", n: 2000, build: xlsxFormulas},
		{name: "odf-paragraphs", n: 45000, build: odfParagraphs},
		{name: "odf-repeats", build: odfRepeats},
		{name: "odf-references", n: 12000, build: odfStyles},
		{name: "epub-ids", n: 15000, build: epubIDs},
		{name: "epub-css", n: 20000, build: epubCSSAtk},
	}
}
