package clean

import "strings"

// odfValueOK reports whether an attribute value fits the value kinds the schema
// gives the attribute. kinds is the space-separated list from odfAttrKinds (one
// entry per alternative) and enums the values from odfAttrEnums. A value that
// fits none of them is removed, so a number, length, colour, language or
// enumeration slot cannot carry text. A kind this file does not know accepts
// nothing, so a value the schema has a rule for but this file does not is
// removed rather than kept.
func odfValueOK(kinds, enums, value string) bool {
	for _, k := range strings.Fields(kinds) {
		if odfKindOK(k, enums, value) {
			return true
		}
	}
	return false
}

// odfKindOK checks a value against one kind.
func odfKindOK(kind, enums, value string) bool {
	switch kind {
	case "enum":
		return inSpaceList(enums, value)
	case "length":
		return lengthOK(value, true, false, false)
	case "positiveLength":
		return lengthOK(value, false, true, false)
	case "nonNegativeLength":
		return lengthOK(value, false, false, false)
	case "nonNegativePixelLength":
		return lengthOK(value, false, false, true)
	case "relativeLength":
		return relativeLengthOK(value)
	case "percent":
		return percentOK(value, true, false)
	case "zeroToHundredPercent":
		return percentOK(value, false, true)
	case "signedZeroToHundredPercent":
		return percentOK(value, true, true)
	case "color":
		return colorOK(value)
	case "point3D":
		return tupleOK(value, true)
	case "vector3D":
		return tupleOK(value, false)
	case "points":
		return pointsOK(value)
	case "clipShape":
		return clipShapeOK(value)
	case "cellAddress":
		return cellAddressOK(value)
	case "countryCode", "scriptCode":
		return alnumOK(value, 8, false)
	case "languageCode":
		return alnumOK(value, 8, true)
	case "textEncoding":
		return textEncodingOK(value)
	case "namespacedToken":
		return namespacedTokenOK(value)
	case "CURIE", "SafeCURIE":
		return curieOK(value)
	case "data:string", "data:token", "data:anyURI", "data:ID", "data:IDREF", "data:IDREFS", "data:NCName":
		return true
	case "data:integer":
		return integerOK(value, true, false)
	case "data:nonNegativeInteger":
		return integerOK(value, false, false)
	case "data:positiveInteger":
		return integerOK(value, false, true)
	case "data:double", "data:decimal":
		return decimalOK(value)
	case "data:language":
		return languageOK(value)
	case "data:date":
		return dateOK(value)
	case "data:dateTime":
		return dateTimeOK(value)
	case "data:time", "data:duration":
		return durationOK(value)
	case "mediatype":
		return mediaTypeOK(value)
	case "version":
		return versionOK(value)
	case "viewbox":
		return viewBoxOK(value)
	case "pathdata":
		return pathDataOK(value)
	case "border":
		return borderOK(value)
	case "textshadow":
		return textShadowOK(value)
	case "textposition":
		return textPositionOK(value)
	case "printset":
		return printSetOK(value)
	case "tokenset":
		return tokensIn(enums, value)
	case "charset":
		return charsetOK(value)
	case "httpcontent":
		return httpContentOK(value)
	case "prefixlist":
		return prefixListOK(value)
	case "uri":
		return strings.Contains(value, "://") || strings.HasPrefix(value, "urn:")
	}
	return false
}

// mediaTypeOK checks a MIME type: type/subtype, each a token.
func mediaTypeOK(s string) bool {
	typ, sub, ok := strings.Cut(s, "/")
	return ok && tokenOK(typ) && tokenOK(sub)
}

// tokenOK checks a MIME token: letters, digits and the characters RFC 2045 allows.
func tokenOK(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i] | 0x20
		if (c >= 'a' && c <= 'z') || isDigit(s[i]) || strings.IndexByte("!#$&^_.+-", s[i]) >= 0 {
			continue
		}
		return false
	}
	return true
}

