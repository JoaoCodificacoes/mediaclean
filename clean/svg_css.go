package clean

import (
	"errors"
	"strconv"
	"strings"
)

// CSS in SVG is content: a style attribute or a style element can name external
// files, and an editor can leave its own properties in it. The filter here works
// declaration by declaration and rule by rule, so one bad piece costs only
// itself. It does not parse the whole of CSS: a construct it cannot read is
// dropped and reported, never copied through.

// errCSSMalformed means the text has broken structure (an unterminated comment,
// string or block). Its caller drops the whole text, not one declaration.
var errCSSMalformed = errors.New("malformed CSS")

// cssDrop is one piece of CSS that was removed, with the reason.
type cssDrop struct {
	kind   Kind
	reason string
}

// svgCSSProperty lists the CSS properties that draw or lay out a picture. Other
// properties (cursor, behavior, -moz-binding, ...) are dropped and reported.
var svgCSSProperty = map[string]bool{
	"fill": true, "fill-opacity": true, "fill-rule": true, "stroke": true,
	"stroke-width": true, "stroke-opacity": true, "stroke-dasharray": true,
	"stroke-dashoffset": true, "stroke-linecap": true, "stroke-linejoin": true,
	"stroke-miterlimit": true, "color": true, "opacity": true, "display": true,
	"visibility": true, "overflow": true, "clip": true, "clip-path": true,
	"clip-rule": true, "mask": true, "mask-type": true, "filter": true,
	"flood-color": true, "flood-opacity": true, "lighting-color": true,
	"stop-color": true, "stop-opacity": true, "color-interpolation": true,
	"color-interpolation-filters": true, "color-rendering": true,
	"shape-rendering": true, "image-rendering": true, "paint-order": true,
	"vector-effect": true, "marker": true, "marker-start": true, "marker-mid": true,
	"marker-end": true, "font": true, "font-family": true, "font-size": true,
	"font-size-adjust": true, "font-stretch": true, "font-style": true,
	"font-variant": true, "font-weight": true, "font-kerning": true,
	"letter-spacing": true, "word-spacing": true, "text-anchor": true,
	"text-decoration": true, "text-rendering": true, "text-align": true,
	"text-transform": true, "text-indent": true, "white-space": true,
	"dominant-baseline": true, "alignment-baseline": true, "baseline-shift": true,
	"writing-mode": true, "direction": true, "unicode-bidi": true,
	"glyph-orientation-vertical": true, "transform": true, "transform-origin": true,
	"transform-box": true, "transform-style": true, "isolation": true,
	"mix-blend-mode": true, "offset": true, "x": true, "y": true, "width": true,
	"height": true, "cx": true, "cy": true, "r": true, "rx": true, "ry": true,
	"d": true, "x1": true, "x2": true, "y1": true, "y2": true,
	"animation": true, "animation-name": true, "animation-duration": true,
	"animation-timing-function": true, "animation-delay": true,
	"animation-iteration-count": true, "animation-direction": true,
	"animation-fill-mode": true, "animation-play-state": true, "transition": true,
	"transition-property": true, "transition-duration": true,
	"transition-timing-function": true, "transition-delay": true,
}

// cssStripComments removes comments outside strings. A comment inside a token
// (ur/**/l() is removed without a space, so the result spells url( and is checked
// as one. The number of comments removed is returned.
func cssStripComments(s string) (string, int, error) {
	var b strings.Builder
	n := 0
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s):
			b.WriteString(s[i : i+2])
			i += 2
		case c == '"' || c == '\'':
			end, err := cssStringEnd(s, i)
			if err != nil {
				return "", 0, err
			}
			b.WriteString(s[i:end])
			i = end
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			k := strings.Index(s[i+2:], "*/")
			if k < 0 {
				return "", 0, errCSSMalformed
			}
			n++
			i += 2 + k + 2
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String(), n, nil
}

// cssStringEnd returns the index just past the string that starts at i. A newline
// or the end of the text before the closing quote is malformed.
func cssStringEnd(s string, i int) (int, error) {
	q := s[i]
	for j := i + 1; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case '\n', '\r', '\f':
			return 0, errCSSMalformed
		case q:
			return j + 1, nil
		}
	}
	return 0, errCSSMalformed
}

// cssFindTop returns the index of the first byte of set outside strings and
// parentheses, starting at from. A closing brace at the top level before one of
// set, or the end of the text, is malformed.
func cssFindTop(s string, from int, set string) (int, error) {
	depth := 0
	for i := from; i < len(s); {
		c := s[i]
		switch {
		case c == '\\':
			i += 2
			continue
		case c == '"' || c == '\'':
			end, err := cssStringEnd(s, i)
			if err != nil {
				return 0, err
			}
			i = end
			continue
		case c == '(' || c == '[':
			depth++
		case c == ')' || c == ']':
			if depth > 0 {
				depth--
			}
		case depth == 0 && strings.IndexByte(set, c) >= 0:
			return i, nil
		case depth == 0 && c == '}':
			return 0, errCSSMalformed
		}
		i++
	}
	return 0, errCSSMalformed
}

