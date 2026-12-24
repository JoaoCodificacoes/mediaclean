package clean

import (
	"strings"
)

// Value grammar for attributes of the OOXML parts. A value stays when every
// space-separated part is one of: a number, a percentage or measure, a hex
// colour or id, a boolean, a GUID, a relationship id, a cell reference or
// range, a declared namespace prefix (mc:Requires), or an enumeration token
// from the name lists. Values that fail the grammar stay only if the reviewed
// text table (ooxml_text_review.txt) says so; otherwise the attribute is
// dropped and its name reported.

// ooxNumberish reports a plain or signed decimal, optionally with a percent
// sign or a measurement unit.
func ooxNumberish(s string) bool {
	s = strings.TrimSuffix(s, "%")
	for _, unit := range []string{"pt", "in", "cm", "mm", "pc", "pi", "px", "em", "ex", "emu", "twips"} {
		if strings.HasSuffix(s, unit) {
			s = strings.TrimSuffix(s, unit)
			break
		}
	}
	if s == "" {
		return false
	}
	digits, dots := 0, 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			digits++
		case c == '.':
			dots++
		case (c == '-' || c == '+') && i == 0:
		default:
			return false
		}
	}
	return digits > 0 && dots <= 1
}

// ooxHexish reports a run of hexadecimal digits, with an optional leading #.
func ooxHexish(s string) bool {
	s = strings.TrimPrefix(s, "#")
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

// ooxGUIDish reports a braced GUID such as {1B2C3D4E-0000-4000-8000-0123456789AB}.
func ooxGUIDish(s string) bool {
	if len(s) != 38 || s[0] != '{' || s[37] != '}' {
		return false
	}
	for i := 1; i < 37; i++ {
		c := s[i]
		if i == 9 || i == 14 || i == 19 || i == 24 {
			if c != '-' {
				return false
			}
			continue
		}
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

// ooxRelIDish reports a relationship id: rId12, rid3, or the R + hex form that
// Office writes.
func ooxRelIDish(s string) bool {
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "rid") {
		return ooxDigits(low[3:])
	}
	if strings.HasPrefix(s, "R") && len(s) >= 9 && ooxHexish(s[1:]) {
		return true
	}
	return false
}

func ooxDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// ooxCellRefish reports a cell reference (A1, $B$12) or a range (A1:C3), and a
// row or column span such as 1:2 or A:C.
func ooxCellRefish(s string) bool {
	if i := strings.IndexByte(s, ':'); i >= 0 {
		return ooxCellRefish(s[:i]) && ooxCellRefish(s[i+1:])
	}
	t := strings.ReplaceAll(s, "$", "")
	if ooxDigits(t) {
		return true
	}
	j := 0
	for j < len(t) && t[j] >= 'A' && t[j] <= 'Z' {
		j++
	}
	if j == 0 || j > 3 {
		return false
	}
	return j == len(t) || ooxDigits(t[j:])
}

// ooxBoolish reports the boolean words OOXML writes.
func ooxBoolish(s string) bool {
	switch s {
	case "true", "false", "on", "off", "yes", "no":
		return true
	}
	return false
}

// ooxDatish reports an ISO date or date-time, as in comment dates. Dates are
// removed by the rules of their elements; this only keeps the grammar complete.
func ooxDatish(s string) bool {
	if len(s) < 10 || s[4] != '-' || s[7] != '-' {
		return false
	}
	return ooxDigits(s[0:4]) && ooxDigits(s[5:7]) && ooxDigits(s[8:10])
}

// ooxPartOK reports whether one space-separated part of a value passes the
// grammar. declared holds the namespace prefixes declared in the part.
func ooxPartOK(part string, declared map[string]bool) bool {
	return ooxNumberish(part) || ooxBoolish(part) || ooxHexish(part) ||
		ooxGUIDish(part) || ooxRelIDish(part) || ooxCellRefish(part) ||
		ooxDatish(part) || declared[part] || ooxTokenListed(part)
}

// ooxValueOK reports whether a whole attribute value passes the grammar.
func ooxValueOK(name, value string, declared map[string]bool) bool {
	switch name {
	case "style":
		return ooxCSSOK(value)
	case "path":
		return ooxPathOK(value)
	case "fmla":
		return ooxFormulaOK(value)
	case "spid":
		return ooxShapeIDish(value)
	case "id", "presId", "presStyleLbl", "uniqueId", "presOf":
		if ooxShapeIDish(value) {
			return true
		}
	case "eqn":
		return ooxVMLFormulaOK(value)
	case "lang":
		if ooxLangOK(value) {
			return true
		}
	case "coordsize", "coordorigin", "inset", "xrange", "yrange", "connectangles", "connectlocs", "textboxrect", "adj":
		return ooxNumListOK(value)
	}
	if value == "" {
		return true
	}
	if strings.HasPrefix(value, "#") && ooxShapeIDish(value[1:]) {
		return true
	}
	for _, part := range strings.Fields(value) {
		if !ooxPartOK(part, declared) {
			return false
		}
	}
	return true
}

// ooxCSSOK checks VML style declarations: name:value pairs separated by
// semicolons, with lowercase property names and values from the grammar.
func ooxCSSOK(value string) bool {
	for _, decl := range strings.Split(value, ";") {
		decl = strings.TrimSpace(decl)
		if decl == "" {
			continue
		}
		colon := strings.IndexByte(decl, ':')
		if colon <= 0 {
			return false
		}
		name := decl[:colon]
		if v := strings.TrimSpace(decl[colon+1:]); ooxQuotedFontOK(v) {
			continue
		}
		for i := 0; i < len(name); i++ {
			c := name[i]
			if !(c >= 'a' && c <= 'z' || c == '-') {
				return false
			}
		}
		for _, part := range strings.Fields(decl[colon+1:]) {
			// A "#" reference names a shape of the same part (text box chains).
			if strings.HasPrefix(part, "#") && ooxXMLNameOK(part[1:]) {
				continue
			}
			if !(ooxNumberish(part) || ooxHexish(part) || ooxTokenListed(part)) {
				return false
			}
		}
	}
	return true
}

// ooxPathOK checks a VML path: path commands and coordinates only.
func ooxPathOK(value string) bool {
	const allowed = "mlcxetnfsqrhvzaqdiwuyMLCXETNFSQRHVZAQDIWUY0123456789 ,.-@"
	for i := 0; i < len(value); i++ {
		if strings.IndexByte(allowed, value[i]) < 0 {
			return false
		}
	}
	return true
}

// ooxFormulaOK checks a VML formula: no external workbook or path references.
func ooxFormulaOK(value string) bool {
	if len(value) > 200 {
		return false
	}
	return !strings.ContainsAny(value, "[]\\!/\"'")
}

// ooxKnownNamespace reports whether a namespace URI is one the cleaner keeps: a
// core or Office namespace in the known list, or an extension namespace of the table.
func ooxKnownNamespace(uri string) bool {
	return ooxKnownNS[uri] || ooxExt().names[uri] != nil
}

// ooxDeclaredPrefixes returns the namespace prefixes a part declares for a
// namespace the cleaner knows, so that mc:Requires and mc:Ignorable values that
// name them pass the grammar. A declaration of any other namespace is removed
// from the output, and its prefix does not count.
func ooxDeclaredPrefixes(root *xmlNode) map[string]bool {
	out := map[string]bool{}
	root.walk(func(e *xmlNode) {
		for _, a := range e.attrs {
			if a.prefix == "xmlns" && ooxKnownNamespace(a.value) {
				out[a.local] = true
			}
		}
	})
	return out
}

// ooxShapeIDish reports a VML shape id such as _x0000_s1025, or a short
// name-and-number id such as shape1025.
func ooxShapeIDish(s string) bool {
	if strings.HasPrefix(s, "_x") && len(s) < 64 {
		return true
	}
	if ooxDigits(s) {
		return true
	}
	i := 0
	for i < len(s) && (s[i] >= 'a' && s[i] <= 'z' || s[i] >= 'A' && s[i] <= 'Z') {
		i++
	}
	return i > 0 && i < len(s) && ooxDigits(s[i:])
}

// ooxNumListOK reports a list of numbers separated by commas, semicolons or
// spaces, as VML coordinate attributes write them.
func ooxNumListOK(s string) bool {
	if s == "" {
		return false
	}
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == ' ' })
	if len(parts) == 0 {
		return false
	}
	for _, p := range parts {
		if !ooxNumberish(p) {
			return false
		}
	}
	return true
}