// versionOK checks a dotted version number such as 1.2.
func versionOK(s string) bool {
	for _, part := range strings.Split(s, ".") {
		if !alldigits(part) {
			return false
		}
	}
	return s != ""
}

// viewBoxOK checks four numbers separated by spaces or commas.
func viewBoxOK(s string) bool {
	parts := strings.Fields(strings.ReplaceAll(s, ",", " "))
	if len(parts) != 4 {
		return false
	}
	for _, p := range parts {
		if numberEnd(p, true) != len(p) {
			return false
		}
	}
	return true
}

// pathDataOK checks SVG path data by its alphabet: path commands and numbers.
// Text cannot be written in this alphabet beyond the command letters.
func pathDataOK(s string) bool {
	for i := 0; i < len(s); i++ {
		if !strings.ContainsRune("MmLlHhVvCcSsQqTtAaZz0123456789.,-+eE ", rune(s[i])) {
			return false
		}
	}
	return true
}

// borderKeywords are the border styles a border value may name.
var borderKeywords = map[string]bool{
	"none": true, "hidden": true, "solid": true, "dotted": true, "dashed": true,
	"double": true, "groove": true, "ridge": true, "inset": true, "outset": true,
	"thin": true, "medium": true, "thick": true,
}

// borderOK checks a border value: none, or a width, a style keyword and a colour.
func borderOK(s string) bool {
	if s == "none" {
		return true
	}
	for _, t := range strings.Fields(s) {
		if !borderKeywords[t] && !lengthOK(t, false, false, false) && !colorOK(t) {
			return false
		}
	}
	return s != ""
}

// textShadowOK checks a text shadow: none, or lengths and an optional colour.
func textShadowOK(s string) bool {
	if s == "none" {
		return true
	}
	lengths := 0
	for _, t := range strings.Fields(s) {
		switch {
		case lengthOK(t, true, false, false):
			lengths++
		case colorOK(t):
		default:
			return false
		}
	}
	return lengths >= 2
}

// inSpaceList reports whether value is one of the words in list.
func inSpaceList(list, value string) bool {
	for _, w := range strings.Fields(list) {
		if w == value {
			return true
		}
	}
	return false
}

// numberEnd returns the length of the decimal number at the start of s: an
// optional minus sign (only when signed), digits and an optional fraction. It
// returns 0 when there are no digits.
func numberEnd(s string, signed bool) int {
	i := 0
	if signed && i < len(s) && s[i] == '-' {
		i++
	}
	digits := 0
	for i < len(s) && isDigit(s[i]) {
		i++
		digits++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && isDigit(s[i]) {
			i++
			digits++
		}
	}
	if digits == 0 {
		return 0
	}
	return i
}

// hasNonZeroDigit reports whether s has a digit other than zero.
func hasNonZeroDigit(s string) bool {
	for i := 0; i < len(s); i++ {
		if isDigit(s[i]) && s[i] != '0' {
			return true
		}
	}
	return false
}

// lengthOK checks a length: a number and a unit (cm, mm, in, pt, pc, or px for
// the pixel form). positive rejects zero; signed allows a minus sign.
func lengthOK(s string, signed, positive, pixel bool) bool {
	e := numberEnd(s, signed)
	if e == 0 {
		return false
	}
	unit := s[e:]
	switch unit {
	case "cm", "mm", "in", "pt", "pc":
		if pixel {
			return false
		}
	case "px":
	default:
		return false
	}
	if positive && !hasNonZeroDigit(s[:e]) {
		return false
	}
	return true
}

// relativeLengthOK checks a relative length such as 2*.
func relativeLengthOK(s string) bool {
	if !strings.HasSuffix(s, "*") {
		return false
	}
	n := strings.TrimSuffix(s, "*")
	return n != "" && alldigits(n)
}

// alldigits reports whether s is non-empty and only ASCII digits.
func alldigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isDigit(s[i]) {
			return false
		}
	}
	return true
}

