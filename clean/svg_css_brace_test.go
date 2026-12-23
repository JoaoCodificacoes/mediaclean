package clean

import (
	"strings"
	"testing"
)

// TestSVGCSSBraceInValueDropped: a bare brace in a value would close the block
// early in the output, so what follows it would no longer be a declaration the
// filter has checked. Braces in strings and escapes are ordinary characters.
func TestSVGCSSBraceInValueDropped(t *testing.T) {
	for _, in := range []string{
		`0{{;fill:}}`, `a{{;fill:red}CANARY{x:y}}`, `a{{;--v:}CANARY{}}`, `a{{;--v}CANARY:1}}`,
	} {
		out, err := cssSheet(in, &cssEnv{allVars: true})
		if err == nil && (strings.Contains(out, "CANARY") || strings.Count(out, "{") != strings.Count(out, "}")) {
			t.Errorf("%q kept as %q", in, out)
		}
	}
	const ok = `a{font-family:"x}y"}`
	if out, err := cssSheet(ok, &cssEnv{allVars: true}); err != nil || out != ok {
		t.Errorf("%q became %q, %v", ok, out, err)
	}
}

// TestCSSPropertyNameMustBeAnIdentifier: text that is not a name was kept in
// front of the colon of a custom property.
func TestCSSPropertyNameMustBeAnIdentifier(t *testing.T) {
	for in, want := range map[string]string{
		".a{--x//evil.example:y;fill:red}":     ".a{fill:red}",
		".a{--x CANARY7731:y;fill:red}":        ".a{fill:red}",
		".a{--x\\/\\/evil.example:y;fill:red}": ".a{fill:red}",
		".a{--gap-1\\.5:2px}":                  ".a{--gap-1\\.5:2px}",
	} {
		got, err := cssSheet(in, &cssEnv{allVars: true})
		if err != nil || got != want {
			t.Errorf("%q -> %q, %v; want %q", in, got, err, want)
		}
	}
}
