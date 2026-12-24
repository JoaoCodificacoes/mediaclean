package clean

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// The link policy keeps http, https, mailto, fragments and paths to members of
// the package. Everything else (local files, UNC, absolute paths, drive
// letters, data URIs, paths that leave the package) is refused.
func TestLinkAllowed(t *testing.T) {
	pkg := map[string]bool{"Pictures/i.jpg": true, "OEBPS/c.xhtml": true}
	cases := []struct {
		v, dir string
		ok     bool
	}{
		{"https://example.org/a", "", true},
		{"http://example.org/", "", true},
		{"mailto:a@example.org", "", true},
		{"#frag", "", true},
		{"", "", true},
		{"Pictures/i.jpg", "", true},
		{"../OEBPS/c.xhtml#x", "OEBPS", true},
		{"i.jpg", "Pictures", true},
		{"file:///home/someone/x.odt", "", false},
		{`\\server\share\x.odt`, "", false},
		{"/etc/passwd", "", false},
		{`C:\Users\x.jpg`, "", false},
		{"../../x.png", "", false},
		{"Pictures/missing.jpg", "", false},
		{"data:image/png;base64,AAAA", "", false},
		{"%2e%2e/x.png", "", false},
		{"ftp://example.org/x", "", false},
	}
	for _, c := range cases {
		_, got := linkAllowed(c.v, c.dir, pkg)
		if got != c.ok {
			t.Errorf("linkAllowed(%q, %q) = %v, want %v", c.v, c.dir, got, c.ok)
		}
	}
}

// CSS @import rules and url() values with disallowed targets are removed, and
// package members stay. The filter is the one the EPUB content uses.
func TestCSSLinkPolicy(t *testing.T) {
	// url(../img/x.png) from OEBPS names the package root, which has no such
	// member, so it is refused; url(img/x.png) names OEBPS/img/x.png and stays.
	pkg := &linkRules{dir: "OEBPS", pkg: map[string]bool{"OEBPS/css/a.css": true, "OEBPS/img/x.png": true}}
	in := `@import "file:///home/u/x.css";
@import "css/a.css";
p { background: url(/home/u/x.png); }
q { background: url(../img/x.png); }
r { background-image: url("file:///srv/y.png"); }
s { background: url(img/x.png); }`
	s := cssFilterForTest(t, in, pkg)
	for _, bad := range []string{"file:///", "/home/u", "/srv/", "../"} {
		if strings.Contains(s, bad) {
			t.Errorf("CSS still holds %q: %s", bad, s)
		}
	}
	if !strings.Contains(s, `@import "css/a.css";`) || !strings.Contains(s, "url(img/x.png)") {
		t.Errorf("allowed references were removed: %s", s)
	}
}

// cssFilterForTest runs the shared sheet filter and fails the test on an error.
func cssFilterForTest(t *testing.T, text string, lr *linkRules) string {
	t.Helper()
	j := newJob(context.Background(), Options{}, FormatEPUB)
	out, err := cssSheetFiltered(j, text, lr)
	if err != nil {
		t.Fatalf("cssSheetFiltered: %v", err)
	}
	return out
}

// Hidden sheets, slides and text cannot be removed by RemoveHiddenContent, so
// the file is refused rather than reported as cleaned. Without the option they
// stay, and the report lists them as kept.
func TestODFHiddenContentRefusedOrKept(t *testing.T) {
	files, order := odfTestFiles(t, "application/vnd.oasis.opendocument.spreadsheet")
	files["content.xml"] = []byte(`<?xml version="1.0"?><office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0" office:version="1.2"><office:body><office:spreadsheet><table:table table:name="Secret" table:display="false"><table:table-row><table:table-cell office:value-type="string"><text:p>hidden</text:p></table:table-cell></table:table-row></table:table></office:spreadsheet></office:body></office:document-content>`)
	data := odfPackage(t, files, order, false)

	_, err := Clean(context.Background(), data, Options{RemoveHiddenContent: true})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("RemoveHiddenContent: err = %v, want ErrUnsupported", err)
	}
	res := mustClean(t, data, Options{})
	found := false
	for _, f := range res.Report.Kept {
		if strings.Contains(f.Location, "hidden sheet kept") {
			found = true
		}
	}
	if !found {
		t.Errorf("hidden sheet not listed as kept: %+v", res.Report.Kept)
	}
}

