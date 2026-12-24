package clean

import (
	"bytes"
	"testing"
)

// lostValuesDocument holds the cases of the loss rules: a namespace declared
// with a planted address (unused, and named by mc:Choice), a latent style with
// a name the cleaner does not keep, and a form field format that is kept.
const lostValuesDocument = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" ` +
	`xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" ` +
	`xmlns:q="http://x/CANARY7731" mc:Ignorable="q"><w:body>` +
	`<mc:AlternateContent><mc:Choice Requires="q"><w:p><w:r><w:t>CANARY7731</w:t></w:r></w:p></mc:Choice>` +
	`<mc:Fallback><w:p><w:r><w:t>kept</w:t></w:r></w:p></mc:Fallback></mc:AlternateContent>` +
	`<w:p><w:r><w:fldChar w:fldCharType="begin"><w:ffData><w:textInput><w:format w:val="First capital"/>` +
	`</w:textInput></w:ffData></w:fldChar></w:r></w:p></w:body></w:document>`

// TestOOXMLUnknownNamespaceLeavesNoTrace checks that a namespace the cleaner does
// not know leaves no declaration, no mc:Ignorable prefix and no mc:Choice in the
// output, and that the Fallback of the choice stays.
func TestOOXMLUnknownNamespaceLeavesNoTrace(t *testing.T) {
	p, ov := docxParts()
	p.put("word/document.xml", lostValuesDocument)
	// A footnotes part whose mc:Ignorable names an unknown prefix (v2 is a name in
	// the token list, so only the declaration decides).
	p.put("word/footnotes.xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:footnotes xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" `+
		`xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" `+
		`xmlns:v2="http://x/CANARY7731" mc:Ignorable="v2"><w:footnote w:id="1"><w:p/></w:footnote></w:footnotes>`)
	p.put("word/_rels/document.xml.rels", docxDocRels([4]string{"rId21", relBase + "footnotes", "footnotes.xml", ""}))
	ov["word/footnotes.xml"] = ctXMLWord + "footnotes+xml"
	data := p.finish(ov)
	_, out := cleanDOCX(t, data, Options{})
	requireNoCanary(t, out, ooxCanary)
	requirePackageConsistent(t, out)
	if fn := readPkg(t, out)["word/footnotes.xml"]; bytes.Contains(fn, []byte("mc:Ignorable")) {
		t.Error("the footnotes part still names an unknown prefix in mc:Ignorable")
	}
	doc := readPkg(t, out)["word/document.xml"]
	for _, bad := range []string{"xmlns:q=", "mc:Ignorable", "mc:Choice", "Requires"} {
		if bytes.Contains(doc, []byte(bad)) {
			t.Errorf("output still has %q", bad)
		}
	}
	if !bytes.Contains(doc, []byte("kept")) {
		t.Error("the Fallback of the choice must stay")
	}
	if !bytes.Contains(doc, []byte(`w:val="First capital"`)) {
		t.Error("a form field format from the list must stay")
	}
}

// TestOOXMLNameKindsRefuseCapitals checks the name kinds that keep a value by its
// form: a planted word in capitals is refused by each, and a name of the form the
// standard uses is kept.
func TestOOXMLNameKindsRefuseCapitals(t *testing.T) {
	const planted = "CANARY7731"
	if ooxLayoutNameOK(planted) || !ooxLayoutNameOK("node1") || !ooxLayoutNameOK("country-region") {
		t.Error("SmartArt and smart tag names: capitals refused, lowercase names kept")
	}
	if ooxFieldTypeOK(planted) || !ooxFieldTypeOK("datetimeFigureOut") || !ooxFieldTypeOK("slidenum") {
		t.Error("field types: capitals refused, datetime forms kept")
	}
	if ooxAnimNameOK(planted) || !ooxAnimNameOK("style.visibility") {
		t.Error("animated property names: capitals at the start refused")
	}
	if ooxCharsetOK(planted) || !ooxCharsetOK("windows-1252") {
		t.Error("character sets: capitals refused, windows-1252 kept")
	}
}