// percentOK checks a percentage. zeroToHundred limits it to 0 through 100, and
// signed allows a minus sign.
func percentOK(s string, signed, zeroToHundred bool) bool {
	if !strings.HasSuffix(s, "%") {
		return false
	}
	num := strings.TrimSuffix(s, "%")
	if numberEnd(num, signed) != len(num) {
		return false
	}
	if !zeroToHundred {
		return true
	}
	num = strings.TrimPrefix(num, "-")
	intPart, frac, _ := strings.Cut(num, ".")
	if intPart == "100" {
		return strings.Trim(frac, "0") == ""
	}
	return len(intPart) <= 2
}

// colorOK checks a colour: # and six hexadecimal digits.
func colorOK(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i] | 0x20
		if !isDigit(s[i]) && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// tupleOK checks a three-value tuple in parentheses, separated by single
// spaces. A point's values carry a length unit; a vector's are plain numbers.
func tupleOK(s string, point bool) bool {
	if !strings.HasPrefix(s, "(") || !strings.HasSuffix(s, ")") {
		return false
	}
	inner := strings.Trim(s[1:len(s)-1], " ")
	parts := strings.Split(inner, " ")
	if len(parts) != 3 {
		return false
	}
	for _, p := range parts {
		if point {
			if !lengthOK(p, true, false, false) {
				return false
			}
		} else if numberEnd(p, true) != len(p) {
			return false
		}
	}
	return true
}

// pointsOK checks a list of integer pairs, x,y separated by spaces.
func pointsOK(s string) bool {
	if s == "" || s != strings.TrimSpace(s) {
		return false
	}
	for _, pair := range strings.Split(s, " ") {
		xy := strings.Split(pair, ",")
		if len(xy) != 2 || !integerOK(xy[0], true, false) || !integerOK(xy[1], true, false) {
			return false
		}
	}
	return true
}

// clipShapeOK checks rect(top, right, bottom, left), where each value is a
// signed length or auto.
func clipShapeOK(s string) bool {
	if !strings.HasPrefix(s, "rect(") || !strings.HasSuffix(s, ")") {
		return false
	}
	parts := strings.Fields(strings.ReplaceAll(s[5:len(s)-1], ",", " "))
	if len(parts) != 4 {
		return false
	}
	for _, v := range parts {
		if v != "auto" && !lengthOK(v, true, false, false) {
			return false
		}
	}
	return true
}

// cellAddressOK checks a spreadsheet address: an optional sheet name, a dot and
// a cell reference such as $A$1. A quoted sheet name may hold spaces.
func cellAddressOK(s string) bool {
	dot := strings.LastIndex(s, ".")
	if dot < 0 {
		return false
	}
	sheet, cell := s[:dot], s[dot+1:]
	if sheet != "" {
		sheet = strings.TrimPrefix(sheet, "$")
		if strings.HasPrefix(sheet, "'") {
			if len(sheet) < 2 || !strings.HasSuffix(sheet, "'") {
				return false
			}
		} else if strings.ContainsAny(sheet, " '.") {
			return false
		}
	}
	cell = strings.TrimPrefix(cell, "$")
	letters, digits, ok := strings.Cut(cell, "$")
	if !ok {
		letters, digits = splitLettersDigits(cell)
	}
	return letters != "" && isUpperLetters(letters) && alldigits(digits)
}

// splitLettersDigits splits a cell reference into its leading letters and the
// digits after them.
func splitLettersDigits(s string) (string, string) {
	i := 0
	for i < len(s) && s[i] >= 'A' && s[i] <= 'Z' {
		i++
	}
	return s[:i], s[i:]
}

// isUpperLetters reports whether s is only upper-case ASCII letters.
func isUpperLetters(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 'A' || s[i] > 'Z' {
			return false
		}
	}
	return true
}

// alnumOK checks a code of one to max characters, letters and digits, or only
// letters when lettersOnly is set.
func alnumOK(s string, max int, lettersOnly bool) bool {
	if s == "" || len(s) > max {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i] | 0x20
		letter := c >= 'a' && c <= 'z'
		if !letter && (lettersOnly || !isDigit(s[i])) {
			return false
		}
	}
	return true
}

