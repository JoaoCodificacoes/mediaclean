package clean

import (
	"bytes"
	"strings"
)

// cssEnv is the state of one CSS filtering call. It says which custom
// properties may be kept and collects what was removed and what was kept on
// purpose, so the caller can report both.
type cssEnv struct {
	// allVars keeps every custom property. The SVG writer uses it for the first
	// pass, to find which names the output reads with var().
	allVars bool
	// vars is the set of custom property names read by a var() in the output.
	// It is used when allVars is false.
	vars map[string]bool
	// standalone is set for a style sheet that is a file of its own. Its
	// selectors name elements of any vocabulary, so the SVG element and attribute
	// checks do not apply; external references are still refused.
	standalone bool
	// pkg is set for a sheet inside an EPUB package. A reference then is kept only
	// when it names a member of that package (see standaloneRefOK). Nil for a
	// sheet that is a file of its own.
	pkg *linkRules
	// count, when set, is called for each rule and declaration. Its error ends the work.
	count func() error
	// drops and keeps are the findings for the report.
	drops []cssDrop
	keeps []string
	// depth is how many at-rules cssRules is inside.
	depth int
}

// step counts one rule or declaration.
func (e *cssEnv) step() error {
	if e.count == nil {
		return nil
	}
	return e.count()
}

func (e *cssEnv) add(d cssDrop) { e.drops = append(e.drops, d) }

// keep records free text that is written on purpose (a font name, a language
// tag). Such text is content, so it is listed under Kept.
func (e *cssEnv) keep(text string) { e.keeps = append(e.keeps, text) }

// varKept reports whether a custom property named name may be written.
func (e *cssEnv) varKept(name string) bool {
	return e.allVars || e.vars[name]
}

// svgSelectorPseudoWithSelectors lists the pseudo-classes whose argument is a
// selector list (its element names are checked); the others take text or
// numbers, which are skipped.
var svgSelectorPseudoWithSelectors = map[string]bool{"not": true, "is": true, "where": true, "has": true, "matches": true}

// svgElementNames lists the SVG 1.1 and 2 element names. A type selector that
// names anything else cannot match a kept element, and its text is dropped with
// the rule.
var svgElementNames = map[string]bool{
	"a": true, "animate": true, "animateMotion": true, "animateTransform": true,
	"circle": true, "clipPath": true, "defs": true, "ellipse": true, "feBlend": true,
	"feColorMatrix": true, "feComponentTransfer": true, "feComposite": true,
	"feConvolveMatrix": true, "feDiffuseLighting": true, "feDisplacementMap": true,
	"feDistantLight": true, "feDropShadow": true, "feFlood": true, "feFuncA": true,
	"feFuncB": true, "feFuncG": true, "feFuncR": true, "feGaussianBlur": true,
	"feImage": true, "feMerge": true, "feMergeNode": true, "feMorphology": true,
	"feOffset": true, "fePointLight": true, "feSpecularLighting": true,
	"feSpotLight": true, "feTile": true, "feTurbulence": true, "filter": true,
	"foreignObject": true, "g": true, "image": true, "line": true,
	"linearGradient": true, "marker": true, "mask": true, "mpath": true, "path": true,
	"pattern": true, "polygon": true, "polyline": true, "radialGradient": true,
	"rect": true, "set": true, "stop": true, "svg": true, "switch": true,
	"symbol": true, "text": true, "textPath": true, "tspan": true, "use": true,
	"view": true,
}

// selectorDrop returns the reason a rule with this selector is dropped, or nil
// when the rule may be kept. A selector is text the output shows as written, so
// a selector on an attribute the cleaner removes (data-*, editor attributes,
// href) would keep that text for nothing, and an element name that is not kept
// is the same.
func (e *cssEnv) selectorDrop(sel string) *cssDrop {
	if !e.valueOK(sel) {
		return &cssDrop{KindProvenance, "CSS rule with an external reference"}
	}
	if e.standalone {
		return nil
	}
	if reason := e.checkSelector(cssDecode(sel)); reason != "" {
		return &cssDrop{KindUnknownBlock, reason}
	}
	return nil
}