// ooxLangOK reports an RFC 3066 style language tag, such as en-US.
func ooxLangOK(s string) bool {
	if len(s) < 2 || len(s) > 35 {
		return false
	}
	for i, sub := range strings.Split(s, "-") {
		if i == 0 && (len(sub) < 2 || len(sub) > 3 || !ooxLowerWord(sub)) {
			return false
		}
		if i > 0 && (len(sub) == 0 || len(sub) > 8) {
			return false
		}
	}
	return true
}

// ooxVMLFormulaOK checks a VML formula: operator words, numbers, #n and @n
// references, separated by spaces.
func ooxVMLFormulaOK(s string) bool {
	for _, part := range strings.Fields(s) {
		switch {
		case ooxNumberish(part):
		case len(part) > 1 && (part[0] == '#' || part[0] == '@') && ooxDigits(part[1:]):
		case len(part) <= 8 && ooxLowerWord(part):
		default:
			return false
		}
	}
	return s != ""
}

func ooxLowerWord(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 'a' || s[i] > 'z' {
			return false
		}
	}
	return s != ""
}

// callsOutNote lists a formula that formulaCallsOut finds.
const callsOutNote = "formula kept that asks a server or another program for its value"

// formulaCallsOut reports whether a spreadsheet formula uses a function that contacts a
// server or another program when it is calculated.
func formulaCallsOut(f string) bool {
	calls := false
	formulaCode(f, func(rest string) {
		for _, name := range []string{"WEBSERVICE", "IMAGE", "DDE", "RTD", "CALL", "REGISTER.ID", "EXEC"} {
			if len(rest) > len(name) && strings.EqualFold(rest[:len(name)], name) &&
				strings.HasPrefix(strings.TrimLeft(rest[len(name):], " \t\r\n"), "(") {
				calls = true
			}
		}
	})
	return calls
}

// formulaHasDDE reports whether an Excel formula has a link to another program, written
// program|topic!item. Excel has no other use for the bar outside quotes.
func formulaHasDDE(f string) bool {
	found := false
	formulaCode(f, func(rest string) { found = found || rest[0] == '|' })
	return found
}

// formulaCode calls visit with the rest of f at each byte that is outside quotes and
// starts a word or is not part of one.
func formulaCode(f string, visit func(rest string)) {
	inWord := false
	for i := 0; i < len(f); i++ {
		c := f[i]
		if c == '"' || c == '\'' {
			end := strings.IndexByte(f[i+1:], c)
			if end < 0 {
				return
			}
			i += end + 1
			inWord = false
			continue
		}
		word := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c >= 0x80
		if !word || !inWord {
			visit(f[i:])
		}
		inWord = word
	}
}