// textEncodingOK checks an encoding name: a letter, then letters, digits, dots,
// underscores or hyphens.
func textEncodingOK(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i] | 0x20
		letter := c >= 'a' && c <= 'z'
		if i == 0 && !letter {
			return false
		}
		if !letter && !isDigit(s[i]) && s[i] != '.' && s[i] != '_' && s[i] != '-' {
			return false
		}
	}
	return true
}

// namespacedTokenOK checks prefix:name with exactly one colon.
func namespacedTokenOK(s string) bool {
	a, b, ok := strings.Cut(s, ":")
	return ok && a != "" && b != "" && !strings.Contains(b, ":")
}

// curieOK checks a CURIE or safe CURIE. Only the shape is checked here; the
// link policy decides what the prefix points to.
func curieOK(s string) bool {
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		s = s[1 : len(s)-1]
	}
	return s != ""
}

// integerOK checks an integer, optionally signed, optionally positive only.
func integerOK(s string, signed, positive bool) bool {
	body := s
	if signed {
		body = strings.TrimPrefix(s, "-")
	}
	if !alldigits(body) {
		return false
	}
	return !positive || hasNonZeroDigit(body)
}

// decimalOK checks a decimal or floating point number, with an optional
// exponent, or one of the special values INF, -INF and NaN.
func decimalOK(s string) bool {
	switch s {
	case "INF", "-INF", "NaN":
		return true
	}
	e := numberEnd(s, true)
	if e == 0 {
		return false
	}
	rest := s[e:]
	if rest == "" {
		return true
	}
	if rest[0] != 'E' && rest[0] != 'e' {
		return false
	}
	exp := strings.TrimPrefix(strings.TrimPrefix(rest[1:], "+"), "-")
	return alldigits(exp)
}

// languageOK checks a language tag: subtags of one to eight letters or digits
// separated by hyphens, the first of which is letters only.
func languageOK(s string) bool {
	if s == "" {
		return false
	}
	for i, sub := range strings.Split(s, "-") {
		if len(sub) == 0 || len(sub) > 8 {
			return false
		}
		if i == 0 && !alnumOK(sub, 8, true) {
			return false
		}
		if !alnumOK(sub, 8, false) {
			return false
		}
	}
	return true
}

// dateOK checks a date: YYYY-MM-DD, with an optional zone (Z or +hh:mm).
func dateOK(s string) bool {
	if len(s) < 10 || s[4] != '-' || s[7] != '-' {
		return false
	}
	if !alldigits(s[0:4]) || !alldigits(s[5:7]) || !alldigits(s[8:10]) {
		return false
	}
	return zoneOK(s[10:])
}

// zoneOK accepts no zone, Z, or a +hh:mm or -hh:mm offset.
func zoneOK(z string) bool {
	switch {
	case z == "" || z == "Z":
		return true
	case len(z) == 6 && (z[0] == '+' || z[0] == '-') && z[3] == ':':
		return alldigits(z[1:3]) && alldigits(z[4:6])
	}
	return false
}

// dateTimeOK checks a date and time, YYYY-MM-DDThh:mm:ss with optional
// fraction and zone.
func dateTimeOK(s string) bool {
	if len(s) < 11 || s[10] != 'T' || !dateOK(s[:10]) {
		return false
	}
	return timeOfDayOK(s[11:])
}

// timeOfDayOK checks hh:mm:ss with an optional fraction and zone.
func timeOfDayOK(s string) bool {
	if len(s) < 8 || s[2] != ':' || s[5] != ':' {
		return false
	}
	if !alldigits(s[0:2]) || !alldigits(s[3:5]) || !alldigits(s[6:8]) {
		return false
	}
	rest := s[8:]
	if strings.HasPrefix(rest, ".") {
		n := 1
		for n < len(rest) && isDigit(rest[n]) {
			n++
		}
		if n == 1 {
			return false
		}
		rest = rest[n:]
	}
	return zoneOK(rest)
}

