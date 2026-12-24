package clean

import (
	"strings"
	"testing"
)

// activeODF is body markup that loads or contacts a server when the document
// opens, or that runs at open. Each element names a remote target or a DDE source.
const activeODF = `<text:p xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0" xmlns:xlink="http://www.w3.org/1999/xlink" xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0" xmlns:draw="urn:oasis:names:tc:opendocument:xmlns:drawing:1.0" xmlns:form="urn:oasis:names:tc:opendocument:xmlns:form:1.0" xmlns:script="urn:oasis:names:tc:opendocument:xmlns:script:1.0">` +
	`<text:section-source xlink:href="http://example.invalid/sec.odt"/>` +
	`<table:table-source xlink:href="http://example.invalid/sheet.ods" table:table-name="a"/>` +
	`<office:dde-source office:dde-application="x" office:dde-topic="y"/>` +
	`<draw:frame><draw:object-ole xlink:href="http://example.invalid/ole.bin"/></draw:frame>` +
	`<draw:frame><draw:plugin xlink:href="http://example.invalid/plug.mp4"/></draw:frame>` +
	`<draw:frame><draw:image xlink:href="http://example.invalid/remote.png"/></draw:frame>` +
	`<form:form xlink:href="http://example.invalid/submit"/>` +
	`<office:event-listeners><script:event-listener script:event-name="dom:load" script:language="ooo:script" xlink:href="Scripts/missing.xml#f"/></office:event-listeners>` +
	`<text:a xlink:href="http://example.invalid/link">visible link</text:a>` +
	`</text:p>`

func TestODFActiveContentRemoved(t *testing.T) {
	files, order := odfTestFiles(t, odtMIME)
	files["content.xml"] = []byte(strings.Replace(string(files["content.xml"]),
		"Visible body text two.", "Visible body text two."+activeODF, 1))
	res := mustClean(t, odfPackage(t, files, order, false), Options{})
	out := string(unzipAll(t, res.Data)["content.xml"])
	for _, bad := range []string{"sec.odt", "sheet.ods", "dde-source", "ole.bin", "plug.mp4", "remote.png", "dom:load", "Scripts/missing.xml"} {
		if strings.Contains(out, bad) {
			t.Errorf("active content %q kept", bad)
		}
	}
	if strings.Contains(out, "/submit") {
		t.Errorf("form submit target kept")
	}
	if !strings.Contains(out, "<form:form") {
		t.Errorf("form control removed with its submit target; it should stay")
	}
	if !strings.Contains(out, "http://example.invalid/link") {
		t.Errorf("hyperlink, which the reader must click, was removed")
	}
}

func TestODFMacrosKeptAndListedByDefault(t *testing.T) {
	files, order := odfTestFiles(t, odtMIME)
	res := mustClean(t, odfPackage(t, files, order, false), Options{})
	if !hasFinding(res.Report.Kept, KindScript, "macro kept") {
		t.Errorf("macros are not listed as kept scripts: %+v", res.Report.Kept)
	}
	res = mustClean(t, odfPackage(t, files, order, false), Options{RemoveHiddenContent: true})
	if hasFinding(res.Report.Kept, KindScript, "") {
		t.Errorf("macros kept under RemoveHiddenContent")
	}
}

// hasFinding reports whether a finding of kind k with a location containing
// text is in list. An empty text matches any location.
func hasFinding(list []Finding, k Kind, text string) bool {
	for _, f := range list {
		if f.Kind == k && (text == "" || strings.Contains(f.Location, text)) {
			return true
		}
	}
	return false
}

// epubActiveBody is XHTML that contacts a server or runs when the page opens.
const epubActiveBody = `<body><p onclick="x()" id="p1">Spine text` +
	`<a href="http://example.invalid/a">link</a>` +
	`<img src="http://example.invalid/i.png" alt="i"/>` +
	`<iframe src="http://example.invalid/f"/>` +
	`<object data="http://example.invalid/o"/>` +
	`<form action="http://example.invalid/submit"><input name="q"/></form>` +
	`<script src="http://example.invalid/s.js"/>` +
	`<meta http-equiv="refresh" content="0;url=http://example.invalid/r"/>` +
	`<video poster="http://example.invalid/v.jpg"/>` +
	`</p><script>var n = 1; // runs on open</script><p>`

func epubActiveFixture(t *testing.T) (map[string][]byte, []string) {
	files, order := epubTestFiles(t)
	chap := string(files["OEBPS/text/chap1.xhtml"])
	const body = `<body><p>Spine text`
	if !strings.Contains(chap, body) {
		t.Fatal("fixture body changed")
	}
	files["OEBPS/text/chap1.xhtml"] = []byte(strings.Replace(chap, body, epubActiveBody, 1))
	return files, order
}

func TestEPUBActiveContentRemoved(t *testing.T) {
	files, order := epubActiveFixture(t)
	res := mustClean(t, epubPackage(t, files, order), Options{})
	out := string(unzipAll(t, res.Data)["OEBPS/text/chap1.xhtml"])
	for _, bad := range []string{"i.png", "/f\"", "/o\"", "s.js", "/r\"", "v.jpg", "onclick", "/submit", "http-equiv", "<iframe", "<object", "<video"} {
		if strings.Contains(out, bad) {
			t.Errorf("active content %q kept", bad)
		}
	}
	if !strings.Contains(out, `<input name="q"/>`) {
		t.Errorf("form control removed with its submit target; it should stay")
	}
	if !strings.Contains(out, "var n = 1") {
		t.Errorf("inline script text removed without RemoveHiddenContent")
	}
	if !hasFinding(res.Report.Kept, KindScript, "inline script kept") {
		t.Errorf("inline script not listed as kept")
	}
	if !strings.Contains(out, "http://example.invalid/a") {
		t.Errorf("hyperlink, which the reader must click, was removed")
	}
}

func TestEPUBInlineScriptRemovedWithRemoveHiddenContent(t *testing.T) {
	files, order := epubActiveFixture(t)
	res := mustClean(t, epubPackage(t, files, order), Options{RemoveHiddenContent: true})
	out := string(unzipAll(t, res.Data)["OEBPS/text/chap1.xhtml"])
	if strings.Contains(out, "var n = 1") || strings.Contains(out, "<script") {
		t.Errorf("inline script kept under RemoveHiddenContent")
	}
	if !hasFinding(res.Report.Removed, KindScript, "inline script") {
		t.Errorf("inline script removal not listed")
	}
}