// checkSelector walks a decoded selector. It returns "" when every attribute
// name and type name in it is one the cleaner keeps.
func (e *cssEnv) checkSelector(d string) string {
	atStart := true
	for i := 0; i < len(d); {
		c := d[i]
		switch {
		case c == '[':
			end := strings.IndexByte(d[i:], ']')
			if end < 0 {
				return "CSS selector has an unterminated attribute test (rule dropped)"
			}
			if msg := attributeSelectorProblem(d[i+1 : i+end]); msg != "" {
				return msg
			}
			i += end + 1
			atStart = false
		case c == ':':
			i++
			for i < len(d) && d[i] == ':' {
				i++
			}
			start := i
			for i < len(d) && isSelectorIdent(d[i]) {
				i++
			}
			name := asciiLower(d[start:i])
			atStart = false
			if i < len(d) && d[i] == '(' {
				if svgSelectorPseudoWithSelectors[name] {
					i++
					atStart = true
					continue
				}
				close := matchingParen(d, i)
				if close < 0 {
					return "CSS selector has an unterminated pseudo-class (rule dropped)"
				}
				if name == "lang" {
					e.keep("CSS :lang() language tags kept (free text)")
				}
				i = close + 1
			}
		case c == '.' || c == '#':
			i++
			for i < len(d) && isSelectorIdent(d[i]) {
				i++
			}
			atStart = false
		case isSelectorIdentStart(c):
			start := i
			for i < len(d) && isSelectorIdent(d[i]) {
				i++
			}
			if atStart && !svgElementNames[d[start:i]] {
				return "CSS selector names an element the cleaner does not keep"
			}
			atStart = false
		case c == '|':
			return "CSS selector uses a namespace prefix (rule dropped)"
		case c == ',' || c == '>' || c == '+' || c == '~' || c == ')' || isCSSSpace(c):
			atStart = true
			i++
		default:
			atStart = false
			i++
		}
	}
	return ""
}

// attributeSelectorProblem checks the text between [ and ]. The attribute name
// must be one the writer keeps, and it must not use a namespace prefix.
func attributeSelectorProblem(inner string) string {
	k := strings.IndexAny(inner, "=~|^$* \t\r\n")
	name := inner
	if k >= 0 {
		name = inner[:k]
		if inner[k] == '|' && (k+1 >= len(inner) || inner[k+1] != '=') {
			return "CSS selector uses a namespace prefix (rule dropped)"
		}
	}
	if !selectorAttributeKept(strings.TrimSpace(name)) {
		return "CSS selector tests an attribute the cleaner removes or does not keep"
	}
	return ""
}

// selectorAttributeKept reports whether the writer keeps attribute name, so a
// selector on it can match the output.
func selectorAttributeKept(name string) bool {
	lower := asciiLower(name)
	return svgAttributeAllowed[name] || name == "class" || name == "id" ||
		lower == "role" || strings.HasPrefix(lower, "aria-")
}

// matchingParen returns the index of the ) that closes the ( at d[open], or -1.
func matchingParen(d string, open int) int {
	depth := 0
	for i := open; i < len(d); i++ {
		switch d[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func isSelectorIdentStart(c byte) bool {
	return c == '_' || c == '-' || c >= 0x80 || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isSelectorIdent(c byte) bool {
	return isSelectorIdentStart(c) || (c >= '0' && c <= '9')
}

// cssVarNames returns the custom property names that a var() in out reads. The
// output is searched as written, after escapes are resolved, so \76ar( is found.
func cssVarNames(out []byte) map[string]bool {
	names := map[string]bool{}
	low := bytes.ToLower(out)
	for i := 0; i < len(out); {
		k := bytes.Index(low[i:], []byte("var("))
		if k < 0 {
			break
		}
		p := i + k + len("var(")
		for p < len(out) && isCSSSpace(out[p]) {
			p++
		}
		if p+2 <= len(out) && out[p] == '-' && out[p+1] == '-' {
			q := p
			for q < len(out) && !strings.ContainsRune(",) \t\r\n\f", rune(out[q])) {
				q++
			}
			names[strings.TrimSpace(cssDecode(string(out[p:q])))] = true
			i = q
		} else {
			i = p
		}
	}
	return names
}
