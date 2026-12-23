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

// CSS @import rules and url() values with disallowed targets are removed or
// replaced, and allowed ones stay.
func TestCSSLinkPolicy(t *testing.T) {
	j := newJob(context.Background(), Options{}, FormatEPUB)
	// url(../img/x.png) from OEBPS names the package root, which has no such
	// member, so it is refused; url(img/x.png) names OEBPS/img/x.png and stays.
	pkg := map[string]bool{"OEBPS/css/a.css": true, "OEBPS/img/x.png": true}
	in := `@import "file:///home/u/x.css";
@import "css/a.css";
p { background: url(/home/u/x.png); }
q { background: url(../img/x.png); }
r { background-image: url("file:///srv/y.png"); }
s { background: url(img/x.png); }`
	out, n := cssLinkPolicy(j, "OEBPS/s.css", []byte(in), linkRules{dir: "OEBPS", pkg: pkg})
	s := string(out)
	if n != 4 {
		t.Errorf("changes = %d, want 4", n)
	}
	for _, bad := range []string{"file:///", "/home/u", "/srv/"} {
		if strings.Contains(s, bad) {
			t.Errorf("CSS still holds %q", bad)
		}
	}
	if !strings.Contains(s, `@import "css/a.css";`) || !strings.Contains(s, "url(img/x.png)") {
		t.Errorf("allowed references were removed: %s", s)
	}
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