// cssBlockEnd returns the index of the brace that closes the block opened at
// open (s[open] is '{').
func cssBlockEnd(s string, open int) (int, error) {
	depth := 0
	for i := open; i < len(s); {
		c := s[i]
		switch {
		case c == '\\':
			i += 2
			continue
		case c == '"' || c == '\'':
			end, err := cssStringEnd(s, i)
			if err != nil {
				return 0, err
			}
			i = end
			continue
		case c == '{':
			depth++
		case c == '}':
			depth--
			if depth == 0 {
				return i, nil
			}
		}
		i++
	}
	return 0, errCSSMalformed
}

// cssDecode resolves CSS escapes so that a check sees the characters a browser
// would see: \75 becomes u, \\ becomes \, and a hex escape takes one optional
// space after it.
func cssDecode(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		j := i
		for j < len(s) && j-i < 6 && isHexDigit(s[j]) {
			j++
		}
		if j > i {
			v, _ := strconv.ParseUint(s[i:j], 16, 32)
			r := rune(0xFFFD)
			if v > 0 && v <= 0x10FFFF {
				r = rune(v)
			}
			b.WriteRune(r)
			if j < len(s) && (s[j] == ' ' || s[j] == '\t' || s[j] == '\n') {
				j++
			}
			i = j - 1
			continue
		}
		if s[i] == '\n' {
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isHexDigit(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

// cssValueLocal reports whether a CSS value (or selector or at-rule prelude)
// names only this document. Escapes are resolved first, so \75rl( is a url.
func cssValueLocal(v string) bool {
	d := cssDecode(v)
	if hasExternalScheme(d) || strings.Contains(asciiLower(d), "@import") {
		return false
	}
	if strings.Contains(asciiLower(d), "expression(") {
		return false
	}
	for _, t := range urlTargets(d) {
		if classifyReference(t) != refLocal {
			return false
		}
	}
	return true
}

// cssDeclarations filters a declaration list (a style attribute, or the body of
// a rule). It strips comments first, then checks each declaration. It returns the
// kept declarations as written; what was dropped or kept goes to env. An
// unterminated string or comment is malformed for the whole list.
func cssDeclarations(block string, env *cssEnv) ([]string, error) {
	s, comments, err := cssStripComments(block)
	if err != nil {
		return nil, err
	}
	var kept []string
	for i := 0; i < comments; i++ {
		env.add(cssDrop{KindComment, "CSS comment"})
	}
	for _, piece := range cssSplitTop(s, ';') {
		if err := env.step(); err != nil {
			return nil, err
		}
		piece = cssTrim(piece)
		if piece == "" {
			continue
		}
		decl, drop := cssOneDeclaration(piece, env)
		if drop != nil {
			env.add(*drop)
			continue
		}
		kept = append(kept, decl)
	}
	return kept, nil
}

// cssSplitTop splits s at each sep outside strings, escapes and parentheses. The
// text must already be checked by cssStripComments, so strings are closed.
func cssSplitTop(s string, sep byte) []string {
	var out []string
	depth, from := 0, 0
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\\':
			i += 2
			continue
		case c == '"' || c == '\'':
			end, err := cssStringEnd(s, i)
			if err != nil {
				return []string{s}
			}
			i = end
			continue
		case c == '(' || c == '[':
			depth++
		case c == ')' || c == ']':
			if depth > 0 {
				depth--
			}
		case depth == 0 && c == sep:
			out = append(out, s[from:i])
			from = i + 1
		}
		i++
	}
	return append(out, s[from:])
}

// cssHasBareBrace reports a { or } outside strings and escapes.
func cssHasBareBrace(s string) bool {
	for i := 0; i < len(s); {
		switch s[i] {
		case '\\':
			i += 2
			continue
		case '"', '\'':
			end, err := cssStringEnd(s, i)
			if err != nil {
				return true
			}
			i = end
			continue
		case '{', '}':
			return true
		}
		i++
	}
	return false
}

// cssIdent reports whether s is written as a CSS identifier: letters, digits,
// hyphens, underscores, non-ASCII characters and escapes.
func cssIdent(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\':
			i++
			if i < len(s) && isHexDigit(s[i]) {
				// A hex escape takes one space after it.
				for i+1 < len(s) && isHexDigit(s[i+1]) {
					i++
				}
				if i+1 < len(s) && isCSSSpace(s[i+1]) {
					i++
				}
			}
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_', c >= 0x80:
		default:
			return false
		}
	}
	return s != ""
}

