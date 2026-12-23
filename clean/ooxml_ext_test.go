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
