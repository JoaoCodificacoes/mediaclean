package clean

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

// typedSlotsDocument puts the canary in slots that have a type: identifiers,
// a style reference, a language tag, a width type and a position offset.
const typedSlotsDocument = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:body>` +
	`<w:p><w:pPr><w:pStyle w:val="CANARY7731"/></w:pPr>` +
	`<w:bookmarkStart w:id="CANARY7731" w:name="bm1"/><w:r><w:t>TEXT7731</w:t></w:r><w:bookmarkEnd w:id="CANARY7731"/>` +
	`<w:r><w:rPr><w:lang w:val="CANARY7731"/></w:rPr><w:t>lang</w:t></w:r></w:p>` +
	`<w:tbl><w:tblPr><w:tblW w:w="5000" w:type="CANARY7731"/></w:tblPr><w:tblGrid><w:gridCol w:w="5000"/></w:tblGrid>` +
	`<w:tr><w:tc><w:tcPr><w:tcW w:w="5000" w:type="CANARY7731"/></w:tcPr><w:p/></w:tc></w:tr></w:tbl>` +
	`<w:p><w:r><w:drawing><wp:inline><wp:positionH relativeFrom="column"><wp:posOffset>CANARY7731</wp:posOffset></wp:positionH></wp:inline></w:drawing></w:r></w:p>` +
	`</w:body></w:document>`

// typedSlotsFonts puts the canary in the text of a font signature, which has no
// text in its schema.
const typedSlotsFonts = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:fonts xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:font w:name="Arial"><w:sig w:usb0="E0002EFF" w:csb0="CANARY7731">CANARY7731</w:sig></w:font></w:fonts>`

// TestOOXMLTypedSlotsHoldNoCanary plants a canary in typed slots of a document.
// Each value is replaced or dropped, and the package stays consistent.
func TestOOXMLTypedSlotsHoldNoCanary(t *testing.T) {
	p, ov := docxParts()
	p.put("word/document.xml", typedSlotsDocument)
	p.put("word/fontTable.xml", typedSlotsFonts)
	p.put("word/_rels/document.xml.rels", docxDocRels([4]string{"rId20", relBase + "fontTable", "fontTable.xml", ""}))
	ov["word/fontTable.xml"] = ctXMLWord + "fontTable+xml"
	data := p.finish(ov)
	res, out := cleanDOCX(t, data, Options{})
	requireNoCanary(t, out, ooxCanary)
	requirePackageConsistent(t, out)
	if res.Format != FormatDOCX {
		t.Errorf("format = %s, want DOCX", res.Format)
	}
	if _, ok := readPkg(t, out)["word/fontTable.xml"]; !ok {
		t.Error("the font table is referenced and must be kept")
	}
	if !bytes.Contains(readPkg(t, out)["word/document.xml"], []byte("TEXT7731")) {
		t.Error("visible body text is content and must be kept")
	}
}