// cssOneDeclaration checks one "name: value" piece. It returns the piece as
// written, or the reason it is dropped.
func cssOneDeclaration(piece string, env *cssEnv) (string, *cssDrop) {
	colon, err := cssFindTop(piece, 0, ":")
	if err != nil {
		return "", &cssDrop{KindUnknownBlock, "malformed declaration (no colon)"}
	}
	if cssHasBareBrace(piece) {
		// In the output the brace would close the block early, and the text
		// after it would not be a declaration that was checked here.
		return "", &cssDrop{KindUnknownBlock, "malformed declaration (brace in a name or value)"}
	}
	name := cssTrim(piece[:colon])
	value := cssTrim(piece[colon+1:])
	dn := strings.ToLower(cssTrim(cssDecode(name)))
	if dn == "" || value == "" {
		return "", &cssDrop{KindUnknownBlock, "malformed declaration (empty name or value)"}
	}
	if !cssIdent(name) || !cssValueLocal(name) {
		return "", &cssDrop{KindUnknownBlock, "malformed declaration (name is not an identifier)"}
	}
	if oddTrailingBackslash(name) || oddTrailingBackslash(value) {
		// The writer puts a colon after the name and a brace after the value; a
		// backslash before either would escape it.
		return "", &cssDrop{KindUnknownBlock, "malformed declaration (name or value ends in an escape)"}
	}
	if strings.HasPrefix(dn, "--") {
		if !env.valueOK(value) {
			return "", &cssDrop{KindProvenance, "CSS custom property with an external reference"}
		}
		if !env.varKept(cssTrim(cssDecode(name))) {
			// Its name and value are text the picture never shows: no var() in
			// the output reads it.
			return "", &cssDrop{KindUnknownBlock, "CSS custom property not used by any var() in the output"}
		}
		return name + ":" + value, nil
	}
	if dn == "behavior" || dn == "-ms-behavior" || dn == "-moz-binding" {
		// These old properties attach a script file to an element.
		return "", &cssDrop{KindScript, "CSS property " + dn + " (it runs a script)"}
	}
	if strings.HasPrefix(dn, "-") && !env.standalone {
		return "", &cssDrop{KindStructure, "vendor or editor CSS property " + dn}
	}
	if !env.standalone && !svgCSSProperty[dn] {
		return "", &cssDrop{KindUnknownBlock, "CSS property " + dn + " is not in the allow-list"}
	}
	if !env.valueOK(value) {
		return "", &cssDrop{KindProvenance, "CSS property " + dn + " with an external reference"}
	}
	if dn == "font-family" || dn == "font" {
		env.keep("CSS font-family names kept (free text)")
	}
	return name + ":" + value, nil
}

// cssSheet filters a stylesheet (the text of a style element). The result is
// the kept rules; env records what was removed and kept. An error means the text is
// malformed as a whole and nothing of it may be used.
func cssSheet(text string, env *cssEnv) (string, error) {
	s, comments, err := cssStripComments(text)
	if err != nil {
		return "", err
	}
	for i := 0; i < comments; i++ {
		env.add(cssDrop{KindComment, "CSS comment"})
	}
	var b strings.Builder
	if err := cssRules(s, &b, env); err != nil {
		return "", err
	}
	return b.String(), nil
}

// cssMaxDepth bounds at-rules inside at-rules. Every level reads its body again,
// so without a bound the time grows with the square of the depth.
const cssMaxDepth = 32

// errCSSDepth is returned for a sheet nested deeper than cssMaxDepth.
var errCSSDepth = errors.New("CSS nested too deeply")

// cssRules writes the kept rules of s into b, and records drops in env.
func cssRules(s string, b *strings.Builder, env *cssEnv) error {
	env.depth++
	defer func() { env.depth-- }()
	if env.depth > cssMaxDepth {
		return errCSSDepth
	}
	for i := 0; ; {
		for i < len(s) && isCSSSpace(s[i]) {
			i++
		}
		if i >= len(s) {
			return nil
		}
		if err := env.step(); err != nil {
			return err
		}
		if s[i] == '@' {
			next, err := cssAtRule(s, i, b, env)
			if err != nil {
				return err
			}
			i = next
			continue
		}
		open, err := cssFindTop(s, i, "{")
		if err != nil {
			return err
		}
		end, err := cssBlockEnd(s, open)
		if err != nil {
			return err
		}
		sel := cssTrim(s[i:open])
		if oddTrailingBackslash(sel) {
			// Trimming took the space the backslash escaped; it would now escape
			// the opening brace.
			env.add(cssDrop{KindUnknownBlock, "CSS rule whose selector ends in an escape"})
		} else if d := env.selectorDrop(sel); d != nil {
			env.add(*d)
		} else {
			decls, err := cssDeclarations(s[open+1:end], env)
			if err != nil {
				return err
			}
			if len(decls) > 0 {
				b.WriteString(sel + "{" + strings.Join(decls, ";") + "}")
			}
		}
		i = end + 1
	}
}

