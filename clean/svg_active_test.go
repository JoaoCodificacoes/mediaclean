package clean

import (
	"bytes"
	"context"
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
