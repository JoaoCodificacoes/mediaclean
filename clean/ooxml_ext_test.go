package clean

import (
	"errors"
	"strings"
	"testing"
)

const extMC = `xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006"`
const extX14 = `xmlns:x14="http://schemas.microsoft.com/office/spreadsheetml/2009/9/main"`

// sheetWith puts the given worksheet body into a copy of the workbook fixture.
func sheetWith(body string) (*ooxPkg, map[string]string) {
	p, ov := xlsxParts()
	p.put("xl/worksheets/sheet1.xml", xmlDecl+`<worksheet `+ooxSNS+` `+ooxRelNS+`>`+body+`</worksheet>`)
	return p, ov
}

// An unknown element inside an extension that the table does not keep drops
// the extension; the file is not refused.
func TestOOXMLExtensionWithUnknownUriIsDropped(t *testing.T) {
	p, ov := sheetWith(`<sheetData/><extLst><ext uri="{00000000-0000-0000-0000-00000000ZZZZ}" ` + extX14 + `><x14:zzzplant>` + ooxCanary + `</x14:zzzplant></ext></extLst>`)
	res := mustClean(t, p.finish(ov), Options{})
	requireNoCanary(t, res.Data, ooxCanary)
	requirePackageConsistent(t, res.Data)
}

// An unknown element in an extension namespace is dropped, and the rest of the
// extension stays.
func TestOOXMLUnknownElementInExtensionNamespaceDropped(t *testing.T) {
	p, ov := sheetWith(`<sheetData/><extLst><ext uri="{00000000-0000-0000-0000-00000000ZZZZ}" ` + extX14 + `><x14:zzzplant>` + ooxCanary + `</x14:zzzplant></ext></extLst>`)
	res := mustClean(t, p.finish(ov), Options{})
	requireNoCanary(t, res.Data, ooxCanary)
}

