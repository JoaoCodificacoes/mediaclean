package clean

import (
	"strings"
	"testing"
)

// The EPUB slot tests: text planted in a typed attribute must not survive, and an
// identifier renamed in one place must still be reached from its link.

// TestEPUBTypedAttributesRefuseText plants the canary in typed attributes of a
// content document, and checks that each one is removed while the text around it
// stays.
func TestEPUBTypedAttributesRefuseText(t *testing.T) {
	files, order := epubTestFiles(t)
	chap := string(files["OEBPS/text/chap1.xhtml"])
	const body = `<body><p>Spine text`
	if !strings.Contains(chap, body) {
		t.Fatal("fixture body changed")
	}
	planted := `<body lang="` + canary + `" dir="` + canary + `" hidden="` + canary + `">` +
		`<p colspan="` + canary + `" n="` + canary + `"><a rel="` + canary + `" type="` + canary + `">Spine text</a>`
	chap = strings.Replace(chap, body, planted, 1)
	files["OEBPS/text/chap1.xhtml"] = []byte(chap)
	out := string(unzipAll(t, mustClean(t, epubPackage(t, files, order), Options{}).Data)["OEBPS/text/chap1.xhtml"])
	if strings.Contains(out, canary) {
		t.Errorf("a typed attribute kept the canary: %s", out)
	}
	for _, good := range []string{"Spine text", "<a"} {
		if !strings.Contains(out, good) {
			t.Errorf("chapter lost %q", good)
		}
	}
}

// TestEPUBIdentifierRenamedWithItsLink checks that an identifier in a content
// document is renamed, and that a fragment link to it follows the rename.
func TestEPUBIdentifierRenamedWithItsLink(t *testing.T) {
	files, order := epubTestFiles(t)
	chap := string(files["OEBPS/text/chap1.xhtml"])
	const body = `<body><p>Spine text`
	if !strings.Contains(chap, body) {
		t.Fatal("fixture body changed")
	}
	chap = strings.Replace(chap, body, `<body><p id="`+canary+`-anchor">Spine text`+
		` <a href="#`+canary+`-anchor">self</a>`, 1)
	files["OEBPS/text/chap1.xhtml"] = []byte(chap)
	out := string(unzipAll(t, mustClean(t, epubPackage(t, files, order), Options{}).Data)["OEBPS/text/chap1.xhtml"])
	if strings.Contains(out, canary) {
		t.Fatalf("identifier kept the canary: %s", out)
	}
	const linkStart = `href="#`
	i := strings.Index(out, linkStart)
	if i < 0 {
		t.Fatalf("link to the identifier removed: %s", out)
	}
	frag := out[i+len(linkStart):]
	frag = frag[:strings.IndexByte(frag, '"')]
	if !strings.Contains(out, `id="`+frag+`"`) {
		t.Errorf("link to %q does not reach an identifier: %s", frag, out)
	}
}