// durationOK checks a duration (PnYnMnDTnHnMnS) or a time of day.
func durationOK(s string) bool {
	if timeOfDayOK(s) {
		return true
	}
	body := strings.TrimPrefix(s, "-")
	if !strings.HasPrefix(body, "P") || len(body) < 2 {
		return false
	}
	digits := 0
	for i := 1; i < len(body); i++ {
		c := body[i]
		switch {
		case isDigit(c) || c == '.':
			digits++
		case c == 'Y' || c == 'M' || c == 'W' || c == 'D' || c == 'H' || c == 'S' || c == 'T':
		default:
			return false
		}
	}
	return digits > 0
}

// odfExtraKinds gives kinds to attributes the schema defines as plain text but
// whose value has a fixed form in the OpenDocument specification. The schema
// check does not reach them, so they are listed here.
var odfExtraKinds = map[string]string{
	nsStyle + "|num-format":           "enum",
	nsDraw + "|fit-to-size":           "enum",
	nsStyle + "|cell-protect":         "enum",
	nsStyle + "|protect":              "tokenset",
	nsStyle + "|class":                "enum",
	nsStyle + "|rotation-angle":       "data:double",
	nsManifest + "|media-type":        "mediatype",
	nsManifest + "|version":           "version",
	nsOffice + "|version":             "version",
	nsSVGCompat + "|viewBox":          "viewbox",
	nsSVGCompat + "|d":                "pathdata",
	nsFO + "|border":                  "border",
	nsFO + "|border-top":              "border",
	nsFO + "|border-bottom":           "border",
	nsFO + "|border-left":             "border",
	nsFO + "|border-right":            "border",
	nsFO + "|text-shadow":             "textshadow",
	nsStyle + "|text-position":        "textposition",
	nsStyle + "|shadow":               "textshadow",
	nsStyle + "|contextual-spacing":   "enum",
	nsLOExt + "|contextual-spacing":   "enum",
	nsStyle + "|print":                "printset",
	nsStyle + "|font-charset":         "textEncoding",
	nsDraw + "|angle":                 "data:double",
	nsOffice + "|currency":            "countryCode",
	nsCalcExt + "|value-type":         "enum",
	nsLOExt + "|min-decimal-places":   "data:nonNegativeInteger",
	nsLOExt + "|forced-exponent-sign": "enum",
	nsLOExt + "|exponent-interval":    "data:nonNegativeInteger",
}

// odfExtraEnums lists the values of the enumerations in odfExtraKinds.
var odfExtraEnums = map[string]string{
	nsStyle + "|num-format":           "1 a A i I",
	nsDraw + "|fit-to-size":           "false true shrink-to-fit",
	nsStyle + "|cell-protect":         "none protected formula-hidden hidden-and-protected",
	nsStyle + "|protect":              "content position size none",
	nsStyle + "|contextual-spacing":   "true false",
	nsLOExt + "|contextual-spacing":   "true false",
	nsCalcExt + "|value-type":         "float percentage currency date time boolean string void",
	nsLOExt + "|forced-exponent-sign": "true false",
	nsStyle + "|class":                "chart text paragraph section ruby table table-column table-row table-cell graphic presentation drawing-page control list extra index chapter html",
}

// odfAttrRule returns the kinds and enumeration values that govern an attribute.
// odfExtraKinds takes precedence over the schema table, because the schema
// states the form of these attributes only as text.
func odfAttrRule(key string) (string, string, bool) {
	if k, ok := odfExtraKinds[key]; ok {
		return k, odfExtraEnums[key], true
	}
	if k, ok := odfAttrKinds[key]; ok {
		return k, odfAttrEnums[key], true
	}
	return "", "", false
}

