package clean

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"strings"
	"testing"
	"time"
)

// Each of these runs code or loads a file in some viewer or web page, and none
// may be in the output or be missing from the report.
func TestSVGActiveElementsRemoved(t *testing.T) {
	for name, body := range map[string]string{
		"animated link":           `<a><animate attributeName="href" values="javascript:CANARY7731"/></a>`,
		"animated xlink":          `<a><animate attributeName="xlink:href" to="javascript:CANARY7731"/></a>`,
		"animated link, spaces":   `<a><animate attributeName=" href " to="CANARY7731.png"/></a>`,
		"animated event":          `<g><animate attributeName="onclick" to="CANARY7731"/></g>`,
		"animated link, any kind": `<a><animateTransform attributeName="href" to="CANARY7731"/></a>`,
		"upper case script":       `<SCRIPT>CANARY7731</SCRIPT>`,
		"mixed case script":       `<g><ScRipt>CANARY7731</ScRipt></g>`,
		"upper case foreign":      `<FOREIGNOBJECT>CANARY7731</FOREIGNOBJECT>`,
		"unknown element":         `<video>CANARY7731</video>`,
	} {
		t.Run(name, func(t *testing.T) {
			in := `<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9">` + body + `<rect width="5" height="5"/></svg>`
			res := mustClean(t, []byte(in), Options{})
			if bytes.Contains(res.Data, []byte("CANARY7731")) || bytes.Contains(res.Data, []byte("attributeName")) {
				t.Fatalf("active content survived: %s", res.Data)
			}
			if !bytes.Contains(res.Data, []byte("<rect")) {
				t.Fatalf("the drawing is gone: %s", res.Data)
			}
			if len(res.Report.Removed) == 0 {
				t.Fatal("the removal is not reported")
			}
		})
	}
}

func TestSVGDrawingAnimationKept(t *testing.T) {
	in := `<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"><rect width="5" height="5">` +
		`<animate attributeName="fill" values="red;blue" dur="1s"></animate>` +
		`<animateTransform attributeName="transform" type="rotate" from="0" to="90" dur="1s"></animateTransform></rect></svg>`
	if res := mustClean(t, []byte(in), Options{}); string(res.Data) != in {
		t.Fatalf("animation changed:\n%s", res.Data)
	}
}

// Every level of nesting used to read the rest of the sheet again: 72 KB took 11 s.
func TestCSSNestingBounded(t *testing.T) {
	nested := func(n int) string {
		return strings.Repeat("@media all{", n) + "a{color:red}" + strings.Repeat("}", n)
	}
	if res := mustClean(t, []byte(nested(cssMaxDepth-1)), Options{}); string(res.Data) != nested(cssMaxDepth-1) {
		t.Fatal("a sheet within the bound changed")
	}
	start := time.Now()
	for _, in := range []string{nested(cssMaxDepth), nested(100000)} {
		if _, err := Clean(context.Background(), []byte(in), Options{}); !errors.Is(err, ErrLimit) {
			t.Fatalf("got %v, want ErrLimit", err)
		}
	}
	svg := `<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"><style>` + nested(100000) + `</style></svg>`
	if res := mustClean(t, []byte(svg), Options{}); bytes.Contains(res.Data, []byte("@media")) {
		t.Fatal("a style element nested too deeply was kept")
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("took %v", d)
	}
}

func TestCleanReportsAPassedDeadline(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Clean(ctx, []byte("a{color:red}"), Options{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
}

// An SVG that was not recognised went to the XML cleaner, which kept its scripts as
// the user's data.
func TestSVGRecognisedHoweverItIsWritten(t *testing.T) {
	const ns = `"http://www.w3.org/2000/svg"`
	body := `<script>CANARY7731</script><rect width="5" height="5"></rect>`
	for name, in := range map[string]string{
		"prefix":       `<s:svg xmlns:s=` + ns + ` onload="CANARY7731"><s:script>CANARY7731</s:script><s:rect width="5" height="5"/><g><!-- not SVG -->CANARY7731</g></s:svg>`,
		"long comment": `<!--` + strings.Repeat(" ", 5000) + `--><svg xmlns=` + ns + ` onload="CANARY7731">` + body + `</svg>`,
		"declaration":  `<?xml version="1.0" encoding="UTF-8"?>` + strings.Repeat("\n", 5000) + `<svg xmlns=` + ns + `>` + body + `</svg>`,
	} {
		res := mustClean(t, []byte(in), Options{})
		if res.Format != FormatSVG || bytes.Contains(res.Data, []byte("CANARY7731")) {
			t.Errorf("%s: %s %s", name, res.Format, res.Data)
		}
		if !bytes.Contains(res.Data, []byte(`<svg xmlns=`+ns)) || !bytes.Contains(res.Data, []byte("<rect")) {
			t.Errorf("%s: no longer a drawing: %s", name, res.Data)
		}
	}
	if _, err := Clean(context.Background(), []byte(`<SVG onload="x()"><SCRIPT>a</SCRIPT></SVG>`), Options{}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("upper case root: %v, want a refusal", err)
	}
}

func TestXMLScriptAttr(t *testing.T) {
	for value, want := range map[string]bool{"JavaScript:x": true, "\tvb script:x": true, "data:text/html,x": true,
		"data:image/svg+xml,x": true, "data:image/png;base64,x": false, "https://example.org/": false, "database": false} {
		if got := xmlScriptAttr(xml.Attr{Name: xml.Name{Local: "href"}, Value: value}); got != want {
			t.Errorf("%q: %v, want %v", value, got, want)
		}
	}
}

func TestXMLScriptsListedAndRemovable(t *testing.T) {
	in := []byte(`<html xmlns="http://www.w3.org/1999/xhtml"><body onload="CANARY7731"><SCRIPT>CANARY7731</SCRIPT>` +
		`<a href=" java&#10;script:CANARY7731">x</a><p one="1">text</p></body></html>`)
	res := mustClean(t, in, Options{})
	if n := countKind(res.Report.Kept, KindScript); n != 3 {
		t.Errorf("%d scripts listed as kept, want 3: %+v", n, res.Report.Kept)
	}
	res = mustClean(t, in, Options{RemoveHiddenContent: true})
	if bytes.Contains(res.Data, []byte("CANARY7731")) || !bytes.Contains(res.Data, []byte(`<p one="1">text</p>`)) {
		t.Errorf("after removal: %s", res.Data)
	}
}

// A chain of sub-IFDs kept a longer name at every level: 720 KB took 6 GB.
func TestExifNestingBounded(t *testing.T) {
	chain := func(levels int) []byte {
		b := []byte{'I', 'I', 42, 0, 8, 0, 0, 0}
		for i := 0; i < levels; i++ {
			next := uint32(8 + (i+1)*18)
			b = append(b, 1, 0, 0x69, 0x87, 4, 0, 1, 0, 0, 0, byte(next), byte(next>>8), byte(next>>16), byte(next>>24), 0, 0, 0, 0)
		}
		return append(b, 0, 0, 0, 0, 0, 0)
	}
	j := newJob(context.Background(), Options{}.withDefaults(), FormatPNG)
	if _, err := tallyExif(j, chain(maxExifDepth), "Exif"); err != nil {
		t.Errorf("within the bound: %v", err)
	}
	if _, err := tallyExif(j, chain(20000), "Exif"); !errors.Is(err, ErrLimit) {
		t.Errorf("got %v, want ErrLimit", err)
	}
}
