package clean

import (
	"bytes"
	"strings"
	"testing"
)

// The slot tests: text planted in a value the schema types must not survive, and
// a hidden name must be replaced everywhere it is used.

// typedSlots are attributes whose schema type or fixed form admits no free text.
// Each one must refuse the canary value and accept a value of its type.
var typedSlots = []struct {
	key, good, bad string
}{
	{nsFO + "|font-size", "11pt", canary},
	{nsFO + "|margin-top", "0.5cm", canary},
	{nsFO + "|color", "#00ff00", canary},
	{nsFO + "|language", "de", canary},
	{nsStyle + "|num-format", "1", canary},
	{nsStyle + "|font-pitch", "variable", canary},
	{nsStyle + "|rotation-angle", "45", canary},
	{nsStyle + "|text-position", "super 58%", canary},
	{nsManifest + "|media-type", "text/xml", canary},
	{nsManifest + "|version", "1.2", canary},
	{nsOffice + "|currency", "EUR", canary},
	{nsSVGCompat + "|viewBox", "0 0 10 10", canary},
	{nsSVGCompat + "|d", "M0 0L10 10Z", canary},
	{nsFO + "|border", "0.5pt solid #000000", canary},
}

// TestODFTypedSlotsRefuseText checks each typed slot through the same lookup the
// cleaner uses.
func TestODFTypedSlotsRefuseText(t *testing.T) {
	for _, c := range typedSlots {
		kinds, enums, ok := odfAttrRule(c.key)
		if !ok {
			t.Errorf("%s: no value type in the schema table or the extra table", c.key)
			continue
		}
		if !odfValueOK(kinds, enums, c.good) {
			t.Errorf("%s: a valid value %q is refused (kinds %q)", c.key, c.good, kinds)
		}
		if odfValueOK(kinds, enums, c.bad) {
			t.Errorf("%s: the canary %q is kept (kinds %q)", c.key, c.bad, kinds)
		}
	}
}

// attrAfter returns the value of the first attribute that starts with prefix
// (for example `style:name="`), or "" when there is none.
func attrAfter(doc, prefix string) string {
	i := strings.Index(doc, prefix)
	if i < 0 {
		return ""
	}
	rest := doc[i+len(prefix):]
	j := strings.IndexByte(rest, '"')
	if j < 0 {
		return ""
	}
	return rest[:j]
}

// TestODFHiddenNamesRenamedConsistently plants a style name in a definition and
// in two references, and checks that all three get the same new name, that the
// canary is gone, and that a second clean changes nothing.
func TestODFHiddenNamesRenamedConsistently(t *testing.T) {
	files, order := odfTestFiles(t, "application/vnd.oasis.opendocument.text")
	// A macro is kept and listed by default, so its member is left out here.
	delete(files, "Basic/script-lc.xml")
	order = removeName(order, "Basic/script-lc.xml")
	files["content.xml"] = []byte(`<?xml version="1.0"?>` +
		`<office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" ` +
		`xmlns:style="urn:oasis:names:tc:opendocument:xmlns:style:1.0" ` +
		`xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0">` +
		`<office:automatic-styles><style:style style:name="` + canary + `-style" style:family="paragraph"/></office:automatic-styles>` +
		`<office:body><office:text>` +
		`<text:p text:style-name="` + canary + `-style">one</text:p>` +
		`<text:p text:style-name="` + canary + `-style">two</text:p>` +
		`</office:text></office:body></office:document-content>`)
	in := odfPackage(t, files, order, false)
	res := mustClean(t, in, Options{})
	assertNoCanary(t, res.Data, "hidden name")

	content := unzipAll(t, res.Data)["content.xml"]
	doc := string(content)
	def := attrAfter(doc, `style:name="`)
	ref1 := attrAfter(doc, `text:style-name="`)
	if def == "" || def != ref1 {
		t.Fatalf("definition %q and reference %q differ in %s", def, ref1, doc)
	}
	if strings.Count(doc, `text:style-name="`+def+`"`) != 2 {
		t.Errorf("both references should use %q: %s", def, doc)
	}

	again := mustClean(t, res.Data, Options{})
	if string(again.Data) != string(res.Data) {
		t.Errorf("second clean changed the package")
	}
}

// removeName returns names without name.
func removeName(names []string, name string) []string {
	var out []string
	for _, n := range names {
		if n != name {
			out = append(out, n)
		}
	}
	return out
}

