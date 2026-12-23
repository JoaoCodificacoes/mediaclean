package clean

// stripJSComments removes the // and /* */ comments from JavaScript source. The
// text of string literals, template literals and regular expression literals is
// kept, so a "//" inside them is not taken for a comment. It returns the new
// text and the number of comments removed.
//
// The scan is a small lexer, not a parser. A slash starts a regular expression
// when the previous significant byte cannot end an operand; a slash after an
// identifier is a division. A template literal is read to its closing backtick
// without looking for ${...} nesting, so a backtick inside a substitution is not
// handled. The gates check each cleaned script with node --check.
func stripJSComments(src []byte) ([]byte, int) {
	out := make([]byte, 0, len(src))
	n := 0
	var last byte // previous significant byte outside comments; 0 at the start
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == '/' && i+1 < len(src) && src[i+1] == '/':
			end := indexByteFrom(src, i, '\n')
			if end < 0 {
				end = len(src)
			}
			n++
			i = end
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			end := indexFrom(src, i+2, "*/")
			if end < 0 {
				end = len(src)
			} else {
				end += 2
			}
			n++
			out = append(out, ' ')
			i = end
		case c == '"' || c == '\'' || c == '`':
			end := jsStringEnd(src, i)
			out = append(out, src[i:end]...)
			last = c
			i = end
		case c == '/' && jsRegexAllowed(last):
			end := jsRegexEnd(src, i)
			if end == i+1 {
				// Not a closed literal: copy the slash and keep scanning.
				out = append(out, c)
				last = c
				i++
				continue
			}
			out = append(out, src[i:end]...)
			last = '/'
			i = end
		default:
			out = append(out, c)
			if !isJSSpace(c) {
				last = c
			}
			i++
		}
	}
	return out, n
}

// jsRegexAllowed reports whether a slash after the byte last starts a regular
// expression literal rather than a division.
func jsRegexAllowed(last byte) bool {
	if last == 0 {
		return true
	}
	switch last {
	case '(', ',', '=', ':', '[', '!', '&', '|', '?', '{', '}', ';', '+', '-', '*', '%', '<', '>', '~', '^':
		return true
	}
	return false
}

// jsStringEnd returns the index after the string or template literal that opens
// at i. An unterminated single-line string ends at the newline.
func jsStringEnd(src []byte, i int) int {
	q := src[i]
	for j := i + 1; j < len(src); j++ {
		switch src[j] {
		case '\\':
			j++
		case q:
			return j + 1
		case '\n':
			if q != '`' {
				return j
			}
		}
	}
	return len(src)
}

// jsRegexEnd returns the index after the regular expression literal that opens
// at i, flags included, or i+1 when no closing slash is on the line.
func jsRegexEnd(src []byte, i int) int {
	inClass := false
	for j := i + 1; j < len(src); j++ {
		switch src[j] {
		case '\\':
			j++
		case '\n':
			return i + 1
		case '[':
			inClass = true
		case ']':
			inClass = false
		case '/':
			if !inClass {
				return j + 1
			}
		}
	}
	return i + 1
}

// isJSSpace reports the white space that separates JavaScript tokens.
func isJSSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

// indexFrom returns the index of the first occurrence of sub in b at or after
// from, or -1.
func indexFrom(b []byte, from int, sub string) int {
	for k := from; k+len(sub) <= len(b); k++ {
		if string(b[k:k+len(sub)]) == sub {
			return k
		}
	}
	return -1
}

// epubCleanScripts removes the comments from script elements in a content
// document, XHTML or SVG. The script text is code; a comment in it carries no
// content the reader sees.
func epubCleanScripts(j *job, name string, root *xnode) {
	root.prune(func(e *xnode) bool {
		if e.kind != xElem || e.local != "script" || e.ns != nsXHTML {
			return false
		}
		if j.opts.RemoveHiddenContent {
			j.remove(KindScript, name+": inline script (runs when the page opens) removed", 1)
			return true
		}
		j.keep(KindScript, name+": inline script kept (runs when the page opens; listed)", 1)
		for _, k := range e.kids {
			if k.kind != xText {
				continue
			}
			out, n := stripJSComments([]byte(k.text))
			if n > 0 {
				k.text = string(out)
				j.remove(KindComment, name+": comments removed from a script", n)
			}
		}
		return false
	})
}