// typedAttrPolicy removes each attribute whose value does not fit the kinds the
// schema gives it. The removed value is reported as user data, and its text is
// kept out of the report unless the caller asks for values. An empty value
// carries no text and is kept.
func typedAttrPolicy(j *job, part string, root *xnode) {
	root.eachElem(func(e *xnode) {
		e.dropAttrs(func(a xattr) bool {
			if a.value == "" {
				return false
			}
			kinds, enums, ok := odfAttrRule(a.ns + "|" + a.local)
			if !ok {
				return false
			}
			return !odfValueOK(kinds, enums, a.value)
		}, func(a xattr) {
			j.removeValue(KindUserData, part+": attribute "+a.local+" value does not match its type", a.value)
		})
	})
	root.eachElem(func(e *xnode) {
		for _, a := range e.attrs {
			if msg := neededAttrMessage(e, a); msg != "" {
				j.keep(KindUserData, part+": "+msg, 1)
			}
		}
	})
}

// neededAttrMessage names the kept attributes that are not visible text but are
// needed for the document to work: font names, formulas and conditions, and the
// geometry of a drawn shape. It returns "" for any other attribute.
func neededAttrMessage(e *xnode, a xattr) string {
	switch a.ns + "|" + a.local {
	case nsStyle + "|font-name", nsStyle + "|font-name-complex", nsStyle + "|font-name-asian",
		nsFO + "|font-family", nsSVGCompat + "|font-family", nsStyle + "|font-charset", nsStyle + "|font-adornments":
		return "font setting kept (needed to choose the font)"
	case nsStyle + "|condition", nsTable + "|formula", nsText + "|formula":
		return "formula kept (computes a value the document shows)"
	case nsDraw + "|enhanced-path", nsDraw + "|type":
		return "shape geometry kept (needed to draw the shape)"
	case nsConfig + "|name":
		return "setting key kept (the application looks the setting up by it)"
	}
	if a.ns == nsStyle && a.local == "name" && e.local == "font-face" {
		return "font face name kept (needed to choose the font)"
	}
	return ""
}

// textPositionOK checks a text position: super or sub, optionally with a
// percentage (or a length) of the font size, or the two percentages of a
// position and a size.
func textPositionOK(s string) bool {
	word, rest, _ := strings.Cut(s, " ")
	if word == "super" || word == "sub" {
		return rest == "" || percentOK(rest, false, false) || lengthOK(rest, false, false, false)
	}
	parts := strings.Fields(s)
	if len(parts) == 0 || len(parts) > 2 {
		return false
	}
	for _, p := range parts {
		if !percentOK(p, true, false) {
			return false
		}
	}
	return true
}

// printSetOK checks the words a print setting may hold, separated by spaces.
func printSetOK(s string) bool {
	for _, w := range strings.Fields(s) {
		switch w {
		case "headers", "grid", "annotations", "objects", "charts", "drawings", "formulas", "zero-values":
		default:
			return false
		}
	}
	return true
}

// typedElemPolicy empties the text of a language element that is not a language
// tag. The text of a date or time field is the date the reader sees, in the
// document's format, so it is not checked against a schema type.
func typedElemPolicy(j *job, part string, root *xnode) {
	emptied := map[*xnode]bool{}
	root.eachElem(func(e *xnode) {
		kinds := ""
		switch {
		case e.is(nsDC, "language"):
			kinds = "data:language"
		}
		if kinds == "" {
			return
		}
		if v := e.textContent(); v != "" && !odfValueOK(kinds, "", v) {
			emptied[e] = true
			j.removeValue(KindUserData, part+": "+e.name+" value does not match its type", v)
		}
	})
	removeEmptied(root, emptied)
}

// removeEmptied removes the elements whose value was refused, so that no element
// is left empty where its schema needs a value.
func removeEmptied(root *xnode, emptied map[*xnode]bool) {
	if len(emptied) == 0 {
		return
	}
	root.prune(func(c *xnode) bool { return emptied[c] })
}