// A value the schema does not allow for a typed attribute is removed, not kept.
func TestODFInvalidTypedValueRemoved(t *testing.T) {
	files, order := odfTestFiles(t, "application/vnd.oasis.opendocument.text")
	delete(files, "Basic/script-lc.xml")
	order = removeName(order, "Basic/script-lc.xml")
	files["content.xml"] = []byte(`<?xml version="1.0"?>` +
		`<office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" ` +
		`xmlns:style="urn:oasis:names:tc:opendocument:xmlns:style:1.0" ` +
		`xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0">` +
		`<office:automatic-styles><style:style style:name="C1" style:family="table-cell">` +
		`<style:table-cell-properties style:cell-protect="` + canary + `-typed"/></style:style></office:automatic-styles>` +
		`<office:body><office:text><text:p text:style-name="C1">one</text:p></office:text></office:body></office:document-content>`)
	res := mustClean(t, odfPackage(t, files, order, false), Options{})
	if bytes.Contains(unzipAll(t, res.Data)["content.xml"], []byte(canary+"-typed")) {
		t.Fatal("an invalid value of a typed attribute was kept")
	}
}

// A built-in style name is kept as written, and the names that are generated are
// reported as replaced only when some name was changed.
func TestODFBuiltinStyleNameKept(t *testing.T) {
	files, order := odfTestFiles(t, "application/vnd.oasis.opendocument.text")
	delete(files, "Basic/script-lc.xml")
	order = removeName(order, "Basic/script-lc.xml")
	files["content.xml"] = []byte(`<?xml version="1.0"?>` +
		`<office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" ` +
		`xmlns:style="urn:oasis:names:tc:opendocument:xmlns:style:1.0" ` +
		`xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0">` +
		`<office:automatic-styles><style:style style:name="Standard" style:family="paragraph"/></office:automatic-styles>` +
		`<office:body><office:text><text:p text:style-name="Standard">one</text:p></office:text></office:body></office:document-content>`)
	res := mustClean(t, odfPackage(t, files, order, false), Options{})
	doc := string(unzipAll(t, res.Data)["content.xml"])
	if !strings.Contains(doc, `style:name="Standard"`) || !strings.Contains(doc, `text:style-name="Standard"`) {
		t.Fatalf("a built-in style name was renamed: %s", doc)
	}
}

// The text of a typed element is removed when it does not match its type: a
// language tag is a language, not free text.
func TestODFInvalidTypedElementTextRemoved(t *testing.T) {
	files, order := odfTestFiles(t, "application/vnd.oasis.opendocument.text")
	meta := string(files["meta.xml"])
	if !strings.Contains(meta, "</office:meta>") {
		t.Fatal("fixture meta.xml has no office:meta element")
	}
	files["meta.xml"] = []byte(strings.Replace(meta, "</office:meta>", "<dc:language>"+canary+"-typed</dc:language></office:meta>", 1))
	res := mustClean(t, odfPackage(t, files, order, false), Options{})
	if bytes.Contains(unzipAll(t, res.Data)["meta.xml"], []byte(canary+"-typed")) {
		t.Fatal("a language element with a value that is not a language was kept")
	}
}

// A renamed style is listed in the report as a name that was replaced.
func TestODFRenamedNamesReported(t *testing.T) {
	files, order := odfTestFiles(t, "application/vnd.oasis.opendocument.text")
	delete(files, "Basic/script-lc.xml")
	order = removeName(order, "Basic/script-lc.xml")
	files["content.xml"] = []byte(`<?xml version="1.0"?>` +
		`<office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" ` +
		`xmlns:style="urn:oasis:names:tc:opendocument:xmlns:style:1.0" ` +
		`xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0">` +
		`<office:automatic-styles><style:style style:name="` + canary + `-hidden" style:family="paragraph"/></office:automatic-styles>` +
		`<office:body><office:text><text:p text:style-name="` + canary + `-hidden">one</text:p></office:text></office:body></office:document-content>`)
	res := mustClean(t, odfPackage(t, files, order, false), Options{})
	for _, f := range res.Report.Removed {
		if strings.Contains(f.Location, "style, table, bookmark and field names replaced") {
			return
		}
	}
	t.Fatalf("the rename of a hidden style name is not in the report: %+v", res.Report.Removed)
}
