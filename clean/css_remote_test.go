package clean

import (
	"context"
	"strings"
	"testing"
)

// remoteCSSAttacks are sheet forms that load a remote address when the book
// opens. Each one must leave nothing of the address in the output, in a package
// sheet and in a standalone sheet.
var remoteCSSAttacks = []string{
	`@import url(http://evil.example/a.css);`,
	`@import "http://evil.example/a.css";`,
	`@import url("https://evil.example/a.css");`,
	`@font-face { font-family: f; src: url(http://evil.example/f.woff); }`,
	`p { background: url(http://evil.example/x.png); }`,
	`p { background: url('https://evil.example/x.png'); }`,
	`p { background: URL(HTTP://evil.example/x.png); }`,
	`p { background: u\72l(http://evil.example/x.png); }`,
	`p { background: \75rl(https://evil.example/x.png); }`,
	`p { background: url(//evil.example/x.png); }`,
	`p { background: image-set("http://evil.example/x.png" 1x); }`,
	`p { background: image("http://evil.example/x.png"); }`,
	`p { background: image(http://evil.example/x.png); }`,
	`p { background: src(http://evil.example/x.png); }`,
	`p { background: d\61ta:image/png;base64,AAAA; }`,
	`@namespace svg url(http://evil.example/ns);`,
	`@namespace "http://evil.example/ns";`,
	`@namespace evil "http://evil.example/ns";`,
	`p { background: url(file:///home/u/x.png); }`,
}

// TestCSSRemoteReferencesRemoved checks every attack form in an EPUB package
// sheet: a remote address is removed. In a standalone sheet an http or https
// address is kept and listed, and every other attack form is removed.
func TestCSSRemoteReferencesRemoved(t *testing.T) {
	pkg := &linkRules{dir: "OEBPS", pkg: map[string]bool{"OEBPS/img/x.png": true}}
	for _, in := range remoteCSSAttacks {
		out := cssFilterForTest(t, in, pkg)
		if strings.Contains(out, "evil") || strings.Contains(strings.ToLower(out), "http") {
			t.Errorf("remote reference kept in a package sheet: %q -> %q", in, out)
		}
	}
	for _, in := range remoteCSSAttacks {
		out := cssFilterForTest(t, in, nil)
		isWeb := strings.Contains(strings.ToLower(in), "http")
		switch {
		case isWeb && !strings.Contains(out, "evil.example"):
			t.Errorf("http or https address removed from a standalone sheet: %q -> %q", in, out)
		case !isWeb && strings.Contains(out, "evil"):
			t.Errorf("non-web remote reference kept in a standalone sheet: %q -> %q", in, out)
		}
	}
}

// TestCSSStandaloneWebAddressesListed checks that an http or https address kept in
// a standalone sheet is listed in the report as kept.
func TestCSSStandaloneWebAddressesListed(t *testing.T) {
	j := newJob(context.Background(), Options{}, FormatCSS)
	if _, err := cssSheetFiltered(j, `p { background: url(https://evil.example/x.png); }`, nil); err != nil {
		t.Fatalf("cssSheetFiltered: %v", err)
	}
	res := j.report()
	listed := 0
	for _, k := range res.Kept {
		if strings.Contains(k.Location, "http or https") {
			listed += k.Count
		}
	}
	if listed == 0 {
		t.Errorf("http address kept without a report line: %+v", res.Kept)
	}
}

// TestCSSRemoteAttributeRemoved checks the style attribute of an EPUB content
// document, which the sheet filter does not see.
func TestCSSRemoteAttributeRemoved(t *testing.T) {
	j := newJob(context.Background(), Options{}, FormatEPUB)
	pkg := &linkRules{dir: "OEBPS", pkg: map[string]bool{"OEBPS/img/x.png": true}}
	for _, v := range []string{
		`background:url(http://evil.example/x.png)`,
		`background:u\72l(HTTP://evil.example/x.png)`,
		`background:image(http://evil.example/x.png)`,
		`background-image:image-set("https://evil.example/x.png" 1x)`,
	} {
		out, err := epubStyleAttr(j, "OEBPS/p.xhtml", v, pkg)
		if err != nil {
			t.Fatalf("epubStyleAttr(%q): %v", v, err)
		}
		if strings.Contains(out, "evil") {
			t.Errorf("style attribute kept a remote reference: %q -> %q", v, out)
		}
	}
}

// TestCSSPackageReferencesKept checks the references that must stay: a package
// member, a fragment, a data: image of a type that is not cleaned, and a
// relative @import of a member.
func TestCSSPackageReferencesKept(t *testing.T) {
	pkg := &linkRules{dir: "OEBPS", pkg: map[string]bool{"OEBPS/css/a.css": true, "OEBPS/img/x.png": true}}
	in := `@import "css/a.css";
p { background: url(img/x.png); }
q { fill: url(#grad); }
r { background-image: image("img/x.png"); }`
	out := cssFilterForTest(t, in, pkg)
	for _, want := range []string{`@import "css/a.css";`, "url(img/x.png)", "url(#grad)", `image("img/x.png")`} {
		if !strings.Contains(out, want) {
			t.Errorf("package reference %q was removed: %s", want, out)
		}
	}
}

// TestCSSEscapedDataURIRemoved checks that a data: URI written with an escape
// (which the data: URI cleaner does not read) is removed, in a sheet and in a
// style attribute. Its picture is not cleaned, so it must not stay.
func TestCSSEscapedDataURIRemoved(t *testing.T) {
	pkg := &linkRules{dir: "OEBPS", pkg: map[string]bool{"OEBPS/img/x.png": true}}
	for _, in := range []string{
		`p { background: url(d\61ta:image/png;base64,AAAA); }`,
		`p { background: u\72l(data:image/png;base64,AAAA); }`,
	} {
		for _, lr := range []*linkRules{pkg, nil} {
			out := cssFilterForTest(t, in, lr)
			if strings.Contains(out, "AAAA") {
				t.Errorf("escaped data: URI kept (package %v): %q -> %q", lr != nil, in, out)
			}
		}
	}
	j := newJob(context.Background(), Options{}, FormatEPUB)
	out, err := epubStyleAttr(j, "OEBPS/p.xhtml", `background:u\72l(data:image/png;base64,AAAA)`, pkg)
	if err != nil {
		t.Fatalf("epubStyleAttr: %v", err)
	}
	if strings.Contains(out, "AAAA") {
		t.Errorf("escaped data: URI kept in a style attribute: %q", out)
	}
}

// TestEPUBStyleAttributeKeepsOnlyPackageMembers checks that a style attribute of an
// EPUB content document keeps a relative reference only when it names a member of
// the package, as a style sheet does.
func TestEPUBStyleAttributeKeepsOnlyPackageMembers(t *testing.T) {
	j := newJob(context.Background(), Options{}, FormatEPUB)
	pkg := &linkRules{dir: "OEBPS", pkg: map[string]bool{"OEBPS/img/x.png": true}}
	out, err := epubStyleAttr(j, "OEBPS/p.xhtml", `background:url(img/x.png)`, pkg)
	if err != nil || !strings.Contains(out, "url(img/x.png)") {
		t.Fatalf("package member dropped from a style attribute: %q (%v)", out, err)
	}
	out, err = epubStyleAttr(j, "OEBPS/p.xhtml", `background:url(missing.png)`, pkg)
	if err != nil {
		t.Fatalf("epubStyleAttr: %v", err)
	}
	if strings.Contains(out, "missing.png") {
		t.Errorf("reference to a missing package member kept in a style attribute: %q", out)
	}
}