// typedConfigPolicy checks each typed configuration setting against its declared
// type, and empties one whose value does not fit. String and binary settings are
// kept: the application reads them to lay out the document, and they are listed
// as kept.
func typedConfigPolicy(j *job, part string, root *xnode) {
	emptied := map[*xnode]bool{}
	root.eachElem(func(e *xnode) {
		if !e.is(nsConfig, "config-item") {
			return
		}
		typ, _ := e.attrVal(nsConfig, "type")
		v := e.textContent()
		if v == "" {
			return
		}
		ok := true
		switch typ {
		case "boolean":
			ok = v == "true" || v == "false"
		case "short", "int", "long":
			ok = integerOK(v, true, false)
		case "double":
			ok = decimalOK(v)
		case "datetime":
			ok = dateTimeOK(v)
		case "string", "base64Binary":
			j.keep(KindUserData, part+": layout setting kept (the application reads it)", 1)
			return
		}
		if !ok {
			emptied[e] = true
			j.removeValue(KindUserData, part+": setting value of type "+typ+" cleared", v)
		}
	})
	removeEmptied(root, emptied)
}

// manifestMediaTypes gives a member whose media type was removed the generic
// type, so that the manifest entry stays complete. Directories have none.
func manifestMediaTypes(j *job, man *xnode) {
	man.eachElem(func(e *xnode) {
		if !e.is(nsManifest, "file-entry") {
			return
		}
		full, _ := e.attrVal(nsManifest, "full-path")
		if full == "/" || strings.HasSuffix(full, "/") {
			return
		}
		if _, ok := e.attrVal(nsManifest, "media-type"); ok {
			return
		}
		e.setOrAddAttr(nsManifest, "media-type", "application/octet-stream")
		j.remove(KindUserData, "manifest media type replaced with the generic type", 1)
	})
}

// tokensIn reports whether every word of value is one of the words in list. A
// value with no words is not accepted.
func tokensIn(list, value string) bool {
	words := strings.Fields(value)
	if len(words) == 0 {
		return false
	}
	for _, w := range words {
		if !inSpaceList(list, w) {
			return false
		}
	}
	return true
}

// charsetNames are the character sets a document declares by name, apart from
// the ISO 8859 and Windows code pages, which charsetOK matches by number.
var charsetNames = map[string]bool{
	"utf-8": true, "utf-16": true, "utf-16le": true, "utf-16be": true, "us-ascii": true, "ascii": true,
	"shift_jis": true, "shift-jis": true, "euc-jp": true, "euc-kr": true, "gb2312": true,
	"gbk": true, "gb18030": true, "big5": true, "koi8-r": true, "koi8-u": true,
}

// charsetOK checks a declared character set: a name from charsetNames, an ISO
// 8859 or Windows code page by its number.
func charsetOK(s string) bool {
	low := strings.ToLower(s)
	if charsetNames[low] {
		return true
	}
	for _, p := range []string{"iso-8859-", "windows-"} {
		if n, ok := strings.CutPrefix(low, p); ok && n != "" && len(n) <= 4 && alldigits(n) {
			return true
		}
	}
	return false
}

// httpContentOK checks the content of a meta http-equiv: a media type with a
// charset parameter.
func httpContentOK(s string) bool {
	typ, cs, ok := strings.Cut(s, ";")
	if !ok {
		return false
	}
	cs = strings.TrimSpace(cs)
	if !strings.HasPrefix(strings.ToLower(cs), "charset=") {
		return false
	}
	return mediaTypeOK(strings.TrimSpace(typ)) && charsetOK(strings.TrimPrefix(strings.ToLower(cs), "charset="))
}

// prefixListOK checks a package prefix declaration: name: URI pairs, each URI a
// full address.
func prefixListOK(s string) bool {
	words := strings.Fields(s)
	if len(words) == 0 || len(words)%2 != 0 {
		return false
	}
	for i := 0; i < len(words); i += 2 {
		name, uri := words[i], words[i+1]
		if !strings.HasSuffix(name, ":") || !tokenOK(strings.TrimSuffix(name, ":")) || !strings.Contains(uri, "://") {
			return false
		}
	}
	return true
}
