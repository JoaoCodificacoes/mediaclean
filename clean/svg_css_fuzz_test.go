package clean

import "testing"

// FuzzSVGCSS feeds arbitrary stylesheet text to the CSS filter. Failures: a panic;
// a result that the filter changes when run again (it must be a fixed point); or
// a kept result that still names an external resource.
func FuzzSVGCSS(f *testing.F) {
	for _, s := range []string{
		`.a{fill:red}`, `@import url(x.css); .a{fill:red}`, `.b{fill:url(http://e/x)}`,
		`.c{fill:\75rl(http://e/)}`, `.d{fill:ur/**/l(http://e/)}`, `/* c */ .e{stroke:#123}`,
		`@media screen{.m{fill:red}}`, `@font-face{src:url(f.woff);font-family:"a;b"}`,
		`@keyframes k{from{opacity:0}to{opacity:1}}`, `.x{-inkscape-label:y;fill:red}`,
		`.s{fill:"unterminated}`, `.t{fill:red`, `}{`, `a{b:c}}`, `@page{margin:0}`,
		"{fill:0/\\\n}",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		out, err := cssSheet(text, &cssEnv{allVars: true})
		if err != nil {
			return
		}
		again, err := cssSheet(out, &cssEnv{allVars: true})
		if err != nil {
			t.Fatalf("kept output is malformed when filtered again: %q", out)
		}
		if again != out {
			t.Fatalf("filter is not a fixed point: %q -> %q", out, again)
		}
		if !cssValueLocal(out) {
			t.Fatalf("kept output names an external resource: %q", out)
		}
	})
}
