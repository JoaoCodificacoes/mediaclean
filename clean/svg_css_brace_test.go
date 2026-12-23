package clean

import (
	"context"
	"errors"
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

// Dropping the first rule can leave text at the start that no longer reads as a
// style sheet. Such a sheet is refused, never returned.
func TestCSSOutputMustStillBeCSS(t *testing.T) {
	for _, in := range []string{"a{}<b{color:red}", "/*x*/a{}\n<svg{color:red}"} {
		res, err := Clean(context.Background(), []byte(in), Options{})
		if err == nil {
			t.Errorf("%q: accepted as %s: %q", in, res.Format, res.Data)
		} else if !errors.Is(err, ErrUnsupported) {
			t.Errorf("%q: %v", in, err)
		}
	}
}

// A vertical tab is not white space in CSS. Trimming it turned a selector into
// an at-rule that the filter had not judged as one.
func TestCSSTrimsOnlyCSSWhiteSpace(t *testing.T) {
	const in = "\v@font-face{color:red}"
	out, err := cssSheet(in, &cssEnv{allVars: true, standalone: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(out, "@") {
		t.Fatalf("%q became the at-rule %q", in, out)
	}
}