// TestOOXMLRequiredEnumerationRefuses checks that a required enumeration with a
// value the file cannot keep refuses the file: no default is invented for it.
func TestOOXMLRequiredEnumerationRefuses(t *testing.T) {
	p, ov := docxParts()
	p.put("word/document.xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`+
		`<w:p><w:r><w:fldChar w:fldCharType="CANARY7731"/></w:r></w:p></w:body></w:document>`)
	data := p.finish(ov)
	_, err := Clean(context.Background(), data, Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

// TestOOXMLTypedValuesReplaced calls the value rules with the canary in each
// value type. A value that is kept must be a valid value of its type; a value the
// file cannot keep is replaced or dropped. The canary never reaches the output.
func TestOOXMLTypedValuesReplaced(t *testing.T) {
	p := &ooxPlan{styleMap: map[string]string{ooxCanary: "Style1"}, dgmMap: map[string]string{}}
	decl := map[string]bool{}
	cases := []struct {
		name string
		e    *xmlNode
		a    xmlAttr
	}{
		{"theme name", &xmlNode{space: nsDrawA, local: "theme"}, xmlAttr{local: "name", value: ooxCanary}},
		{"clrScheme name", &xmlNode{space: nsDrawA, local: "clrScheme"}, xmlAttr{local: "name", value: ooxCanary}},
		{"guide formula", &xmlNode{space: nsDrawA, local: "gd"}, xmlAttr{local: "fmla", value: ooxCanary}},
		{"style id", &xmlNode{space: nsW, local: "style"}, xmlAttr{space: nsW, local: "styleId", value: ooxCanary}},
		{"diagram layout name", &xmlNode{space: nsDgm, local: "layoutNode"}, xmlAttr{local: "name", value: ooxCanary}},
		{"VML path", &xmlNode{space: nsVML, local: "shapetype"}, xmlAttr{local: "path", value: ooxCanary}},
		{"bullet character", &xmlNode{space: nsDrawA, local: "buChar"}, xmlAttr{local: "char", value: ooxCanary}},
		{"placeholder type", &xmlNode{space: nsP, local: "ph"}, xmlAttr{local: "type", value: ooxCanary}},
		{"identifier", &xmlNode{space: nsP, local: "cNvPr"}, xmlAttr{local: "id", value: ooxCanary}},
	}
	for _, c := range cases {
		v, keep, why := p.attrValue(c.e, c.a, decl)
		if keep && strings.Contains(v, ooxCanary) {
			t.Errorf("%s: canary kept as %q (%s)", c.name, v, why)
		}
	}
	if ooxGeneratorOK("Application", ooxCanary) {
		t.Error("a generator name with no known product is accepted")
	}
	if ooxVMLPathOK(ooxCanary) {
		t.Error("VML path data with the canary letters is accepted")
	}
	if ooxChartRefOK(ooxCanary) {
		t.Error("a chart reference with no sheet is accepted")
	}
	if got := p.newRelID("", ooxCanary); strings.Contains(got, ooxCanary) {
		t.Errorf("relationship id kept as %q", got)
	}
	if got := p.diagramName(ooxCanary); strings.Contains(got, ooxCanary) {
		t.Errorf("diagram name kept as %q", got)
	}
}

// TestOOXMLChartReferenceReplaced checks that the text of a chart reference which
// names no sheet is replaced by the default reference.
func TestOOXMLChartReferenceReplaced(t *testing.T) {
	p := &ooxPlan{}
	tally := newTally(&job{}, "chart")
	e := &xmlNode{space: nsOOXMLChart, local: "f", kids: []*xmlNode{{kind: xmlText, text: ooxCanary}}}
	p.textSlots(e, tally)
	if strings.Contains(e.kids[0].text, ooxCanary) {
		t.Errorf("chart reference kept as %q", e.kids[0].text)
	}
}

// TestOOXMLGeneratorNameAndVersionChecked plants the canary as the generator name
// and version of the app properties. Only a known generator name and dotted
// version numbers are kept; anything else is removed.
func TestOOXMLGeneratorNameAndVersionChecked(t *testing.T) {
	p, ov := docxParts()
	p.put("docProps/app.xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Properties xmlns="http://schemas.openxmlformats.org/officeDocument/2006/extended-properties"><Application>CANARY7731</Application><AppVersion>CANARY7731</AppVersion></Properties>`)
	_, out := cleanDOCX(t, p.finish(ov), Options{})
	requireNoCanary(t, out, ooxCanary)
	requirePackageConsistent(t, out)
}

// TestOOXMLVMLTypeReferencesFollowTheRename checks that a shape that uses a shape
// type points at the renamed type, and that a reference to an undefined type is
// removed with its attribute.
func TestOOXMLVMLTypeReferencesFollowTheRename(t *testing.T) {
	root, _, err := parseXMLSafe(testJob(), []byte(`<xml xmlns:v="urn:schemas-microsoft-com:vml">`+
		`<v:shapetype id="_x0000_t202"/><v:shape id="s1" type="#_x0000_t202"/>`+
		`<v:shape id="s2" type="#`+ooxCanary+`"/></xml>`), 1000)
	if err != nil {
		t.Fatal(err)
	}
	renameVMLTypes(root)
	var typeID, shapeType string
	var s2HasType bool
	root.walk(func(e *xmlNode) {
		if e.local == "shapetype" {
			typeID, _ = e.attr("", "id")
		}
		if e.local != "shape" {
			return
		}
		switch id, _ := e.attr("", "id"); id {
		case "s1":
			shapeType, _ = e.attr("", "type")
		case "s2":
			_, s2HasType = e.attr("", "type")
		}
	})
	if typeID == "" || typeID == "_x0000_t202" {
		t.Errorf("shape type id = %q, want a new id", typeID)
	}
	if shapeType != "#"+typeID {
		t.Errorf("shape type reference = %q, want #%s", shapeType, typeID)
	}
	if s2HasType {
		t.Error("a reference to an undefined shape type is kept")
	}
}