// An EPUB content document with local links, a local link relation, a CSS
// comment in a style attribute and in a style element, and data-* attributes
// keeps its text and loses those. The manifest identifiers are generated, and
// the spine refers to them.
func TestEPUBLinksStylesAndIDsCleaned(t *testing.T) {
	files, order := epubTestFiles(t)
	chap := string(files["OEBPS/text/chap1.xhtml"])
	const oldBody = `<body><p>Spine text <a href="../text/chap1.xhtml#x">link</a>`
	if !strings.Contains(chap, oldBody) {
		t.Fatal("fixture body changed")
	}
	chap = strings.Replace(chap, oldBody, `<body>`+
		`<p>Spine text <a href="file:///home/`+canary+`-filelink">local</a> `+
		`<a href="../text/chap1.xhtml#x">link</a>`+
		`<link rel="x" href="file:///`+canary+`-linkrel"/>`+
		`<p style="color:red /* `+canary+`-style */" data-x="`+canary+`-data">styled</p>`+
		`<style>/* `+canary+`-stylecss */ p{color:red}</style>`, 1)
	files["OEBPS/text/chap1.xhtml"] = []byte(chap)

	opf := string(files["OEBPS/content.opf"])
	for _, pair := range [][2]string{{`<item id="c1" href`, `<item id="` + canary + `-mid" href`}, {`idref="c1"`, `idref="` + canary + `-mid"`}} {
		if !strings.Contains(opf, pair[0]) {
			t.Fatalf("fixture OPF lacks %q", pair[0])
		}
		opf = strings.Replace(opf, pair[0], pair[1], 1)
	}
	files["OEBPS/content.opf"] = []byte(opf)

	members := unzipAll(t, mustClean(t, epubPackage(t, files, order), Options{}).Data)
	out := string(members["OEBPS/text/chap1.xhtml"])
	for _, bad := range []string{canary + "-filelink", canary + "-linkrel", canary + "-style", canary + "-data", canary + "-stylecss", "file:///"} {
		if strings.Contains(out, bad) {
			t.Errorf("chapter still holds %q", bad)
		}
	}
	if !strings.Contains(out, "Spine text") || !strings.Contains(out, ">local<") || !strings.Contains(out, ">styled<") {
		t.Errorf("text of the chapter was lost: %s", out)
	}
	cleanOPF := string(members["OEBPS/content.opf"])
	if strings.Contains(cleanOPF, canary+"-mid") {
		t.Errorf("manifest identifier was not renamed")
	}
	if !strings.Contains(cleanOPF, `idref="item`) {
		t.Errorf("spine no longer refers to a generated manifest identifier")
	}
}

// An unreferenced picture is removed and reported. A display name of a style is
// kept, and listed as kept, because the cleaner keeps style display names.
func TestODFUnreferencedPictureAndKeptDisplayName(t *testing.T) {
	files, order := odfTestFiles(t, odtMIME)
	files["META-INF/manifest.xml"] = []byte(strings.Replace(odfManifestXML, "</manifest:manifest>",
		`<manifest:file-entry manifest:full-path="Pictures/unused.png" manifest:media-type="image/png"/></manifest:manifest>`, 1))
	files["Pictures/unused.png"] = tinyPNGWithText(t, canary+"-unused")
	order = append(order, "Pictures/unused.png")
	files["styles.xml"] = []byte(strings.Replace(odfStylesXML, `<style:default-style style:family="paragraph"/>`,
		`<style:default-style style:family="paragraph"/><style:style style:name="P9" style:family="paragraph" style:display-name="`+canary+`-disp"/>`, 1))
	res := mustClean(t, odfPackage(t, files, order, false), Options{})
	for name := range unzipAll(t, res.Data) {
		if name == "Pictures/unused.png" {
			t.Errorf("unreferenced picture was kept")
		}
	}
	removed := false
	for _, f := range res.Report.Removed {
		removed = removed || strings.Contains(f.Location, "unreferenced picture")
	}
	if !removed {
		t.Errorf("unreferenced picture not reported as removed")
	}
	kept := false
	for _, f := range res.Report.Kept {
		kept = kept || strings.Contains(f.Location, "style display name kept")
	}
	if !kept {
		t.Errorf("style display name not listed as kept")
	}
}