// An unknown element in the main body still refuses the file.
func TestOOXMLUnknownMainBodyElementRefused(t *testing.T) {
	p, ov := sheetWith(`<sheetData><row r="1"><zzzplant>` + ooxCanary + `</zzzplant></row></sheetData>`)
	_, err := Clean(t.Context(), p.finish(ov), Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
	if !strings.Contains(err.Error(), "zzzplant") {
		t.Errorf("error does not name the element: %v", err)
	}
}

// A Choice with unknown markup is replaced by the Fallback.
func TestOOXMLAlternateContentFallbackUsed(t *testing.T) {
	body := `<sheetData/><mc:AlternateContent ` + extMC + `><mc:Choice Requires="x14" ` + extX14 + `><x14:zzzplant>` + ooxCanary + `</x14:zzzplant></mc:Choice><mc:Fallback><sheetFormatPr defaultRowHeight="15"/></mc:Fallback></mc:AlternateContent>`
	p, ov := sheetWith(body)
	res := mustClean(t, p.finish(ov), Options{})
	requireNoCanary(t, res.Data, ooxCanary)
	m := readPkg(t, res.Data)
	if !strings.Contains(string(m["xl/worksheets/sheet1.xml"]), "sheetFormatPr") {
		t.Error("fallback content was not kept")
	}
}

// The extended-properties relationship written without the hyphen is a known
// type, not a refusal.
func TestRelSuffixExtendedPropertiesSpellings(t *testing.T) {
	for _, typ := range []string{
		"http://schemas.openxmlformats.org/officeDocument/2006/relationships/extended-properties",
		"http://schemas.openxmlformats.org/officeDocument/2006/relationships/extendedProperties",
	} {
		if got := relSuffix(typ); got != "extended-properties" {
			t.Errorf("relSuffix(%q) = %q", typ, got)
		}
	}
}

// A content control bound to a document property is refused: removing the
// property would change the text that renders.
func TestOOXMLDocPropBindingRefused(t *testing.T) {
	root := &xmlNode{kind: xmlElem, space: nsW, local: "document"}
	bind := &xmlNode{kind: xmlElem, space: nsW, local: "dataBinding", attrs: []xmlAttr{
		{space: nsW, local: "prefixMappings", value: "xmlns:ns0='http://schemas.openxmlformats.org/officeDocument/2006/extended-properties'"},
		{space: nsW, local: "xpath", value: "/ns0:Properties[1]/ns0:Company[1]"},
	}}
	root.kids = []*xmlNode{bind}
	err := ooxRefuseDocPropBinding(root)
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

// An xr:uid attribute (a random revision identifier) is dropped.
func TestOOXMLRevisionUIDAttributeDropped(t *testing.T) {
	const xr = `xmlns:xr="http://schemas.microsoft.com/office/spreadsheetml/2014/revision"`
	p, ov := sheetWith(`<sheetData/>`)
	p.put("xl/worksheets/sheet1.xml", xmlDecl+`<worksheet `+ooxSNS+` `+ooxRelNS+` `+xr+` xr:uid="{6F1B0C2E-1A2B-4C3D-9E8F-0A1B2C3D4E5F}"><sheetData/></worksheet>`)
	res := mustClean(t, p.finish(ov), Options{})
	m := readPkg(t, res.Data)
	if strings.Contains(string(m["xl/worksheets/sheet1.xml"]), "6F1B0C2E") {
		t.Error("xr:uid value kept")
	}
}

// Fields that load their target when the document opens are removed when the
// target is local, network or web. A hyperlink to a web address is kept: it
// only loads when clicked.
func TestOOXMLLoadingFieldsRemoved(t *testing.T) {
	cases := map[string]bool{
		` INCLUDEPICTURE "https://example.org/pixel.gif" `: true,
		` INCLUDETEXT "\\\\server\\share\\x.docx" `:        true,
		` DDEAUTO cmd "/c calc" `:                          true,
		` LINK Excel.Sheet.12 "C:\\x.xlsx" `:               true,
		` HYPERLINK "https://example.org/" `:               false,
	}
	for instr, removed := range cases {
		repl, _ := judgeInstruction(instr)
		if removed && repl != " " {
			t.Errorf("%q kept (replacement %q)", instr, repl)
		}
		if !removed && repl != "" {
			t.Errorf("%q changed to %q", instr, repl)
		}
	}
}

// Active content that the cleaner does not clean is refused, not kept silently:
// a custom UI with callbacks, an ActiveX control, VBA control data and an Excel
// 4.0 macro sheet.
func TestOOXMLActiveContentRefused(t *testing.T) {
	cases := map[string]string{
		"custom UI":   "http://schemas.microsoft.com/office/2007/relationships/ui/extensibility",
		"ActiveX":     "http://schemas.openxmlformats.org/officeDocument/2006/relationships/control",
		"VBA data":    "http://schemas.microsoft.com/office/2006/relationships/vbaData",
		"macro sheet": "http://schemas.microsoft.com/office/2006/relationships/xlMacrosheet",
	}
	for name, typ := range cases {
		p, ov := docxParts()
		p.put("word/_rels/document.xml.rels", docxDocRels(
			[4]string{"rId77", typ, "extra/part.xml", ""},
		))
		p.put("word/extra/part.xml", xmlDecl+`<x/>`)
		_, err := Clean(t.Context(), p.finish(ov), Options{})
		if !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: err = %v, want ErrUnsupported", name, err)
		}
	}
}

// A legacy drawing reference with a relationship id that is not rIdN keeps its
// r:id, so the hidden comment stays hidden.
func TestOOXMLRelationshipIDNameKept(t *testing.T) {
	for _, v := range []string{"anysvml", "comments", "rId1", "R_x-1.2"} {
		if ok, _ := ooxAttrAllowed(&xmlNode{local: "legacyDrawing"}, xmlAttr{space: nsRel, local: "id", value: v}, nil); !ok {
			t.Errorf("r:id %q dropped", v)
		}
	}
}

// The SmartArt link from a diagram's data model to its drawing cache is kept:
// without it the diagram is laid out again and its text wraps differently.
func TestSmartArtDataModelLinkKept(t *testing.T) {
	const uri = "http://schemas.microsoft.com/office/drawing/2008/diagram"
	if !ooxExt().keep[uri] {
		t.Error("SmartArt link extension is not kept")
	}
	if !ooxExtNameKept(uri, "dataModelExt") {
		t.Error("dataModelExt is not kept")
	}
}