// cssAtRule handles the at-rule that starts at i and returns the index after it.
// Rules inside @media, @supports and @keyframes are kept; declarations inside
// @font-face and similar are filtered; any other at-rule is dropped.
func cssAtRule(s string, i int, b *strings.Builder, env *cssEnv) (int, error) {
	stop, err := cssFindTop(s, i, "{;")
	if err != nil {
		return 0, err
	}
	name := asciiLower(cssTrim(s[i+1 : stop]))
	if k := strings.IndexAny(name, " \t\r\n("); k >= 0 {
		name = name[:k]
	}
	if s[stop] == ';' {
		if name == "import" && env.standalone && env.importOK(s[i:stop]) {
			// A standalone sheet keeps an import of a relative or web file as written.
			b.WriteString(cssTrim(s[i:stop]) + ";")
		} else if name == "import" {
			env.add(cssDrop{KindProvenance, "CSS @import (an external file)"})
		} else if env.standalone && name != "" && env.valueOK(cssTrim(s[i:stop])) {
			// A standalone sheet keeps an at-rule it does not know (@charset,
			// @namespace, a build directive such as @tailwind) as written.
			b.WriteString(cssTrim(s[i:stop]) + ";")
			env.keep("CSS at-rule @" + name + " kept as written")
		} else {
			env.add(cssDrop{KindUnknownBlock, "CSS at-rule @" + name})
		}
		return stop + 1, nil
	}
	end, err := cssBlockEnd(s, stop)
	if err != nil {
		return 0, err
	}
	prelude := cssTrim(s[i:stop])
	body := s[stop+1 : end]
	if oddTrailingBackslash(prelude) {
		env.add(cssDrop{KindUnknownBlock, "CSS at-rule whose prelude ends in an escape"})
		return end + 1, nil
	}
	switch name {
	case "media", "supports", "document", "-moz-document", "keyframes", "-webkit-keyframes", "-moz-keyframes", "-o-keyframes":
		if !env.valueOK(prelude) {
			env.add(cssDrop{KindProvenance, "CSS @" + name + " with an external reference"})
			return end + 1, nil
		}
		var inner strings.Builder
		if err := cssRules(body, &inner, env); err != nil {
			return 0, err
		}
		if inner.Len() > 0 {
			b.WriteString(prelude + "{" + inner.String() + "}")
		}
	case "font-face", "page", "viewport", "counter-style", "font-feature-values":
		decls, err := cssDeclarations(body, env)
		if err != nil {
			return 0, err
		}
		if len(decls) > 0 {
			b.WriteString(prelude + "{" + strings.Join(decls, ";") + "}")
		}
	default:
		if !env.standalone {
			env.add(cssDrop{KindUnknownBlock, "CSS at-rule @" + name})
			break
		}
		// A standalone sheet keeps a block at-rule it does not know (@layer,
		// @container, a build directive), with the rules in it filtered the same way.
		if !env.valueOK(prelude) {
			env.add(cssDrop{KindProvenance, "CSS @" + name + " with an external reference"})
			return end + 1, nil
		}
		var inner strings.Builder
		if err := cssRules(body, &inner, env); err != nil {
			return 0, err
		}
		if inner.Len() > 0 {
			b.WriteString(prelude + "{" + inner.String() + "}")
		}
	}
	return end + 1, nil
}

// oddTrailingBackslash reports whether s ends in an escape that has no character
// after it, which is a backslash preceded by an even number of backslashes.
func oddTrailingBackslash(s string) bool {
	n := 0
	for i := len(s) - 1; i >= 0 && s[i] == '\\'; i-- {
		n++
	}
	return n%2 == 1
}

// cssTrim removes the characters CSS counts as white space from both ends.
// strings.TrimSpace also removes a vertical tab and Unicode spaces, which are
// part of a name in CSS: "\v@font-face" is a selector, "@font-face" is a rule.
func cssTrim(s string) string { return strings.Trim(s, " \t\n\r\f") }

// errCSSUnstable is returned when the filtered sheet does not read back as itself.
var errCSSUnstable = errors.New("the filtered CSS reads differently the second time")

// cssSheetChecked filters a sheet and then filters the result again. The second
// pass must change nothing: if it would, the first pass and a browser may read
// the output differently, and the filter cannot vouch for it.
func cssSheetChecked(text string, env *cssEnv) (string, error) {
	out, err := cssSheet(text, env)
	if err != nil {
		return "", err
	}
	second := &cssEnv{count: env.count, allVars: env.allVars, vars: env.vars, standalone: env.standalone, pkg: env.pkg}
	again, err := cssSheet(out, second)
	if err != nil || again != out || len(second.drops) > 0 {
		return "", errCSSUnstable
	}
	return out, nil
}

func isCSSSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}