// The OPF guide and the NCX page map hold links and text too. A local guide
// reference and a local page-map target are removed; the text of a guide title
// is kept, as the title of a guide reference is kept elsewhere.
func TestEPUBGuideAndPageMapLinksCleaned(t *testing.T) {
	files, order := epubTestFiles(t)
	opf := string(files["OEBPS/content.opf"])
	const guideAt = "</package>"
	if !strings.Contains(opf, guideAt) {
		t.Fatal("fixture OPF has no package end")
	}
	opf = strings.Replace(opf, guideAt,
		`<guide><reference type="text" title="Start" href="file:///home/`+canary+`-guide"/>`+
			`<reference type="toc" title="Contents" href="text/chap1.xhtml"/></guide>`+guideAt, 1)
	files["OEBPS/content.opf"] = []byte(opf)

	ncx := string(files["OEBPS/toc.ncx"])
	const navEnd = "</ncx>"
	if !strings.Contains(ncx, navEnd) {
		t.Fatal("fixture NCX has no root end")
	}
	ncx = strings.Replace(ncx, navEnd,
		`<pageMap><pageTarget type="normal" value="1"><navLabel><text>1</text></navLabel>`+
			`<content src="file:///home/`+canary+`-page"/></pageTarget></pageMap>`+navEnd, 1)
	files["OEBPS/toc.ncx"] = []byte(ncx)

	members := unzipAll(t, mustClean(t, epubPackage(t, files, order), Options{}).Data)
	for _, name := range []string{"OEBPS/content.opf", "OEBPS/toc.ncx"} {
		out := string(members[name])
		if strings.Contains(out, canary+"-guide") || strings.Contains(out, canary+"-page") {
			t.Errorf("%s still holds a local link: %s", name, out)
		}
	}
	if !strings.Contains(string(members["OEBPS/content.opf"]), "text/chap1.xhtml") {
		t.Errorf("a relative guide reference was lost")
	}
}

// Comments are removed from a JavaScript member and from an inline script of a
// content document, and the code stays. A caption track would be kept as it is.
func TestEPUBScriptCommentsRemoved(t *testing.T) {
	files, order := epubTestFiles(t)
	files["OEBPS/js/app.js"] = []byte("// " + canary + "-line\nvar a = 1; /* " + canary + "-block */ var s = \"// kept\";\n")
	order = append(order, "OEBPS/js/app.js")
	opf := string(files["OEBPS/content.opf"])
	if !strings.Contains(opf, "</manifest>") {
		t.Fatal("fixture OPF has no manifest end")
	}
	opf = strings.Replace(opf, "</manifest>", `<item id="js" href="js/app.js" media-type="text/javascript"/></manifest>`, 1)
	files["OEBPS/content.opf"] = []byte(opf)
	chap := strings.Replace(string(files["OEBPS/text/chap1.xhtml"]), "</body>",
		"<script>// "+canary+"-inline\nvar b = 2;</script></body>", 1)
	files["OEBPS/text/chap1.xhtml"] = []byte(chap)

	members := unzipAll(t, mustClean(t, epubPackage(t, files, order), Options{}).Data)
	js := string(members["OEBPS/js/app.js"])
	if strings.Contains(js, canary) || !strings.Contains(js, "var a = 1") || !strings.Contains(js, `"// kept"`) {
		t.Errorf("script member: comments not removed or code lost: %q", js)
	}
	out := string(members["OEBPS/text/chap1.xhtml"])
	if strings.Contains(out, canary+"-inline") || !strings.Contains(out, "var b = 2") {
		t.Errorf("inline script: comment not removed or code lost")
	}
}

// The creator initials of an annotation are removed with the author, and an
// element in an ODF namespace that the ODF schema does not define is removed
// and reported, with its text.
func TestODFAnnotationInitialsAndUndefinedElement(t *testing.T) {
	files, order := odfTestFiles(t, odtMIME)
	content := string(files["content.xml"])
	const body = "Visible body text two."
	if !strings.Contains(content, body) {
		t.Fatal("fixture body changed")
	}
	content = strings.Replace(content, body,
		body+"<text:nonexistent-element>"+canary+"-undef</text:nonexistent-element>", 1)
	files["content.xml"] = []byte(content)

	res := mustClean(t, odfPackage(t, files, order, false), Options{})
	out := string(unzipAll(t, res.Data)["content.xml"])
	if strings.Contains(out, "creator-initials") || strings.Contains(out, canary+"-init") {
		t.Errorf("annotation initials were kept")
	}
	if strings.Contains(out, canary+"-undef") || strings.Contains(out, "nonexistent-element") {
		t.Errorf("element not defined by the ODF schema was kept")
	}
	reported := false
	for _, f := range res.Report.Removed {
		reported = reported || strings.Contains(f.Location, "not defined by the ODF schema")
	}
	if !reported {
		t.Errorf("undefined element not reported")
	}
}

// A colon after a fragment or query is not a scheme: the link to a media
// fragment stays. Real schemes stay refused unless http, https or mailto.
func TestLinkAllowedFragmentColon(t *testing.T) {
	pkg := map[string]bool{"OEBPS/p01.xhtml": true, "OEBPS/a/b.xhtml": true}
	cases := []struct {
		v    string
		want bool
	}{
		{"p01.xhtml#xywh=percent:0,0,100,43", true},
		{"p01.xhtml?x=a:b", true},
		{"a/b.xhtml#frag:x", true},
		{"file:///x.xhtml", false},
		{"javascript:alert(1)", false},
		{"data:text/plain,x", false},
		{"C:/x.xhtml", false},
		{"https://example.invalid/a#b:c", true},
		{"mailto:someone@example.invalid", true},
		{"p01.xhtml", true},
	}
	for _, c := range cases {
		if _, ok := linkAllowed(c.v, "OEBPS", pkg); ok != c.want {
			t.Errorf("linkAllowed(%q) = %v, want %v", c.v, ok, c.want)
		}
	}
}

// In an XHTML content document an unknown unqualified attribute is removed, a
// known one and an ARIA attribute stay, a free-text attribute stays, and an
// unknown element is unwrapped so its text stays.
func TestEPUBVocabularyInXHTML(t *testing.T) {
	files, order := epubTestFiles(t)
	chap := string(files["OEBPS/text/chap1.xhtml"])
	const body = `<body><p>Spine text`
	if !strings.Contains(chap, body) {
		t.Fatal("fixture body changed")
	}
	chap = strings.Replace(chap, body,
		`<body><p zzfoo="`+canary+`-attr" id="keep" aria-label="ok" aria-bogus="`+canary+`-aria" title="free">`+
			`<wrapper>Wrapped text</wrapper> Spine text`, 1)
	files["OEBPS/text/chap1.xhtml"] = []byte(chap)
	members := unzipAll(t, mustClean(t, epubPackage(t, files, order), Options{}).Data)
	out := string(members["OEBPS/text/chap1.xhtml"])
	for _, bad := range []string{canary + "-attr", canary + "-aria", "<wrapper"} {
		if strings.Contains(out, bad) {
			t.Errorf("chapter still holds %q", bad)
		}
	}
	// The identifier is renamed to a generated one, so only its presence is checked.
	if strings.Contains(out, `id="keep"`) || !strings.Contains(out, ` id="x`) {
		t.Errorf("identifier not renamed to a generated one: %s", out)
	}
	for _, good := range []string{`aria-label="ok"`, `title="free"`, "Wrapped text", "Spine text"} {
		if !strings.Contains(out, good) {
			t.Errorf("chapter lost %q", good)
		}
	}
}

// An SVG content document in the package keeps its reference to a picture the
// package holds, and loses a reference to an external file.
func TestEPUBSVGKeepsPackagePictures(t *testing.T) {
	files, order := epubTestFiles(t)
	files["OEBPS/img/pic.svg"] = []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="10" height="10"><image xlink:href="pic.png" width="10" height="10"/><image xlink:href="https://example.invalid/x.png" width="1" height="1"/><image xlink:href="gone.png" width="1" height="1"/></svg>`)
	order = append(order, "OEBPS/img/pic.svg")
	opf := string(files["OEBPS/content.opf"])
	opf = strings.Replace(opf, "</manifest>", `<item id="pic-svg" href="img/pic.svg" media-type="image/svg+xml"/></manifest>`, 1)
	files["OEBPS/content.opf"] = []byte(opf)
	members := unzipAll(t, mustClean(t, epubPackage(t, files, order), Options{}).Data)
	out := string(members["OEBPS/img/pic.svg"])
	if !strings.Contains(out, `xlink:href="pic.png"`) {
		t.Errorf("SVG lost its reference to a package picture: %s", out)
	}
	if strings.Contains(out, "example.invalid") {
		t.Errorf("SVG kept an external reference: %s", out)
	}
	if strings.Contains(out, "gone.png") {
		t.Errorf("SVG kept a reference to a member the package does not hold: %s", out)
	}
}

// A title or desc element of an SVG picture is removed and listed as a comment
// (it can carry names and notes), not as an unknown element.
func TestSVGTitleListedAsComment(t *testing.T) {
	svg := []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"><title>zztitle</title><rect width="1" height="1"/></svg>`)
	res := mustClean(t, svg, Options{})
	if strings.Contains(string(res.Data), "zztitle") {
		t.Fatalf("title text kept")
	}
	if !hasFinding(res.Report.Removed, KindComment, "SVG title element") {
		t.Errorf("title removal not listed as a comment: %+v", res.Report.Removed)
	}
}
